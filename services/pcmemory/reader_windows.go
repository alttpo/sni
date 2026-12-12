//go:build windows

package pcmemory

import (
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const stillActive = 259

// Reader keeps handles for processes EmoTracker is polling. A handle is
// opened with write access when the process allows it, and read-only
// otherwise. It does not enable SeDebugPrivilege. A protected process
// fails to open.
type Reader struct {
	mu       sync.Mutex
	sessions map[uint32]*session
}

type session struct {
	mu        sync.Mutex
	pid       uint32
	handle    windows.Handle
	writable  bool
	is64      bool
	modules   map[string]uint64
	main      string
	refreshed time.Time
	lastUsed  time.Time
	refs      int
}

func NewReader() *Reader {
	return &Reader{sessions: map[uint32]*session{}}
}

func (r *Reader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for pid, s := range r.sessions {
		windows.CloseHandle(s.handle)
		delete(r.sessions, pid)
	}
}

func (r *Reader) List(executable string, windowsOnly bool) ([]Process, error) {
	titles := visibleWindows()

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err = windows.Process32First(snap, &entry); err != nil {
		return nil, err
	}

	var found []Process
	for {
		exe := windows.UTF16ToString(entry.ExeFile[:])
		if exe != "" && entry.ProcessID != 0 && matchExe(exe, executable) {
			title, hasWindow := titles[entry.ProcessID]
			if (!windowsOnly || hasWindow) && windowsPathAllowed(limitedImagePath(entry.ProcessID)) {
				found = append(found, Process{
					PID:         entry.ProcessID,
					Executable:  exe,
					HasWindow:   hasWindow,
					WindowTitle: title,
				})
			}
		}
		err = windows.Process32Next(snap, &entry)
		if err != nil {
			break
		}
	}
	return found, nil
}

func (r *Reader) Read(pid uint32, ops []Op) (Outcome, error) {
	if pid == 0 {
		return Outcome{}, nil
	}
	if len(ops) > MaxOps {
		return Outcome{}, ErrTooManyOps
	}

	s, ok := r.open(pid)
	if !ok {
		return Outcome{}, nil
	}
	dropped := false
	defer func() {
		if !dropped {
			r.release(s)
		}
	}()

	s.refreshIfStale()
	hits := make([]Hit, len(ops))
	for i, op := range ops {
		data, hit := s.readOne(op)
		hits[i] = Hit{OK: hit, Data: data}
	}

	s.mu.Lock()
	alive := processAlive(s.handle)
	is64 := s.is64
	main := s.main
	s.mu.Unlock()
	if !alive {
		dropped = true
		r.drop(s)
		return Outcome{}, nil
	}
	return Outcome{Alive: true, Is64: is64, MainModule: main, Hits: hits}, nil
}

func (r *Reader) Write(pid uint32, ops []WriteOp) (Outcome, error) {
	if pid == 0 {
		return Outcome{}, nil
	}
	if len(ops) > MaxOps {
		return Outcome{}, ErrTooManyOps
	}

	s, ok := r.open(pid)
	if !ok {
		return Outcome{}, nil
	}
	dropped := false
	defer func() {
		if !dropped {
			r.release(s)
		}
	}()

	s.refreshIfStale()
	hits := make([]Hit, len(ops))
	for i, op := range ops {
		hit := s.writeOne(op)
		hits[i] = Hit{OK: hit}
	}

	s.mu.Lock()
	alive := processAlive(s.handle)
	is64 := s.is64
	main := s.main
	s.mu.Unlock()
	if !alive {
		dropped = true
		r.drop(s)
		return Outcome{}, nil
	}
	return Outcome{Alive: true, Is64: is64, MainModule: main, Hits: hits}, nil
}

func (r *Reader) Modules(pid uint32) (ModuleSet, error) {
	if pid == 0 {
		return ModuleSet{}, nil
	}
	s, ok := r.open(pid)
	if !ok {
		return ModuleSet{}, nil
	}
	dropped := false
	defer func() {
		if !dropped {
			r.release(s)
		}
	}()

	s.refreshIfStale()
	s.mu.Lock()
	alive := processAlive(s.handle)
	is64 := s.is64
	main := s.main
	modules := make(map[string]uint64, len(s.modules))
	for name, base := range s.modules {
		modules[name] = base
	}
	s.mu.Unlock()
	if !alive {
		dropped = true
		r.drop(s)
		return ModuleSet{}, nil
	}
	return ModuleSet{Alive: true, Is64: is64, MainModule: main, Modules: modules}, nil
}

func (r *Reader) ImagePath(pid uint32) (string, error) {
	if pid == 0 {
		return "", nil
	}
	// Query-only. This must work before anyone has opened the process
	// for memory reads, and it must not request PROCESS_VM_READ.
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil || handle == 0 {
		return "", nil
	}
	defer windows.CloseHandle(handle)
	path := queryImagePath(handle)
	if !windowsPathAllowed(path) {
		return "", nil
	}
	return path, nil
}

func (r *Reader) open(pid uint32) (*session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reapLocked()

	if s, ok := r.sessions[pid]; ok {
		if !processAlive(s.handle) {
			windows.CloseHandle(s.handle)
			delete(r.sessions, pid)
		} else {
			s.refs++
			s.lastUsed = time.Now()
			return s, true
		}
	}

	// Write access is requested first. A process that refuses it is
	// opened read-only, and later writes fail that op instead of
	// failing every read.
	writable := true
	handle, err := windows.OpenProcess(windows.PROCESS_VM_READ|windows.PROCESS_VM_WRITE|windows.PROCESS_VM_OPERATION|windows.PROCESS_QUERY_INFORMATION, false, pid)
	if err != nil || handle == 0 {
		writable = false
		handle, err = windows.OpenProcess(windows.PROCESS_VM_READ|windows.PROCESS_QUERY_INFORMATION, false, pid)
		if err != nil || handle == 0 {
			return nil, false
		}
	}
	// The path comes from this handle, so a pid reused between the list
	// and the open cannot slip a system executable through.
	if !windowsPathAllowed(queryImagePath(handle)) {
		windows.CloseHandle(handle)
		return nil, false
	}
	s := &session{
		pid:      pid,
		handle:   handle,
		writable: writable,
		is64:     targetIs64(handle),
		modules:  map[string]uint64{},
		refs:     1,
		lastUsed: time.Now(),
	}
	r.sessions[pid] = s
	return s, true
}

func (r *Reader) release(s *session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.refs > 0 {
		s.refs--
	}
	s.lastUsed = time.Now()
}

func (r *Reader) drop(s *session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.refs > 0 {
		s.refs--
	}
	current, ok := r.sessions[s.pid]
	if !ok || current != s || s.refs > 0 {
		return
	}
	windows.CloseHandle(s.handle)
	delete(r.sessions, s.pid)
}

func (r *Reader) reapLocked() {
	now := time.Now()
	for pid, s := range r.sessions {
		if s.refs > 0 || now.Sub(s.lastUsed) < idleSession {
			continue
		}
		windows.CloseHandle(s.handle)
		delete(r.sessions, pid)
	}
}

func (s *session) refreshIfStale() {
	s.mu.Lock()
	stale := s.refreshed.IsZero() || time.Since(s.refreshed) >= moduleRefresh
	s.mu.Unlock()
	if stale {
		s.refreshModules()
	}
}

func (s *session) refreshModules() {
	modules, count, ok := enumModules(s.handle)
	if !ok {
		return
	}

	found := make(map[string]uint64, count)
	main := ""
	name := make([]uint16, 260)
	for i := 0; i < count; i++ {
		for n := range name {
			name[n] = 0
		}
		if err := windows.GetModuleBaseName(s.handle, modules[i], &name[0], uint32(len(name))); err != nil {
			continue
		}
		fileName := windows.UTF16ToString(name)
		if fileName == "" {
			continue
		}
		var info windows.ModuleInfo
		if err := windows.GetModuleInformation(s.handle, modules[i], &info, uint32(unsafe.Sizeof(info))); err != nil {
			continue
		}
		found[fileName] = uint64(info.BaseOfDll)
		if i == 0 {
			main = fileName
		}
	}

	s.mu.Lock()
	s.modules = found
	s.main = main
	s.refreshed = time.Now()
	s.mu.Unlock()
}

func enumModules(handle windows.Handle) ([]windows.Handle, int, bool) {
	modules := make([]windows.Handle, 256)
	var needed uint32
	err := windows.EnumProcessModulesEx(handle, &modules[0], uint32(len(modules)*int(unsafe.Sizeof(modules[0]))), &needed, windows.LIST_MODULES_ALL)
	count := 0
	if needed > 0 {
		count = int(needed) / int(unsafe.Sizeof(modules[0]))
	}
	if count > len(modules) {
		modules = make([]windows.Handle, count)
		err = windows.EnumProcessModulesEx(handle, &modules[0], uint32(len(modules)*int(unsafe.Sizeof(modules[0]))), &needed, windows.LIST_MODULES_ALL)
		count = 0
		if needed > 0 {
			count = int(needed) / int(unsafe.Sizeof(modules[0]))
		}
	}
	if err != nil || count <= 0 {
		return nil, 0, false
	}
	if count > len(modules) {
		count = len(modules)
	}
	return modules, count, true
}

func (s *session) readOne(op Op) ([]byte, bool) {
	s.mu.Lock()
	modules := s.modules
	main := s.main
	handle := s.handle
	is64 := s.is64
	s.mu.Unlock()

	// Read outside the lock. A bad page can stall ReadProcessMemory, and
	// the next poll has to be able to start its own read.
	return readOp(modules, main, is64, op, func(at uint64, n int) ([]byte, bool) {
		return readVirtual(handle, at, n)
	})
}

func (s *session) writeOne(op WriteOp) bool {
	s.mu.Lock()
	modules := s.modules
	main := s.main
	handle := s.handle
	is64 := s.is64
	writable := s.writable
	s.mu.Unlock()
	if !writable {
		return false
	}

	// Write outside the lock. A bad page can stall WriteProcessMemory.
	return writeOp(modules, main, is64, op, func(at uint64, n int) ([]byte, bool) {
		return readVirtual(handle, at, n)
	}, func(at uint64, data []byte) bool {
		return writeVirtual(handle, at, data)
	})
}

func readVirtual(handle windows.Handle, addr uint64, size int) ([]byte, bool) {
	if size <= 0 {
		return nil, false
	}
	buf := make([]byte, size)
	var read uintptr
	err := windows.ReadProcessMemory(handle, uintptr(addr), &buf[0], uintptr(size), &read)
	if err != nil || int(read) != size {
		return nil, false
	}
	return buf, true
}

func writeVirtual(handle windows.Handle, addr uint64, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	var wrote uintptr
	err := windows.WriteProcessMemory(handle, uintptr(addr), &data[0], uintptr(len(data)), &wrote)
	return err == nil && int(wrote) == len(data)
}

func processAlive(handle windows.Handle) bool {
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActive
}

func targetIs64(handle windows.Handle) bool {
	// A 32-bit SNI cannot address a 64-bit process. Build SNI as 64-bit.
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return false
	}
	var wow64 bool
	if err := windows.IsWow64Process(handle, &wow64); err != nil {
		return false
	}
	return !wow64
}

func limitedImagePath(pid uint32) string {
	if pid == 0 {
		return ""
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil || handle == 0 {
		return ""
	}
	defer windows.CloseHandle(handle)
	return queryImagePath(handle)
}

func queryImagePath(handle windows.Handle) string {
	path := queryFullImage(handle, 1024)
	if path != "" {
		return path
	}
	return queryFullImage(handle, 32768)
}

func queryFullImage(handle windows.Handle, capacity uint32) string {
	buf := make([]uint16, capacity)
	size := capacity
	err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size)
	if err != nil || size == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

// NewCallback slots are process-wide and are not freed. One callback is reused
// for every process list. windowMu keeps that shared map to a single caller.
var (
	windowMu       sync.Mutex
	windowMap      map[uint32]string
	windowCallback = windows.NewCallback(enumWindow)
)

func visibleWindows() map[uint32]string {
	windowMu.Lock()
	defer windowMu.Unlock()
	windowMap = map[uint32]string{}
	_ = windows.EnumWindows(windowCallback, nil)
	found := windowMap
	windowMap = nil
	return found
}

func enumWindow(hwnd uintptr, lparam uintptr) uintptr {
	window := windows.HWND(hwnd)
	if !windows.IsWindowVisible(window) {
		return 1
	}
	// Owned windows are tool windows. The process's main window has no owner.
	if getWindow(window, 4) != 0 {
		return 1
	}
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(window, &pid)
	if pid == 0 {
		return 1
	}
	title := windowText(window)
	if previous, ok := windowMap[pid]; ok && previous != "" {
		return 1
	}
	windowMap[pid] = title
	return 1
}

var (
	user32             = windows.NewLazySystemDLL("user32.dll")
	procGetWindowTextW = user32.NewProc("GetWindowTextW")
	procGetWindow      = user32.NewProc("GetWindow")
)

func windowText(hwnd windows.HWND) string {
	buf := make([]uint16, 512)
	r, _, _ := procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

func getWindow(hwnd windows.HWND, command uintptr) uintptr {
	r, _, _ := procGetWindow.Call(uintptr(hwnd), command)
	return r
}

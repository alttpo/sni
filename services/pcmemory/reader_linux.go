//go:build linux

package pcmemory

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Reader reads and writes a process with process_vm_readv and
// process_vm_writev. It does not call ptrace, because attaching stops
// the target. Yama's default ptrace_scope of 1 refuses a process that
// is not a child. That refusal is the same as a protected process
// failing to open.
type Reader struct {
	mu       sync.Mutex
	sessions map[uint32]*session
}

type session struct {
	mu        sync.Mutex
	pid       uint32
	start     uint64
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
	r.sessions = map[uint32]*session{}
}

func (r *Reader) List(executable string, windowsOnly bool) ([]Process, error) {
	titles, windowsKnown := visibleXWindows()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}

	var found []Process
	for _, entry := range entries {
		pid, ok := procPID(entry.Name())
		if !ok {
			continue
		}
		path, err := os.Readlink("/proc/" + entry.Name() + "/exe")
		if err != nil || path == "" {
			continue
		}
		exe := filepath.Base(strings.TrimSuffix(path, " (deleted)"))
		if exe == "" || !matchExe(exe, executable) || !linuxExecutableAllowed(path, pid) {
			continue
		}
		title, hasWindow := titles[pid]
		if windowsOnly && windowsKnown && !hasWindow {
			continue
		}
		found = append(found, Process{
			PID:         pid,
			Executable:  exe,
			HasWindow:   hasWindow,
			WindowTitle: title,
		})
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
	fatal := false
	for i, op := range ops {
		data, hit, dead := s.readOne(op)
		hits[i] = Hit{OK: hit, Data: data}
		if dead {
			fatal = true
			break
		}
	}

	s.mu.Lock()
	alive := !fatal && processAlive(s.pid, s.start)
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
	fatal := false
	for i, op := range ops {
		hit, dead := s.writeOne(op)
		hits[i] = Hit{OK: hit}
		if dead {
			fatal = true
			break
		}
	}

	s.mu.Lock()
	alive := !fatal && processAlive(s.pid, s.start)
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
	alive := processAlive(s.pid, s.start)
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
	path, err := os.Readlink("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/exe")
	if err != nil || path == "" || !linuxExecutableAllowed(path, pid) {
		return "", nil
	}
	return strings.TrimSuffix(path, " (deleted)"), nil
}

func (r *Reader) open(pid uint32) (*session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reapLocked()

	if s, ok := r.sessions[pid]; ok {
		if !processAlive(s.pid, s.start) {
			delete(r.sessions, pid)
		} else {
			s.refs++
			s.lastUsed = time.Now()
			return s, true
		}
	}

	start, ok := procStart(pid)
	if !ok {
		return nil, false
	}
	link, err := os.Readlink("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/exe")
	if err != nil || !linuxExecutableAllowed(link, pid) || !processAlive(pid, start) {
		return nil, false
	}
	is64, ok := procElf64(pid)
	if !ok || (is64 && !hostIs64()) {
		return nil, false
	}
	modules, main := procModules(pid)
	base, ok := modules[main]
	if !ok || base == 0 {
		return nil, false
	}
	if _, err := readVirtual(pid, base, 1); fatalErrno(err) {
		return nil, false
	}

	s := &session{
		pid:       pid,
		start:     start,
		is64:      is64,
		modules:   modules,
		main:      main,
		refreshed: time.Now(),
		refs:      1,
		lastUsed:  time.Now(),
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
	delete(r.sessions, s.pid)
}

func (r *Reader) reapLocked() {
	now := time.Now()
	for pid, s := range r.sessions {
		if s.refs > 0 || now.Sub(s.lastUsed) < idleSession {
			continue
		}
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
	modules, main := procModules(s.pid)
	if main == "" {
		return
	}
	s.mu.Lock()
	s.modules = modules
	s.main = main
	s.refreshed = time.Now()
	s.mu.Unlock()
}

func (s *session) readOne(op Op) ([]byte, bool, bool) {
	s.mu.Lock()
	modules := s.modules
	main := s.main
	is64 := s.is64
	pid := s.pid
	s.mu.Unlock()

	fatal := false
	data, ok := readOp(modules, main, is64, op, func(at uint64, n int) ([]byte, bool) {
		buf, err := readVirtual(pid, at, n)
		if fatalErrno(err) {
			fatal = true
			return nil, false
		}
		if err != nil {
			return nil, false
		}
		return buf, true
	})
	return data, ok, fatal
}

func (s *session) writeOne(op WriteOp) (bool, bool) {
	s.mu.Lock()
	modules := s.modules
	main := s.main
	is64 := s.is64
	pid := s.pid
	s.mu.Unlock()

	fatal := false
	ok := writeOp(modules, main, is64, op, func(at uint64, n int) ([]byte, bool) {
		buf, err := readVirtual(pid, at, n)
		if fatalErrno(err) {
			fatal = true
			return nil, false
		}
		if err != nil {
			return nil, false
		}
		return buf, true
	}, func(at uint64, data []byte) bool {
		err := writeVirtual(pid, at, data)
		if fatalErrno(err) {
			fatal = true
			return false
		}
		return err == nil
	})
	return ok, fatal
}

func readVirtual(pid uint32, addr uint64, size int) ([]byte, error) {
	if size <= 0 {
		return nil, errShort
	}
	if !hostIs64() && addr > uint64(^uintptr(0)) {
		return nil, unix.EFAULT
	}
	buf := make([]byte, size)
	local := iovec(buf)
	if local.Base == nil {
		return nil, unix.EINVAL
	}
	remote := []unix.RemoteIovec{{Base: uintptr(addr), Len: size}}
	n, err := unix.ProcessVMReadv(int(pid), []unix.Iovec{local}, remote, 0)
	if err != nil {
		return nil, err
	}
	if n != size {
		return nil, errShort
	}
	return buf, nil
}

func writeVirtual(pid uint32, addr uint64, data []byte) error {
	if len(data) == 0 {
		return errShort
	}
	if !hostIs64() && addr > uint64(^uintptr(0)) {
		return unix.EFAULT
	}
	local := iovec(data)
	if local.Base == nil {
		return unix.EINVAL
	}
	remote := []unix.RemoteIovec{{Base: uintptr(addr), Len: len(data)}}
	n, err := unix.ProcessVMWritev(int(pid), []unix.Iovec{local}, remote, 0)
	if err != nil {
		return err
	}
	if n != len(data) {
		return errShort
	}
	return nil
}

var errShort = errors.New("short read")

func iovec(buf []byte) unix.Iovec {
	if len(buf) == 0 {
		return unix.Iovec{}
	}
	out := unix.Iovec{Base: &buf[0]}
	switch width := any(&out.Len).(type) {
	case *uint32:
		*width = uint32(len(buf))
	case *uint64:
		*width = uint64(len(buf))
	default:
		return unix.Iovec{}
	}
	return out
}

func fatalErrno(err error) bool {
	return errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.ESRCH)
}

func procPID(name string) (uint32, bool) {
	if name == "" || name[0] < '1' || name[0] > '9' {
		return 0, false
	}
	value, err := strconv.ParseUint(name, 10, 32)
	if err != nil || value == 0 {
		return 0, false
	}
	return uint32(value), true
}

func procStart(pid uint32) (uint64, bool) {
	text, err := os.ReadFile("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/stat")
	if err != nil {
		return 0, false
	}
	return procStartTime(string(text))
}

func processAlive(pid uint32, start uint64) bool {
	current, ok := procStart(pid)
	return ok && current == start
}

func procElf64(pid uint32) (bool, bool) {
	file, err := os.Open("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/exe")
	if err != nil {
		return false, false
	}
	defer file.Close()
	var header [5]byte
	if _, err = io.ReadFull(file, header[:]); err != nil {
		return false, false
	}
	return elfIs64(header[:])
}

func procModules(pid uint32) (map[string]uint64, string) {
	id := strconv.FormatUint(uint64(pid), 10)
	text, err := os.ReadFile("/proc/" + id + "/maps")
	if err != nil {
		return nil, ""
	}
	modules := parseProcMaps(string(text))
	exe, err := os.Readlink("/proc/" + id + "/exe")
	if err != nil {
		return modules, ""
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	if name, ok := moduleKey(modules, filepath.Base(exe)); ok {
		return modules, name
	}
	if name := mainFromMaps(string(text), exe); name != "" {
		return modules, name
	}
	return modules, ""
}

func moduleKey(modules map[string]uint64, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	if _, ok := modules[name]; ok {
		return name, true
	}
	for key := range modules {
		if strings.EqualFold(key, name) {
			return key, true
		}
	}
	return "", false
}

func mainFromMaps(text, exe string) string {
	for _, line := range strings.Split(text, "\n") {
		path, _, ok := procMapLine(line)
		if !ok || path != exe {
			continue
		}
		name := filepath.Base(path)
		if name == "" || name == "." || name == "/" {
			return ""
		}
		return name
	}
	return ""
}

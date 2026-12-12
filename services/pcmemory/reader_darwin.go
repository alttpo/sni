//go:build darwin

package pcmemory

/*
#cgo LDFLAGS: -framework CoreFoundation -framework CoreGraphics
#include <stdint.h>
#include <string.h>
#include <mach/mach.h>
#include <mach/mach_vm.h>
#include <libproc.h>
#include <sys/proc_info.h>
#include <CoreFoundation/CoreFoundation.h>
#include <CoreGraphics/CoreGraphics.h>

// task_for_pid is in libSystem. The public headers do not always declare it.
extern kern_return_t task_for_pid(mach_port_name_t target, int pid, mach_port_name_t *task);

struct pc_task {
	unsigned int port;
	int is64;
	unsigned long long info_addr;
	unsigned long long start_sec;
	unsigned long long start_usec;
};

struct pc_window {
	int pid;
	char title[512];
};

static int pc_open_task(int pid, struct pc_task *out) {
	mach_port_t task = MACH_PORT_NULL;
	if (out == NULL || task_for_pid(mach_task_self(), pid, &task) != KERN_SUCCESS || task == MACH_PORT_NULL) {
		return -1;
	}
	struct proc_bsdinfo info;
	memset(&info, 0, sizeof(info));
	int wrote = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info));
	if (wrote <= 0 || (info.pbi_start_tvsec == 0 && info.pbi_start_tvusec == 0)) {
		mach_port_deallocate(mach_task_self(), task);
		return -1;
	}
	task_dyld_info_data_t dyld;
	mach_msg_type_number_t count = TASK_DYLD_INFO_COUNT;
	memset(&dyld, 0, sizeof(dyld));
	int is64 = 1;
	unsigned long long info_addr = 0;
	if (task_info(task, TASK_DYLD_INFO, (task_info_t)&dyld, &count) == KERN_SUCCESS) {
		info_addr = dyld.all_image_info_addr;
		if (dyld.all_image_info_format == TASK_DYLD_ALL_IMAGE_INFO_32) {
			is64 = 0;
		}
	}
	out->port = task;
	out->is64 = is64;
	out->info_addr = info_addr;
	out->start_sec = info.pbi_start_tvsec;
	out->start_usec = info.pbi_start_tvusec;
	return 0;
}

static void pc_close_task(unsigned int task) {
	if (task != MACH_PORT_NULL) {
		mach_port_deallocate(mach_task_self(), task);
	}
}

static int pc_read(unsigned int task, unsigned long long addr, void *buf, int size) {
	if (task == MACH_PORT_NULL || buf == NULL || size <= 0) {
		return KERN_INVALID_ARGUMENT;
	}
	mach_vm_size_t got = 0;
	kern_return_t result = mach_vm_read_overwrite(
		task,
		(mach_vm_address_t)addr,
		(mach_vm_size_t)size,
		(mach_vm_address_t)(uintptr_t)buf,
		&got);
	if (result != KERN_SUCCESS) {
		return (int)result;
	}
	if (got != (mach_vm_size_t)size) {
		return KERN_INVALID_ADDRESS;
	}
	return 0;
}

static int pc_write(unsigned int task, unsigned long long addr, const void *buf, int size) {
	if (task == MACH_PORT_NULL || buf == NULL || size <= 0) {
		return KERN_INVALID_ARGUMENT;
	}
	return (int)mach_vm_write(
		task,
		(mach_vm_address_t)addr,
		(vm_offset_t)(uintptr_t)buf,
		(mach_msg_type_number_t)size);
}

static int pc_same_start(int pid, unsigned long long sec, unsigned long long usec) {
	struct proc_bsdinfo info;
	memset(&info, 0, sizeof(info));
	int wrote = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info));
	if (wrote <= 0) {
		return 0;
	}
	return info.pbi_start_tvsec == sec && info.pbi_start_tvusec == usec;
}

static int pc_windows(struct pc_window *out, int cap) {
	if (out == NULL || cap <= 0) {
		return 0;
	}
	CFArrayRef list = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
		kCGNullWindowID);
	if (list == NULL) {
		return -1;
	}
	CFIndex count = CFArrayGetCount(list);
	int written = 0;
	for (CFIndex i = 0; i < count && written < cap; i++) {
		const void *item = CFArrayGetValueAtIndex(list, i);
		if (item == NULL || CFGetTypeID(item) != CFDictionaryGetTypeID()) {
			continue;
		}
		CFDictionaryRef dict = (CFDictionaryRef)item;
		int layer = 0;
		const void *layerValue = CFDictionaryGetValue(dict, kCGWindowLayer);
		if (layerValue != NULL && CFGetTypeID(layerValue) == CFNumberGetTypeID()) {
			CFNumberGetValue((CFNumberRef)layerValue, kCFNumberIntType, &layer);
		}
		if (layer != 0) {
			continue;
		}
		const void *pidValue = CFDictionaryGetValue(dict, kCGWindowOwnerPID);
		int pid = 0;
		if (pidValue == NULL || CFGetTypeID(pidValue) != CFNumberGetTypeID() ||
			!CFNumberGetValue((CFNumberRef)pidValue, kCFNumberIntType, &pid) || pid <= 0) {
			continue;
		}
		out[written].pid = pid;
		out[written].title[0] = 0;
		const void *name = CFDictionaryGetValue(dict, kCGWindowName);
		if (name != NULL && CFGetTypeID(name) == CFStringGetTypeID()) {
			CFStringGetCString((CFStringRef)name, out[written].title, sizeof(out[written].title), kCFStringEncodingUTF8);
		}
		written++;
	}
	CFRelease(list);
	return written;
}
*/
import "C"

import (
	"path/filepath"
	"sync"
	"time"
	"unsafe"
)

// machSendInvalidDest means the task port is dead.
const machSendInvalidDest = 0x10000003

// Reader reads and writes a process with task_for_pid, mach_vm_read_overwrite,
// and mach_vm_write. macOS allows task_for_pid only when this binary is
// signed with the debugger entitlement. The reader does not try to grant that.
type Reader struct {
	mu       sync.Mutex
	sessions map[uint32]*session
}

type session struct {
	mu        sync.Mutex
	pid       uint32
	port      C.uint
	is64      bool
	infoAddr  uint64
	startSec  uint64
	startUsec uint64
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
		C.pc_close_task(s.port)
		delete(r.sessions, pid)
	}
}

func (r *Reader) List(executable string, windowsOnly bool) ([]Process, error) {
	titles, windowsKnown := visibleMacWindows()
	pids := listPids()
	var found []Process
	for _, pid := range pids {
		path := imagePath(pid)
		if path == "" {
			continue
		}
		exe := filepath.Base(path)
		if exe == "" || exe == "." || !matchExe(exe, executable) || !darwinPathAllowed(path) {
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
	alive := !fatal && processAlive(s.pid, s.startSec, s.startUsec)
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
	alive := !fatal && processAlive(s.pid, s.startSec, s.startUsec)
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
	alive := processAlive(s.pid, s.startSec, s.startUsec)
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
	path := imagePath(pid)
	if !darwinPathAllowed(path) {
		return "", nil
	}
	return path, nil
}

func (r *Reader) open(pid uint32) (*session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reapLocked()

	if s, ok := r.sessions[pid]; ok {
		if !processAlive(s.pid, s.startSec, s.startUsec) {
			C.pc_close_task(s.port)
			delete(r.sessions, pid)
		} else {
			s.refs++
			s.lastUsed = time.Now()
			return s, true
		}
	}

	path := imagePath(pid)
	if !darwinPathAllowed(path) {
		return nil, false
	}
	var opened C.pc_task
	if C.pc_open_task(C.int(pid), &opened) != 0 || opened.port == 0 {
		return nil, false
	}
	// task_for_pid follows the pid. Drop the port if that pid changed
	// or now names a system executable.
	if !darwinPathAllowed(imagePath(pid)) || !processAlive(pid, uint64(opened.start_sec), uint64(opened.start_usec)) {
		C.pc_close_task(opened.port)
		return nil, false
	}
	s := &session{
		pid:       pid,
		port:      opened.port,
		is64:      opened.is64 != 0,
		infoAddr:  uint64(opened.info_addr),
		startSec:  uint64(opened.start_sec),
		startUsec: uint64(opened.start_usec),
		modules:   map[string]uint64{},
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
	C.pc_close_task(s.port)
	delete(r.sessions, s.pid)
}

func (r *Reader) reapLocked() {
	now := time.Now()
	for pid, s := range r.sessions {
		if s.refs > 0 || now.Sub(s.lastUsed) < idleSession {
			continue
		}
		C.pc_close_task(s.port)
		delete(r.sessions, pid)
	}
}

func (s *session) refreshIfStale() {
	s.mu.Lock()
	stale := s.refreshed.IsZero() || time.Since(s.refreshed) >= moduleRefresh
	port := s.port
	is64 := s.is64
	infoAddr := s.infoAddr
	s.mu.Unlock()
	if !stale {
		return
	}
	s.refreshModules(port, is64, infoAddr)
}

func (s *session) refreshModules(port C.uint, is64 bool, infoAddr uint64) {
	if infoAddr == 0 {
		return
	}
	header, ok, fatal := readPort(port, infoAddr, 16)
	if fatal || !ok {
		return
	}
	main, modules, ok := parseDyldImages(is64, header, func(addr uint64, n int) ([]byte, bool) {
		buf, hit, dead := readPort(port, addr, n)
		if dead {
			return nil, false
		}
		return buf, hit
	})
	if !ok {
		return
	}
	s.mu.Lock()
	s.modules = modules
	s.main = main
	s.is64 = is64
	s.refreshed = time.Now()
	s.mu.Unlock()
}

func (s *session) readOne(op Op) ([]byte, bool, bool) {
	s.mu.Lock()
	modules := s.modules
	main := s.main
	is64 := s.is64
	port := s.port
	s.mu.Unlock()

	fatal := false
	data, ok := readOp(modules, main, is64, op, func(at uint64, n int) ([]byte, bool) {
		buf, hit, dead := readPort(port, at, n)
		if dead {
			fatal = true
			return nil, false
		}
		return buf, hit
	})
	return data, ok, fatal
}

func (s *session) writeOne(op WriteOp) (bool, bool) {
	s.mu.Lock()
	modules := s.modules
	main := s.main
	is64 := s.is64
	port := s.port
	s.mu.Unlock()

	fatal := false
	ok := writeOp(modules, main, is64, op, func(at uint64, n int) ([]byte, bool) {
		buf, hit, dead := readPort(port, at, n)
		if dead {
			fatal = true
			return nil, false
		}
		return buf, hit
	}, func(at uint64, data []byte) bool {
		hit, dead := writePort(port, at, data)
		if dead {
			fatal = true
			return false
		}
		return hit
	})
	return ok, fatal
}

func readPort(port C.uint, addr uint64, size int) ([]byte, bool, bool) {
	if size <= 0 {
		return nil, false, false
	}
	buf := make([]byte, size)
	result := int(C.pc_read(port, C.ulonglong(addr), unsafe.Pointer(&buf[0]), C.int(size)))
	if result == 0 {
		return buf, true, false
	}
	if result == machSendInvalidDest {
		return nil, false, true
	}
	return nil, false, false
}

func writePort(port C.uint, addr uint64, data []byte) (bool, bool) {
	if len(data) == 0 {
		return false, false
	}
	result := int(C.pc_write(port, C.ulonglong(addr), unsafe.Pointer(&data[0]), C.int(len(data))))
	if result == 0 {
		return true, false
	}
	if result == machSendInvalidDest {
		return false, true
	}
	return false, false
}

func processAlive(pid uint32, sec, usec uint64) bool {
	if sec == 0 && usec == 0 {
		return false
	}
	return C.pc_same_start(C.int(pid), C.ulonglong(sec), C.ulonglong(usec)) != 0
}

func imagePath(pid uint32) string {
	buf := make([]byte, 4096)
	n := C.proc_pidpath(C.int(pid), unsafe.Pointer(&buf[0]), C.uint32_t(len(buf)))
	if n <= 0 {
		return ""
	}
	end := 0
	for end < len(buf) && buf[end] != 0 {
		end++
	}
	if end == 0 {
		return ""
	}
	return string(buf[:end])
}

func listPids() []uint32 {
	bytesNeeded := C.proc_listpids(1, 0, unsafe.Pointer(nil), 0)
	if bytesNeeded <= 0 {
		return nil
	}
	count := int(bytesNeeded)/4 + 32
	buf := make([]C.int, count)
	got := C.proc_listpids(1, 0, unsafe.Pointer(&buf[0]), C.int(len(buf)*4))
	if got <= 0 {
		return nil
	}
	n := int(got) / 4
	if n > len(buf) {
		n = len(buf)
	}
	out := make([]uint32, 0, n)
	for i := 0; i < n; i++ {
		if buf[i] > 0 {
			out = append(out, uint32(buf[i]))
		}
	}
	return out
}

func visibleMacWindows() (map[uint32]string, bool) {
	found := map[uint32]string{}
	buf := make([]C.pc_window, 4096)
	n := int(C.pc_windows(&buf[0], C.int(len(buf))))
	if n < 0 {
		return found, false
	}
	if n > len(buf) {
		n = len(buf)
	}
	for i := 0; i < n; i++ {
		if buf[i].pid <= 0 {
			continue
		}
		title := cTitle(&buf[i].title[0])
		rememberWindow(found, uint32(buf[i].pid), title)
	}
	return found, true
}

func cTitle(first *C.char) string {
	raw := unsafe.Slice(first, 512)
	end := 0
	for end < len(raw) && raw[end] != 0 {
		end++
	}
	if end == 0 {
		return ""
	}
	out := make([]byte, end)
	for i := 0; i < end; i++ {
		out[i] = byte(raw[i])
	}
	return string(out)
}

package pcmemory

import (
	"errors"
	"strings"
	"time"
	"unsafe"
)

// ErrUnsupported is returned on systems that cannot read another process.
var ErrUnsupported = errors.New("pc memory reader is not implemented on this operating system")

const idleSession = 30 * time.Second

const moduleRefresh = 200 * time.Millisecond

// ErrTooManyOps is returned when one Read or Write asks for more ranges than MaxOps.
var ErrTooManyOps = errors.New("too many memory ranges in one call")

// Process is one running executable.
type Process struct {
	PID         uint32
	Executable  string
	HasWindow   bool
	WindowTitle string
}

// Op is one range. See the ReadOp message in pc.proto for the chain rule.
type Op struct {
	Module   string
	Offset   uint64
	Absolute bool
	Offsets  []uint64
	Size     int
}

// Hit is the bytes for one op. OK is false when the chain or the read fails.
// A write leaves Data empty and uses OK for that op.
type Hit struct {
	OK   bool
	Data []byte
}

// WriteOp is one range to write. The address rule matches Op. Data is
// written at the final address.
type WriteOp struct {
	Module   string
	Offset   uint64
	Absolute bool
	Offsets  []uint64
	Data     []byte
}

// Outcome is one Read call. Alive is false when the process cannot be read.
type Outcome struct {
	Alive      bool
	Is64       bool
	MainModule string
	Hits       []Hit
}

// ModuleSet is the modules of one process.
type ModuleSet struct {
	Alive      bool
	Is64       bool
	MainModule string
	Modules    map[string]uint64
}

func hostIs64() bool {
	return unsafe.Sizeof(uintptr(0)) == 8
}

// readOp resolves one range and reads it. read is called outside any
// process lock. A bad page can stall, and the next poll has to start.
func readOp(modules map[string]uint64, main string, is64 bool, op Op, read func(uint64, int) ([]byte, bool)) ([]byte, bool) {
	if op.Size <= 0 || op.Size > MaxReadSize || len(op.Offsets) > MaxPointerDepth {
		return nil, false
	}
	addr := op.Offset
	if !op.Absolute {
		base, ok := lookupModule(modules, main, op.Module)
		if !ok {
			return nil, false
		}
		addr = base + op.Offset
	}
	return Chase(read, is64, addr, op.Offsets, op.Size)
}

// writeOp resolves one range and writes it. read and write are called
// outside any process lock. A bad page can stall, and the next poll has
// to start.
func writeOp(modules map[string]uint64, main string, is64 bool, op WriteOp, read func(uint64, int) ([]byte, bool), write func(uint64, []byte) bool) bool {
	if len(op.Data) == 0 || len(op.Data) > MaxReadSize || len(op.Offsets) > MaxPointerDepth {
		return false
	}
	addr := op.Offset
	if !op.Absolute {
		base, ok := lookupModule(modules, main, op.Module)
		if !ok {
			return false
		}
		addr = base + op.Offset
	}
	final, ok := Resolve(read, is64, addr, op.Offsets)
	if !ok {
		return false
	}
	return write(final, op.Data)
}

func lookupModule(modules map[string]uint64, main, name string) (uint64, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = main
	}
	if name == "" {
		return 0, false
	}
	if base, ok := modules[name]; ok {
		return base, true
	}
	for key, base := range modules {
		if strings.EqualFold(key, name) {
			return base, true
		}
	}
	bare := strings.TrimSuffix(strings.ToLower(name), ".exe")
	for key, base := range modules {
		keyBare := strings.TrimSuffix(strings.ToLower(key), ".exe")
		if keyBare == bare {
			return base, true
		}
	}
	return 0, false
}

// matchExe reports whether a process basename is the requested executable.
// An empty filter matches every process. A filter that ends in .exe also
// matches that name with the suffix removed, so LaMulanaWin.exe matches
// LaMulanaWin. Any other filter is the whole basename. LaMulana does not
// match lamulana.exe, and LaMulana.bin.x86 does not match a different file.
func matchExe(exe, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	exe = strings.ToLower(exe)
	filter = strings.ToLower(filter)
	if exe == filter {
		return true
	}
	if strings.HasSuffix(filter, ".exe") {
		return strings.TrimSuffix(exe, ".exe") == strings.TrimSuffix(filter, ".exe")
	}
	return false
}

// rememberWindow keeps one title per process. A later empty title does
// not replace a title that was already seen.
func rememberWindow(found map[uint32]string, pid uint32, title string) {
	if pid == 0 {
		return
	}
	if previous, ok := found[pid]; ok && previous != "" {
		return
	}
	found[pid] = title
}

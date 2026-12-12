package pcmemory

import "encoding/binary"

// MaxReadSize is the most bytes one op may return. EmoTracker rejects a
// larger memory.json size before it sends the request.
const MaxReadSize = 64 * 1024

// MaxPointerDepth is how many offsets one chain may contain.
const MaxPointerDepth = 16

// MaxOps is how many ranges one Read or Write may contain.
const MaxOps = 256

// Resolve follows a Cheat Engine pointer chain and returns the final
// address. start is the first address. Each offset is applied after a
// dereference. The last offset is not dereferenced. A zero pointer stops
// the chain. An empty offset list returns start.
func Resolve(read func(addr uint64, n int) ([]byte, bool), is64 bool, start uint64, offsets []uint64) (uint64, bool) {
	if len(offsets) > MaxPointerDepth {
		return 0, false
	}

	addr := start
	ptrSize := 4
	if is64 {
		ptrSize = 8
	}
	for _, off := range offsets {
		raw, ok := read(addr, ptrSize)
		if !ok || len(raw) != ptrSize {
			return 0, false
		}
		var ptr uint64
		if is64 {
			ptr = binary.LittleEndian.Uint64(raw)
		} else {
			ptr = uint64(binary.LittleEndian.Uint32(raw))
		}
		if ptr == 0 {
			return 0, false
		}
		addr = ptr + off
	}
	return addr, true
}

// Chase follows a Cheat Engine pointer chain. start is the first address.
// Each offset is applied after a dereference. The last offset is not
// dereferenced. A zero pointer stops the chain.
func Chase(read func(addr uint64, n int) ([]byte, bool), is64 bool, start uint64, offsets []uint64, size int) ([]byte, bool) {
	if size <= 0 || size > MaxReadSize || len(offsets) > MaxPointerDepth {
		return nil, false
	}
	addr, ok := Resolve(read, is64, start, offsets)
	if !ok {
		return nil, false
	}
	return read(addr, size)
}

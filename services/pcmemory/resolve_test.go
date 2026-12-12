package pcmemory

import "testing"

func TestChaseAddsTheLastOffsetWithoutDereferencingIt(t *testing.T) {
	mem := map[uint64][]byte{
		0x1000: u64(0x2000),
		0x2010: u64(0x3000),
		0x3004: {0x11, 0x22, 0x33, 0x44},
	}

	got, ok := Chase(readMap(mem), true, 0x1000, []uint64{0x10, 0x4}, 4)
	if !ok {
		t.Fatal("chase failed")
	}
	if string(got) != string([]byte{0x11, 0x22, 0x33, 0x44}) {
		t.Fatalf("bytes = %x", got)
	}
}

func TestChaseStopsOnAZeroPointer(t *testing.T) {
	mem := map[uint64][]byte{
		0x1000: u64(0),
	}
	_, ok := Chase(readMap(mem), true, 0x1000, []uint64{0x10}, 4)
	if ok {
		t.Fatal("zero pointer was treated as a hit")
	}
}

func TestChaseReadsA32BitPointer(t *testing.T) {
	mem := map[uint64][]byte{
		0x1000: {0x00, 0x20, 0x00, 0x00},
		0x2008: {0x7F},
	}
	got, ok := Chase(readMap(mem), false, 0x1000, []uint64{0x8}, 1)
	if !ok {
		t.Fatal("chase failed")
	}
	if len(got) != 1 || got[0] != 0x7F {
		t.Fatalf("bytes = %x", got)
	}
}

func TestChaseRejectsAnEmptyRead(t *testing.T) {
	_, ok := Chase(readMap(nil), true, 0x1000, nil, 0)
	if ok {
		t.Fatal("size 0 was accepted")
	}
}

func TestWriteOpAddsTheLastOffsetWithoutDereferencingIt(t *testing.T) {
	mem := map[uint64][]byte{
		0x1000: u64(0x2000),
		0x2004: {0, 0, 0, 0},
	}
	ok := writeOp(nil, "", true, WriteOp{
		Offset:   0x1000,
		Absolute: true,
		Offsets:  []uint64{4},
		Data:     []byte{0x11, 0x22},
	}, readMap(mem), writeMap(mem))
	if !ok {
		t.Fatal("write failed")
	}
	if mem[0x2004][0] != 0x11 || mem[0x2004][1] != 0x22 {
		t.Fatalf("bytes = %x", mem[0x2004])
	}
}

func TestWriteOpStopsOnAZeroPointer(t *testing.T) {
	mem := map[uint64][]byte{
		0x1000: u64(0),
		0x2004: {0x55},
	}
	ok := writeOp(nil, "", true, WriteOp{
		Offset:   0x1000,
		Absolute: true,
		Offsets:  []uint64{4},
		Data:     []byte{0x11},
	}, readMap(mem), writeMap(mem))
	if ok {
		t.Fatal("zero pointer was written")
	}
	if mem[0x2004][0] != 0x55 {
		t.Fatalf("target changed to %x", mem[0x2004][0])
	}
}

func writeMap(mem map[uint64][]byte) func(uint64, []byte) bool {
	return func(addr uint64, data []byte) bool {
		for base, block := range mem {
			if addr < base || addr+uint64(len(data)) > base+uint64(len(block)) {
				continue
			}
			copy(block[int(addr-base):], data)
			return true
		}
		return false
	}
}

func u64(v uint64) []byte {
	buf := make([]byte, 8)
	buf[0] = byte(v)
	buf[1] = byte(v >> 8)
	buf[2] = byte(v >> 16)
	buf[3] = byte(v >> 24)
	buf[4] = byte(v >> 32)
	buf[5] = byte(v >> 40)
	buf[6] = byte(v >> 48)
	buf[7] = byte(v >> 56)
	return buf
}

func readMap(mem map[uint64][]byte) func(uint64, int) ([]byte, bool) {
	return func(addr uint64, n int) ([]byte, bool) {
		for base, block := range mem {
			if addr < base || addr+uint64(n) > base+uint64(len(block)) {
				continue
			}
			start := int(addr - base)
			out := make([]byte, n)
			copy(out, block[start:start+n])
			return out, true
		}
		return nil, false
	}
}

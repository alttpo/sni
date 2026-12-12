//go:build windows

package pcmemory

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestReadThisProcess(t *testing.T) {
	reader := NewReader()
	defer reader.Close()

	pid := uint32(os.Getpid())
	modules, err := reader.Modules(pid)
	if err != nil {
		t.Fatal(err)
	}
	if !modules.Alive {
		t.Fatal("this process did not open")
	}
	if !modules.Is64 {
		t.Fatal("expected a 64-bit test process")
	}
	if modules.MainModule == "" || modules.Modules[modules.MainModule] == 0 {
		t.Fatalf("main module = %q bases = %d", modules.MainModule, len(modules.Modules))
	}

	base := modules.Modules[modules.MainModule]
	mz, err := reader.Read(pid, []Op{{Offset: base, Absolute: true, Size: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if !mz.Alive || len(mz.Hits) != 1 || !mz.Hits[0].OK {
		t.Fatalf("mz read alive=%v hits=%v", mz.Alive, mz.Hits)
	}
	if string(mz.Hits[0].Data) != "MZ" {
		t.Fatalf("module header = %q", mz.Hits[0].Data)
	}

	const payload = 16
	page, err := windows.VirtualAlloc(0, payload, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.VirtualFree(page, 0, windows.MEM_RELEASE)

	slot, err := windows.VirtualAlloc(0, 8, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.VirtualFree(slot, 0, windows.MEM_RELEASE)

	bytes := unsafe.Slice((*byte)(unsafe.Pointer(page)), payload)
	copy(bytes[4:], []byte{0x11, 0x22, 0x33, 0x44})
	*(*uint64)(unsafe.Pointer(slot)) = uint64(page)

	// Start at slot, which holds the payload address. The offset 4 is added
	// to that pointer and is not dereferenced.
	got, err := reader.Read(pid, []Op{{
		Offset:   uint64(slot),
		Absolute: true,
		Offsets:  []uint64{4},
		Size:     4,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Alive || len(got.Hits) != 1 || !got.Hits[0].OK {
		t.Fatalf("pointer read alive=%v hits=%v", got.Alive, got.Hits)
	}
	if string(got.Hits[0].Data) != string([]byte{0x11, 0x22, 0x33, 0x44}) {
		t.Fatalf("pointer bytes = %x", got.Hits[0].Data)
	}

	// A zero pointer keeps the read failed so the caller can retain the
	// previous value.
	*(*uint64)(unsafe.Pointer(slot)) = 0
	miss, err := reader.Read(pid, []Op{{
		Offset:   uint64(slot),
		Absolute: true,
		Offsets:  []uint64{4},
		Size:     4,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !miss.Alive || len(miss.Hits) != 1 || miss.Hits[0].OK {
		t.Fatal("zero pointer should miss without killing the process")
	}

	path, err := reader.ImagePath(pid)
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		t.Fatal("empty image path")
	}
	if !stringsEqualFold(filepath.Base(path), modules.MainModule) && !stringsEqualFold(filepath.Base(path), filepath.Base(os.Args[0])) {
		t.Fatalf("image %q main %q", path, modules.MainModule)
	}
}

func TestWriteThisProcess(t *testing.T) {
	reader := NewReader()
	defer reader.Close()

	pid := uint32(os.Getpid())
	page, err := windows.VirtualAlloc(0, 16, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.VirtualFree(page, 0, windows.MEM_RELEASE)

	slot, err := windows.VirtualAlloc(0, 8, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.VirtualFree(slot, 0, windows.MEM_RELEASE)
	*(*uint64)(unsafe.Pointer(slot)) = uint64(page)

	wrote, err := reader.Write(pid, []WriteOp{{
		Offset:   uint64(slot),
		Absolute: true,
		Offsets:  []uint64{4},
		Data:     []byte{0x11, 0x22, 0x33, 0x44},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !wrote.Alive || len(wrote.Hits) != 1 || !wrote.Hits[0].OK {
		t.Fatalf("write alive=%v hits=%v", wrote.Alive, wrote.Hits)
	}

	got := unsafe.Slice((*byte)(unsafe.Pointer(page)), 16)
	if got[4] != 0x11 || got[5] != 0x22 || got[6] != 0x33 || got[7] != 0x44 {
		t.Fatalf("page = %x", got)
	}

	// A write at address 0 misses. The process stays open.
	miss, err := reader.Write(pid, []WriteOp{{
		Offset:   0,
		Absolute: true,
		Data:     []byte{1, 2, 3, 4},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !miss.Alive || len(miss.Hits) != 1 || miss.Hits[0].OK {
		t.Fatal("bad address should miss without killing the process")
	}
}

func TestListFindsThisProcess(t *testing.T) {
	reader := NewReader()
	defer reader.Close()

	name := filepath.Base(os.Args[0])
	found, err := reader.List(name, false)
	if err != nil {
		t.Fatal(err)
	}
	pid := uint32(os.Getpid())
	for _, process := range found {
		if process.PID == pid {
			return
		}
	}
	t.Fatalf("pid %d (%s) was not in the list", pid, name)
}

func stringsEqualFold(a, b string) bool {
	return len(a) == len(b) && equalFold(a, b)
}

func equalFold(a, b string) bool {
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

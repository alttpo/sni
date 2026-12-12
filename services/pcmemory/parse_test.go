package pcmemory

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestElfClass(t *testing.T) {
	is64, ok := elfIs64([]byte{0x7f, 'E', 'L', 'F', 2})
	if !ok || !is64 {
		t.Fatalf("64-bit header ok=%v is64=%v", ok, is64)
	}
	is64, ok = elfIs64([]byte{0x7f, 'E', 'L', 'F', 1})
	if !ok || is64 {
		t.Fatalf("32-bit header ok=%v is64=%v", ok, is64)
	}
	if _, ok = elfIs64([]byte("MZ")); ok {
		t.Fatal("a DOS header is not ELF")
	}
}

func TestProcStartTime(t *testing.T) {
	fields := make([]string, 20)
	for i := range fields {
		fields[i] = "0"
	}
	fields[0] = "S"
	fields[19] = "4242"
	stat := "12 (we)ird) " + strings.Join(fields, " ")
	got, ok := procStartTime(stat)
	if !ok || got != 4242 {
		t.Fatalf("starttime ok=%v value=%d", ok, got)
	}
	if _, ok = procStartTime("no comm"); ok {
		t.Fatal("a stat line without comm should fail")
	}
}

func TestParseProcMaps(t *testing.T) {
	text := "" +
		"00400000-00401000 r--p 00000000 08:01 1 /usr/bin/game\n" +
		"00401000-00402000 r-xp 00001000 08:01 1 /usr/bin/game\n" +
		"7f0000000000-7f0000001000 r--p 00000000 08:01 2 /lib/x86_64-linux-gnu/libc.so.6\n" +
		"7fff00000000-7fff00001000 rw-p 00000000 00:00 0 [stack]\n" +
		"01000000-01001000 r--p 00000000 08:01 3 /home/a b/old (deleted)\n"
	found := parseProcMaps(text)
	if found["game"] != 0x400000 {
		t.Fatalf("game base = %#x", found["game"])
	}
	if found["libc.so.6"] != 0x7f0000000000 {
		t.Fatalf("libc base = %#x", found["libc.so.6"])
	}
	if found["old"] != 0x1000000 {
		t.Fatalf("deleted base = %#x", found["old"])
	}
	if _, ok := found["[stack]"]; ok {
		t.Fatal("stack should not be a module")
	}
}

func TestParseDyldImages(t *testing.T) {
	mem := map[uint64][]byte{}
	header := make([]byte, 16)
	binary.LittleEndian.PutUint32(header[4:8], 2)
	binary.LittleEndian.PutUint64(header[8:16], 0x2000)
	array := make([]byte, 48)
	binary.LittleEndian.PutUint64(array[0:8], 0x400000)
	binary.LittleEndian.PutUint64(array[8:16], 0x3000)
	binary.LittleEndian.PutUint64(array[24:32], 0x500000)
	binary.LittleEndian.PutUint64(array[32:40], 0x3100)
	mem[0x2000] = array
	mem[0x3000] = append([]byte("/Applications/Game.app/Contents/MacOS/Game"), 0)
	mem[0x3100] = append([]byte("/usr/lib/libSystem.dylib"), 0)

	read := func(addr uint64, n int) ([]byte, bool) {
		blob, ok := mem[addr]
		if !ok {
			return nil, false
		}
		out := make([]byte, n)
		copy(out, blob)
		return out, true
	}
	main, modules, ok := parseDyldImages(true, header, read)
	if !ok || main != "Game" {
		t.Fatalf("main=%q ok=%v", main, ok)
	}
	if modules["Game"] != 0x400000 || modules["libSystem.dylib"] != 0x500000 {
		t.Fatalf("modules = %#v", modules)
	}

	if _, _, ok = parseDyldImages(true, header[:8], read); ok {
		t.Fatal("a short header should fail")
	}
}

func TestReadOpUsesTheModuleName(t *testing.T) {
	modules := map[string]uint64{"Game.exe": 0x1000}
	got, ok := readOp(modules, "Game.exe", true, Op{Module: "game", Offset: 0x20, Size: 4}, func(at uint64, n int) ([]byte, bool) {
		if at != 0x1020 || n != 4 {
			t.Fatalf("read at %#x size %d", at, n)
		}
		return []byte{1, 2, 3, 4}, true
	})
	if !ok || string(got) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("ok=%v data=%x", ok, got)
	}
}

func TestRememberWindowKeepsTheFirstTitle(t *testing.T) {
	found := map[uint32]string{}
	rememberWindow(found, 4, "")
	rememberWindow(found, 4, "Game")
	rememberWindow(found, 4, "Other")
	if found[4] != "Game" {
		t.Fatalf("title = %q", found[4])
	}
}

func TestParseDisplay(t *testing.T) {
	host, num, ok := parseDisplay(":0")
	if !ok || host != "" || num != 0 {
		t.Fatalf("local display host=%q num=%d ok=%v", host, num, ok)
	}
	host, num, ok = parseDisplay("localhost:1.0")
	if !ok || host != "localhost" || num != 1 {
		t.Fatalf("tcp display host=%q num=%d ok=%v", host, num, ok)
	}
	host, num, ok = parseDisplay("unix:2")
	if !ok || host != "" || num != 2 {
		t.Fatalf("unix display host=%q num=%d ok=%v", host, num, ok)
	}
	if _, _, ok = parseDisplay("nope"); ok {
		t.Fatal("missing display number should fail")
	}
}

func TestXauthCookie(t *testing.T) {
	file := xauthRecord(256, "", "1", "MIT-MAGIC-COOKIE-1", []byte{0xaa, 0xbb})
	file = append(file, xauthRecord(256, "", "0", "MIT-MAGIC-COOKIE-1", []byte{0x01})...)
	name, data, ok := xauthCookie(file, 1)
	if !ok || string(name) != "MIT-MAGIC-COOKIE-1" || string(data) != "\xaa\xbb" {
		t.Fatalf("cookie ok=%v name=%q data=%x", ok, name, data)
	}
	if _, _, ok = xauthCookie([]byte{1, 2, 3}, 0); ok {
		t.Fatal("a truncated authority file should fail")
	}
}

func TestSetupRootAndProperty(t *testing.T) {
	body := make([]byte, 48)
	binary.LittleEndian.PutUint16(body[16:18], 2)
	body[21] = 1
	copy(body[32:], []byte("ab"))
	binary.LittleEndian.PutUint32(body[44:48], 0x42)
	msg := make([]byte, 8+len(body))
	msg[0] = 1
	binary.LittleEndian.PutUint16(msg[6:8], uint16(len(body)/4))
	copy(msg[8:], body)
	root, ok := setupRoot(msg)
	if !ok || root != 0x42 {
		t.Fatalf("root=%#x ok=%v", root, ok)
	}

	reply := make([]byte, 40)
	reply[0] = 1
	reply[1] = 32
	binary.LittleEndian.PutUint32(reply[16:20], 2)
	binary.LittleEndian.PutUint32(reply[32:36], 7)
	binary.LittleEndian.PutUint32(reply[36:40], 8)
	format, data, ok := propertyBytes(reply)
	if !ok || format != 32 || len(data) != 8 || binary.LittleEndian.Uint32(data[:4]) != 7 {
		t.Fatalf("property format=%d data=%x ok=%v", format, data, ok)
	}
}

func xauthRecord(family uint16, addr, number, name string, data []byte) []byte {
	out := make([]byte, 2)
	binary.BigEndian.PutUint16(out, family)
	out = appendCounted(out, addr)
	out = appendCounted(out, number)
	out = appendCounted(out, name)
	out = appendCounted(out, string(data))
	return out
}

func appendCounted(out []byte, value string) []byte {
	n := make([]byte, 2)
	binary.BigEndian.PutUint16(n, uint16(len(value)))
	out = append(out, n...)
	return append(out, value...)
}

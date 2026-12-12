package pcmemory

import (
	"encoding/binary"
	"strconv"
	"strings"
)

func pad4(n int) int {
	return (n + 3) &^ 3
}

// parseDisplay splits a DISPLAY value. "unix:0.1" is display 0 on a
// local socket. A host means TCP port 6000+display.
func parseDisplay(value string) (host string, num int, ok bool) {
	value = strings.TrimSpace(value)
	colon := strings.LastIndex(value, ":")
	if colon < 0 {
		return "", 0, false
	}
	host = value[:colon]
	rest := value[colon+1:]
	if dot := strings.IndexByte(rest, '.'); dot >= 0 {
		rest = rest[:dot]
	}
	parsed, err := strconv.Atoi(rest)
	if err != nil || parsed < 0 {
		return "", 0, false
	}
	if host == "unix" {
		host = ""
	}
	return host, parsed, true
}

// xauthCookie finds the MIT-MAGIC-COOKIE-1 entry for a display number.
// A wildcard entry is used when the display number is not present.
func xauthCookie(file []byte, displayNum int) (name, data []byte, ok bool) {
	want := strconv.Itoa(displayNum)
	var wildName, wildData []byte
	for len(file) > 0 {
		if len(file) < 2 {
			return nil, nil, false
		}
		file = file[2:]
		var addr, number, authName, authData []byte
		var good bool
		addr, file, good = xauthField(file)
		if !good {
			return nil, nil, false
		}
		number, file, good = xauthField(file)
		if !good {
			return nil, nil, false
		}
		authName, file, good = xauthField(file)
		if !good {
			return nil, nil, false
		}
		authData, file, good = xauthField(file)
		if !good {
			return nil, nil, false
		}
		_ = addr
		if string(authName) != "MIT-MAGIC-COOKIE-1" || len(authData) == 0 {
			continue
		}
		if string(number) == want {
			return authName, authData, true
		}
		if len(number) == 0 && wildData == nil {
			wildName, wildData = authName, authData
		}
	}
	if wildData == nil {
		return nil, nil, false
	}
	return wildName, wildData, true
}

func xauthField(file []byte) (field, rest []byte, ok bool) {
	if len(file) < 2 {
		return nil, nil, false
	}
	n := int(binary.BigEndian.Uint16(file[:2]))
	file = file[2:]
	if n < 0 || len(file) < n {
		return nil, nil, false
	}
	return file[:n], file[n:], true
}

func handshakeRequest(authName, authData []byte) []byte {
	namePad := pad4(len(authName))
	dataPad := pad4(len(authData))
	buf := make([]byte, 12+namePad+dataPad)
	buf[0] = 'l'
	binary.LittleEndian.PutUint16(buf[2:4], 11)
	binary.LittleEndian.PutUint16(buf[6:8], uint16(len(authName)))
	binary.LittleEndian.PutUint16(buf[8:10], uint16(len(authData)))
	copy(buf[12:], authName)
	copy(buf[12+namePad:], authData)
	return buf
}

// setupRoot returns the first screen's root window from a little-endian
// connection-setup success reply, including its 8-byte prefix.
func setupRoot(msg []byte) (uint32, bool) {
	if len(msg) < 8 || msg[0] != 1 {
		return 0, false
	}
	extra := int(binary.LittleEndian.Uint16(msg[6:8])) * 4
	if extra < 40 || len(msg) < 8+extra {
		return 0, false
	}
	body := msg[8:]
	vendorLen := int(binary.LittleEndian.Uint16(body[16:18]))
	formats := int(body[21])
	off := 32 + pad4(vendorLen) + formats*8
	if off < 0 || off+4 > len(body) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(body[off : off+4]), true
}

func internAtomRequest(name string) []byte {
	raw := []byte(name)
	padded := pad4(len(raw))
	buf := make([]byte, 8+padded)
	buf[0] = 16
	binary.LittleEndian.PutUint16(buf[2:4], uint16(len(buf)/4))
	binary.LittleEndian.PutUint16(buf[4:6], uint16(len(raw)))
	copy(buf[8:], raw)
	return buf
}

func getPropertyRequest(window, property uint32) []byte {
	buf := make([]byte, 24)
	buf[0] = 20
	binary.LittleEndian.PutUint16(buf[2:4], 6)
	binary.LittleEndian.PutUint32(buf[4:8], window)
	binary.LittleEndian.PutUint32(buf[8:12], property)
	binary.LittleEndian.PutUint32(buf[20:24], 1024)
	return buf
}

func replyAtom(reply []byte) (uint32, bool) {
	if len(reply) < 12 || reply[0] != 1 {
		return 0, false
	}
	atom := binary.LittleEndian.Uint32(reply[8:12])
	if atom == 0 {
		return 0, false
	}
	return atom, true
}

func propertyBytes(reply []byte) (format byte, data []byte, ok bool) {
	if len(reply) < 32 || reply[0] != 1 {
		return 0, nil, false
	}
	format = reply[1]
	count := binary.LittleEndian.Uint32(reply[16:20])
	width := 0
	switch format {
	case 8:
		width = 1
	case 16:
		width = 2
	case 32:
		width = 4
	default:
		return 0, nil, false
	}
	nbytes := int(count) * width
	if nbytes < 0 || 32+nbytes > len(reply) {
		return 0, nil, false
	}
	return format, reply[32 : 32+nbytes], true
}

//go:build linux

package pcmemory

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// visibleXWindows maps a process to one window title. The list comes from
// the X11 root window, so XWayland clients are included. A native Wayland
// window has no entry. The bool is false when the display could not be
// queried, so the caller does not treat every process as windowless.
func visibleXWindows() (map[uint32]string, bool) {
	found := map[uint32]string{}
	display := os.Getenv("DISPLAY")
	host, num, ok := parseDisplay(display)
	if !ok {
		return found, false
	}
	conn, err := dialDisplay(host, num)
	if err != nil {
		return found, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(750 * time.Millisecond))

	authName, authData := displayCookie(num)
	if _, err = conn.Write(handshakeRequest(authName, authData)); err != nil {
		return found, false
	}
	setup, err := readSetup(conn)
	if err != nil {
		return found, false
	}
	root, ok := setupRoot(setup)
	if !ok || root == 0 {
		return found, false
	}

	clientList := intern(conn, "_NET_CLIENT_LIST")
	if clientList == 0 {
		clientList = intern(conn, "_NET_CLIENT_LIST_STACKING")
	}
	pidAtom := intern(conn, "_NET_WM_PID")
	nameAtom := intern(conn, "_NET_WM_NAME")
	legacyName := intern(conn, "WM_NAME")
	if clientList == 0 || pidAtom == 0 {
		return found, false
	}

	_, raw, ok := getProperty(conn, root, clientList)
	if !ok {
		return found, false
	}
	windows := raw
	if len(windows) > 2048*4 {
		windows = windows[:2048*4]
	}
	for i := 0; i+4 <= len(windows); i += 4 {
		window := binary.LittleEndian.Uint32(windows[i : i+4])
		if window == 0 {
			continue
		}
		_, pidRaw, ok := getProperty(conn, window, pidAtom)
		if !ok || len(pidRaw) < 4 {
			continue
		}
		pid := binary.LittleEndian.Uint32(pidRaw[:4])
		title := ""
		if nameAtom != 0 {
			_, text, ok := getProperty(conn, window, nameAtom)
			if ok {
				title = cleanTitle(text)
			}
		}
		if title == "" && legacyName != 0 {
			_, text, ok := getProperty(conn, window, legacyName)
			if ok {
				title = cleanTitle(text)
			}
		}
		rememberWindow(found, pid, title)
	}
	return found, true
}

func dialDisplay(host string, num int) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 500 * time.Millisecond}
	if host != "" {
		return dialer.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(6000+num)))
	}
	name := "/tmp/.X11-unix/X" + strconv.Itoa(num)
	conn, err := dialer.Dial("unix", "\x00"+name)
	if err == nil {
		return conn, nil
	}
	return dialer.Dial("unix", name)
}

func displayCookie(num int) (name, data []byte) {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil
		}
		path = filepath.Join(home, ".Xauthority")
	}
	file, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	authName, authData, ok := xauthCookie(file, num)
	if !ok {
		return nil, nil
	}
	return authName, authData
}

func readSetup(r io.Reader) ([]byte, error) {
	var prefix [8]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return nil, err
	}
	if prefix[0] != 1 {
		return nil, io.ErrUnexpectedEOF
	}
	extra := int(binary.LittleEndian.Uint16(prefix[6:8])) * 4
	if extra < 0 || extra > 1<<20 {
		return nil, io.ErrUnexpectedEOF
	}
	msg := make([]byte, 8+extra)
	copy(msg, prefix[:])
	if _, err := io.ReadFull(r, msg[8:]); err != nil {
		return nil, err
	}
	return msg, nil
}

func intern(conn io.ReadWriter, name string) uint32 {
	reply, err := xRoundTrip(conn, internAtomRequest(name))
	if err != nil {
		return 0
	}
	atom, ok := replyAtom(reply)
	if !ok {
		return 0
	}
	return atom
}

func getProperty(conn io.ReadWriter, window, property uint32) (byte, []byte, bool) {
	reply, err := xRoundTrip(conn, getPropertyRequest(window, property))
	if err != nil {
		return 0, nil, false
	}
	return propertyBytes(reply)
}

func xRoundTrip(conn io.ReadWriter, request []byte) ([]byte, error) {
	if _, err := conn.Write(request); err != nil {
		return nil, err
	}
	var header [32]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	if header[0] != 1 {
		return nil, io.ErrUnexpectedEOF
	}
	extra := binary.LittleEndian.Uint32(header[4:8])
	if extra > 1<<20 {
		return nil, io.ErrUnexpectedEOF
	}
	msg := make([]byte, 32+int(extra)*4)
	copy(msg, header[:])
	if extra > 0 {
		if _, err := io.ReadFull(conn, msg[32:]); err != nil {
			return nil, err
		}
	}
	return msg, nil
}

func cleanTitle(text []byte) string {
	end := len(text)
	for end > 0 && (text[end-1] == 0 || text[end-1] == ' ') {
		end--
	}
	if end == 0 {
		return ""
	}
	return string(text[:end])
}

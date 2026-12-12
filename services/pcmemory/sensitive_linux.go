//go:build linux

package pcmemory

import (
	"os"
	"strconv"
	"strings"
)

// Operating-system directories. /usr/local, /usr/games, /opt, and home
// directories are intentionally absent so a packaged or user-installed
// game can still be opened.
var linuxSensitiveRoots = []string{
	"/bin",
	"/sbin",
	"/lib",
	"/lib64",
	"/usr/bin",
	"/usr/sbin",
	"/usr/lib",
	"/usr/lib64",
	"/usr/libexec",
}

// linuxExecutableAllowed refuses an operating-system path, a setuid or
// setgid file, and a process whose executable cannot be identified.
func linuxExecutableAllowed(path string, pid uint32) bool {
	path = strings.TrimSuffix(path, " (deleted)")
	if !resolvedAllowed(path, linuxSensitiveRoots, false) {
		return false
	}
	info, err := os.Stat("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/exe")
	if err != nil {
		return false
	}
	if modePrivileged(info.Mode()) {
		return false
	}
	return allowlistAllows(path)
}

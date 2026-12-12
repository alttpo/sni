//go:build windows

package pcmemory

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// windowsPathAllowed refuses an executable under the Windows directory.
// Store games live in Program Files\WindowsApps, outside that directory.
// An empty path is refused.
func windowsPathAllowed(path string) bool {
	path = strings.TrimPrefix(path, `\\?\`)
	path = strings.TrimPrefix(path, `\??\`)
	windir, err := windows.GetWindowsDirectory()
	if err != nil || windir == "" {
		windir = os.Getenv("SystemRoot")
	}
	if windir == "" {
		return false
	}
	if !resolvedAllowed(path, []string{windir}, true) {
		return false
	}
	return allowlistAllows(path)
}

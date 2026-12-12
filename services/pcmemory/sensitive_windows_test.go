//go:build windows

package pcmemory

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsDirectoryIsRefused(t *testing.T) {
	windir, err := windows.GetWindowsDirectory()
	if err != nil || windir == "" {
		t.Fatal(err)
	}
	cmd := filepath.Join(windir, "System32", "cmd.exe")
	if windowsPathAllowed(cmd) {
		t.Fatalf("allowed %s", cmd)
	}
	cased := strings.ToLower(cmd)
	if windowsPathAllowed(cased) {
		t.Fatalf("allowed %s", cased)
	}
	prefixed := `\\?\` + cmd
	if windowsPathAllowed(prefixed) {
		t.Fatalf("allowed %s", prefixed)
	}
	if windowsPathAllowed(filepath.Join(windir+".old", "cmd.exe")) {
		t.Fatalf("unlisted sibling of %s was allowed", windir)
	}
	game := filepath.Join(t.TempDir(), "Ship.exe")
	if windowsPathAllowed(game) {
		t.Fatalf("unlisted %s was allowed", game)
	}
	if windowsPathAllowed("") {
		t.Fatal("empty path was allowed")
	}
}

func TestAllowlistDoesNotOverrideTheWindowsDirectory(t *testing.T) {
	windir, err := windows.GetWindowsDirectory()
	if err != nil || windir == "" {
		t.Fatal(err)
	}
	cmd := filepath.Join(windir, "System32", "cmd.exe")
	withAllowlist(t, cmd+"\n"+windir+string(filepath.Separator)+"\n")
	if windowsPathAllowed(cmd) {
		t.Fatal("the Windows directory was allowed by the allowlist")
	}
}

func TestAllowlistPermitsANamedProgram(t *testing.T) {
	game := filepath.Join(t.TempDir(), "Ship.exe")
	if windowsPathAllowed(game) {
		t.Fatal("unlisted program was allowed")
	}
	withAllowlist(t, "Ship.exe\n")
	if !windowsPathAllowed(game) {
		t.Fatal("listed program was refused")
	}
	other := filepath.Join(filepath.Dir(game), "Other.exe")
	if windowsPathAllowed(other) {
		t.Fatal("a different program was allowed")
	}
}

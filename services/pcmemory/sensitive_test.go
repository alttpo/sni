package pcmemory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWithinDirRequiresABoundary(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "bin", "tool")
	if !withinDir(inside, root, true) {
		t.Fatalf("inside %s", inside)
	}
	if withinDir(root+".old", root, true) {
		t.Fatalf("sibling matched %s", root)
	}
	if withinDir(filepath.Join(root+".old", "tool"), root, true) {
		t.Fatalf("sibling file matched %s", root)
	}
}

func TestPathAllowedRefusesEmptyAndSensitiveRoots(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "System32", "cmd.exe")
	if pathAllowed("", []string{root}, true) {
		t.Fatal("empty path was allowed")
	}
	if pathAllowed("relative.exe", []string{root}, true) {
		t.Fatal("relative path was allowed")
	}
	if pathAllowed(inside, []string{root}, true) {
		t.Fatal("path inside the root was allowed")
	}
	game := filepath.Join(filepath.Dir(root), "Ship.exe")
	if !pathAllowed(game, []string{root}, false) {
		t.Fatal("path outside the root was refused")
	}
}

func TestModePrivileged(t *testing.T) {
	if !modePrivileged(os.ModeSetuid | 0755) {
		t.Fatal("setuid")
	}
	if !modePrivileged(os.ModeSetgid | 0755) {
		t.Fatal("setgid")
	}
	if modePrivileged(0755) {
		t.Fatal("plain mode")
	}
}

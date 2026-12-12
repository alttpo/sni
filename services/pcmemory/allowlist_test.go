package pcmemory

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "pc-allow")
	if err != nil {
		panic(err)
	}
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	path := filepath.Join(dir, allowlistFilename)
	body := filepath.Base(exe) + "\n" + exe + "\n"
	if err = os.WriteFile(path, []byte(body), 0644); err != nil {
		panic(err)
	}
	setAllowlistPath(path)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func withAllowlist(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, allowlistFilename)
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	previous := allowOverride
	setAllowlistPath(path)
	t.Cleanup(func() {
		setAllowlistPath(previous)
	})
}

func TestWhitelistTemplateAllowsNothing(t *testing.T) {
	rules := parseAllowlist([]byte(whitelistTemplate()))
	if len(rules) != 0 {
		t.Fatalf("template allowed %d entries", len(rules))
	}
}

func TestAllowlistRequiresAnEntry(t *testing.T) {
	ship := filepath.Join(t.TempDir(), "Ship.exe")
	withAllowlist(t, "# nothing\n\n")
	if allowlistAllows(ship) {
		t.Fatal("empty allowlist permitted a program")
	}
}

func TestAllowlistNameMatchesTheFileName(t *testing.T) {
	root := t.TempDir()
	ship := filepath.Join(root, "Ship.exe")
	helper := filepath.Join(root, "ShipHelper.exe")
	withAllowlist(t, "Ship\n")
	if !allowlistAllows(ship) {
		t.Fatal("Ship did not match Ship.exe")
	}
	if allowlistAllows(helper) {
		t.Fatal("Ship matched ShipHelper.exe")
	}
	withAllowlist(t, "ship.exe\n")
	folded := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if folded && !allowlistAllows(ship) {
		t.Fatal("ship.exe did not match Ship.exe")
	}
	if !folded && allowlistAllows(ship) {
		t.Fatal("different case matched")
	}
}

func TestAllowlistPathAndFolder(t *testing.T) {
	root := t.TempDir()
	ship := filepath.Join(root, "Ship.exe")
	other := filepath.Join(root, "sub", "Ship.exe")
	withAllowlist(t, ship+"\n")
	if !allowlistAllows(ship) {
		t.Fatal("full path did not match")
	}
	if allowlistAllows(other) {
		t.Fatal("full path matched a different file")
	}

	withAllowlist(t, root+string(filepath.Separator)+"\n")
	nested := filepath.Join(root, "sub", "Game.exe")
	if !allowlistAllows(nested) {
		t.Fatal("folder did not match a program inside it")
	}
	outside := filepath.Join(filepath.Dir(root), "Game.exe")
	if allowlistAllows(outside) {
		t.Fatal("folder matched a program outside it")
	}
	sibling := filepath.Join(root+".old", "Game.exe")
	if allowlistAllows(sibling) {
		t.Fatal("folder matched its sibling")
	}
}

func TestAllowlistIgnoresARelativePath(t *testing.T) {
	ship := filepath.Join(t.TempDir(), "Ship.exe")
	withAllowlist(t, "Games\\Ship.exe\n")
	if allowlistAllows(ship) {
		t.Fatal("relative path was accepted")
	}
}

func TestAllowlistReloadsWhenTheFileChanges(t *testing.T) {
	root := t.TempDir()
	ship := filepath.Join(root, "Ship.exe")
	other := filepath.Join(root, "Other.exe")
	path := filepath.Join(t.TempDir(), allowlistFilename)
	if err := os.WriteFile(path, []byte("Ship.exe\n"), 0644); err != nil {
		t.Fatal(err)
	}
	previous := allowOverride
	setAllowlistPath(path)
	t.Cleanup(func() { setAllowlistPath(previous) })

	if !allowlistAllows(ship) || allowlistAllows(other) {
		t.Fatal("initial allowlist")
	}
	if err := os.WriteFile(path, []byte("Other.exe\n# second write is longer\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if allowlistAllows(ship) || !allowlistAllows(other) {
		t.Fatal("allowlist did not reload")
	}
}

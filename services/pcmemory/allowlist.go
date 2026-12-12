package pcmemory

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"sni/cmd/sni/config"
)

const allowlistFilename = "pc-whitelist.txt"

const (
	allowName = iota
	allowFile
	allowDir
)

type allowRule struct {
	kind int
	text string
}

var (
	allowMu       sync.Mutex
	allowOverride string
	allowPath     string
	allowMod      time.Time
	allowSize     int64
	allowErr      string
	allowRules    []allowRule
)

// setAllowlistPath points the reader at one file. Tests use it so they do
// not read or create the real config file. An empty path restores the default.
func setAllowlistPath(path string) {
	allowMu.Lock()
	allowOverride = path
	allowPath = ""
	allowErr = ""
	allowRules = nil
	allowMu.Unlock()
}

// prepareAllowlist writes a commented explanation the first time the default
// file is missing. The examples are comments, so nothing is allowed until
// the user adds a program.
func prepareAllowlist() {
	if allowOverride != "" {
		return
	}
	path := defaultAllowlistPath()
	if path == "" {
		log.Printf("pc: whitelist is not available; no program can be read\n")
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err == nil {
		_, writeErr := f.WriteString(whitelistTemplate())
		closeErr := f.Close()
		if writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			_ = os.Remove(path)
			log.Printf("pc: whitelist %s could not be created: %s\n", path, writeErr)
			return
		}
		log.Printf("pc: wrote %s\n", path)
	} else if !os.IsExist(err) {
		log.Printf("pc: whitelist %s: %s\n", path, err)
		return
	}
	currentRules()
}

func whitelistTemplate() string {
	text := "# Programs SNI-PC is allowed to read and write.\n" +
		"# One program per line. A line starting with # is a comment.\n" +
		"# The lines below are examples. Remove the # in front of a line to use it.\n" +
		"#\n" +
		"# A file name matches that program in any folder.\n" +
		"# Ship also matches Ship.exe. It does not match ShipHelper.exe.\n" +
		"#   Ship.exe\n" +
		"#\n" +
		"# A full path matches only that file:\n" +
		"#   D:\\Games\\Ship\\Ship.exe\n" +
		"#\n" +
		"# A folder matches every program under it. End the line with a slash:\n" +
		"#   D:\\Games\\\n" +
		"#\n" +
		"# Operating-system programs are refused even when they are listed here.\n" +
		"# SNI reloads this file when it changes. A restart is not required.\n"
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}

func defaultAllowlistPath() string {
	if config.Dir == "" {
		return ""
	}
	return filepath.Join(config.Dir, allowlistFilename)
}

// allowlistAllows reports whether the user listed this executable.
// The operating-system check is separate and still applies.
func allowlistAllows(path string) bool {
	path = strings.TrimPrefix(path, `\\?\`)
	path = strings.TrimPrefix(path, `\??\`)
	cleaned, ok := cleanAbsolute(path)
	if !ok {
		return false
	}
	rules := currentRules()
	if ruleMatches(rules, cleaned) {
		return true
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil || resolved == cleaned {
		return false
	}
	resolved, ok = cleanAbsolute(resolved)
	if !ok {
		return false
	}
	return ruleMatches(rules, resolved)
}

func ruleMatches(rules []allowRule, path string) bool {
	fold := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	base := filepath.Base(path)
	for _, rule := range rules {
		switch rule.kind {
		case allowName:
			if nameMatches(rule.text, base, fold) {
				return true
			}
		case allowFile:
			if sameText(rule.text, path, fold) {
				return true
			}
		case allowDir:
			if withinDir(path, rule.text, fold) {
				return true
			}
		}
	}
	return false
}

func nameMatches(entry, base string, fold bool) bool {
	if sameText(entry, base, fold) {
		return true
	}
	// "Ship" matches Ship.exe. It does not match ShipHelper.exe.
	if !strings.HasSuffix(strings.ToLower(entry), ".exe") {
		return sameText(entry+".exe", base, fold)
	}
	return false
}

func sameText(a, b string, fold bool) bool {
	if fold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func currentRules() []allowRule {
	allowMu.Lock()
	defer allowMu.Unlock()

	path := allowOverride
	if path == "" {
		path = defaultAllowlistPath()
	}
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		msg := err.Error()
		if allowPath != path || allowErr != msg {
			log.Printf("pc: whitelist %s: %s\n", path, err)
			allowPath = path
			allowErr = msg
			allowRules = nil
		}
		return nil
	}
	mod := info.ModTime()
	size := info.Size()
	if allowPath == path && allowErr == "" && allowMod.Equal(mod) && allowSize == size {
		return allowRules
	}
	data, err := os.ReadFile(path)
	if err != nil {
		msg := err.Error()
		if allowPath != path || allowErr != msg {
			log.Printf("pc: whitelist %s: %s\n", path, err)
			allowPath = path
			allowErr = msg
			allowRules = nil
		}
		return nil
	}
	rules := parseAllowlist(data)
	log.Printf("pc: whitelist %s allows %d entries\n", path, len(rules))
	allowPath = path
	allowMod = mod
	allowSize = size
	allowErr = ""
	allowRules = rules
	return rules
}

func parseAllowlist(data []byte) []allowRule {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var rules []allowRule
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule, ok := parseAllowEntry(line)
		if !ok {
			log.Printf("pc: whitelist ignored %q because it is not a file name or a full path\n", line)
			continue
		}
		rules = append(rules, rule)
	}
	return rules
}

func parseAllowEntry(line string) (allowRule, bool) {
	if !strings.ContainsAny(line, `/\`) {
		return allowRule{kind: allowName, text: line}, true
	}
	directory := strings.HasSuffix(line, "/") || strings.HasSuffix(line, `\`)
	cleaned := filepath.Clean(line)
	if !filepath.IsAbs(cleaned) {
		return allowRule{}, false
	}
	if directory {
		return allowRule{kind: allowDir, text: cleaned}, true
	}
	return allowRule{kind: allowFile, text: cleaned}, true
}

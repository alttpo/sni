package pcmemory

import (
	"os"
	"path/filepath"
	"strings"
)

// pathAllowed reports whether an executable path may be listed or opened.
// A relative or empty path is refused, so a missing image name cannot be
// treated as a game.
func pathAllowed(path string, roots []string, fold bool) bool {
	cleaned, ok := cleanAbsolute(path)
	if !ok {
		return false
	}
	for _, root := range roots {
		if withinDir(cleaned, root, fold) {
			return false
		}
	}
	return true
}

// resolvedAllowed applies pathAllowed to the path and, when the path is a
// symlink, to its target. A game-folder alias of a system binary is refused.
// A path that cannot be resolved is judged on its own.
func resolvedAllowed(path string, roots []string, fold bool) bool {
	if !pathAllowed(path, roots, fold) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved == path {
		return true
	}
	return pathAllowed(resolved, roots, fold)
}

func cleanAbsolute(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return "", false
	}
	return path, true
}

// withinDir reports whether path is dir or a file inside it.
// A sibling such as dir + ".old" does not match. fold is for volumes
// that compare paths without case.
func withinDir(path, dir string, fold bool) bool {
	path = filepath.Clean(path)
	dir = filepath.Clean(dir)
	if path == "." || dir == "." {
		return false
	}
	if fold {
		path = strings.ToLower(path)
		dir = strings.ToLower(dir)
	}
	if path == dir {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(dir, sep) {
		dir += sep
	}
	return strings.HasPrefix(path, dir)
}

func modePrivileged(mode os.FileMode) bool {
	return mode&os.ModeSetuid != 0 || mode&os.ModeSetgid != 0
}

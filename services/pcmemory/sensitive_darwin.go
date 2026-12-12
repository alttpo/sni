//go:build darwin

package pcmemory

// /System by itself is not a root. On macOS the user data volume is
// visible at /System/Volumes/Data, and that prefix would refuse games.
var darwinSensitiveRoots = []string{
	"/System/Library",
	"/System/Applications",
	"/bin",
	"/sbin",
	"/usr/bin",
	"/usr/sbin",
	"/usr/libexec",
	"/Applications/Utilities",
}

func darwinPathAllowed(path string) bool {
	if !resolvedAllowed(path, darwinSensitiveRoots, true) {
		return false
	}
	return allowlistAllows(path)
}

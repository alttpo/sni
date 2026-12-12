package pcmemory

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strconv"
	"strings"
)

func elfIs64(header []byte) (is64 bool, ok bool) {
	if len(header) < 5 || header[0] != 0x7f || header[1] != 'E' || header[2] != 'L' || header[3] != 'F' {
		return false, false
	}
	switch header[4] {
	case 1:
		return false, true
	case 2:
		return true, true
	default:
		return false, false
	}
}

// procStartTime reads field 22 from /proc/pid/stat. The comm field is
// wrapped in parentheses and may itself contain spaces and ')'.
func procStartTime(stat string) (uint64, bool) {
	end := strings.LastIndex(stat, ")")
	if end < 0 || end+2 >= len(stat) {
		return 0, false
	}
	fields := strings.Fields(stat[end+1:])
	// starttime is the 20th field after comm: state is field 3, starttime is field 22.
	if len(fields) < 20 {
		return 0, false
	}
	value, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

// parseProcMaps returns the first load address of each file. Pseudo
// mappings such as [heap] and [stack] are skipped. A later mapping of
// the same file name does not replace the first.
func parseProcMaps(text string) map[string]uint64 {
	found := map[string]uint64{}
	for _, line := range strings.Split(text, "\n") {
		path, start, ok := procMapLine(line)
		if !ok {
			continue
		}
		name := filepath.Base(path)
		if name == "" || name == "." || name == "/" {
			continue
		}
		if _, exists := found[name]; exists {
			continue
		}
		found[name] = start
	}
	return found
}

func procMapLine(line string) (path string, start uint64, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", 0, false
	}
	fields := strings.SplitN(line, " ", 6)
	if len(fields) < 6 {
		return "", 0, false
	}
	path = strings.TrimSpace(fields[5])
	path = strings.TrimSuffix(path, " (deleted)")
	if path == "" || path[0] != '/' {
		return "", 0, false
	}
	dash := strings.IndexByte(fields[0], '-')
	if dash <= 0 {
		return "", 0, false
	}
	start, err := strconv.ParseUint(fields[0][:dash], 16, 64)
	if err != nil {
		return "", 0, false
	}
	return path, start, true
}

// parseDyldImages reads the start of dyld_all_image_infos. header is the
// target's struct. read loads the image array and each path from the
// target. The first named image is the main executable.
func parseDyldImages(is64 bool, header []byte, read func(uint64, int) ([]byte, bool)) (string, map[string]uint64, bool) {
	need := 16
	stride := 24
	if !is64 {
		need = 12
		stride = 12
	}
	if len(header) < need || read == nil {
		return "", nil, false
	}
	count := binary.LittleEndian.Uint32(header[4:8])
	if count == 0 || count > 4096 {
		return "", nil, false
	}
	var array uint64
	if is64 {
		array = binary.LittleEndian.Uint64(header[8:16])
	} else {
		array = uint64(binary.LittleEndian.Uint32(header[8:12]))
	}
	if array == 0 {
		return "", nil, false
	}
	raw, ok := read(array, int(count)*stride)
	if !ok || len(raw) != int(count)*stride {
		return "", nil, false
	}

	modules := map[string]uint64{}
	main := ""
	for i := 0; i < int(count); i++ {
		record := raw[i*stride : (i+1)*stride]
		var base, pathAddr uint64
		if is64 {
			base = binary.LittleEndian.Uint64(record[0:8])
			pathAddr = binary.LittleEndian.Uint64(record[8:16])
		} else {
			base = uint64(binary.LittleEndian.Uint32(record[0:4]))
			pathAddr = uint64(binary.LittleEndian.Uint32(record[4:8]))
		}
		if base == 0 || pathAddr == 0 {
			continue
		}
		text, ok := read(pathAddr, 1024)
		if !ok || len(text) == 0 {
			continue
		}
		if end := bytes.IndexByte(text, 0); end >= 0 {
			text = text[:end]
		}
		name := filepath.Base(string(text))
		if name == "" || name == "." || name == "/" {
			continue
		}
		if _, exists := modules[name]; !exists {
			modules[name] = base
		}
		if main == "" {
			main = name
		}
	}
	if main == "" {
		return "", nil, false
	}
	return main, modules, true
}

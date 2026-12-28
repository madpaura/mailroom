package app

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	_ "time/tzdata" // Windows has no time zone files under the names that calendars use
)

func volume(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return strings.ToUpper(filepath.VolumeName(p))
}

func sameDisk(x, y string) bool {
	for _, p := range []string{x, y} {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return volume(x) == volume(y)
}

func freeSpace(dir string) int64 {
	var free uint64
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil || windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
		return 1 << 62
	}
	return int64(min(free, 1<<62))
}

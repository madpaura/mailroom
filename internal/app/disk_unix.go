//go:build !windows

package app

import "syscall"

func sameDisk(x, y string) bool {
	var p, q syscall.Stat_t
	return syscall.Stat(x, &p) == nil && syscall.Stat(y, &q) == nil && p.Dev == q.Dev
}

func freeSpace(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 1 << 62
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

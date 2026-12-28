package app

import (
	"os"

	"golang.org/x/sys/unix"
)

// syncDisk waits until everything written to the disk that holds dir is on it for real, not only in memory.
func syncDisk(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	return unix.Syncfs(int(d.Fd()))
}

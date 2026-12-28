//go:build !linux

package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// syncDisk writes out the files of the last day under dir. Unlike Linux, other
// systems have no call for a whole disk that works without administrator rights.
func syncDisk(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if st, err := d.Info(); err != nil || time.Since(st.ModTime()) > 24*time.Hour {
			return nil
		}
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		return f.Sync()
	})
}

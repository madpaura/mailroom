package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOddFolderNames(t *testing.T) {
	for _, n := range []string{"José Müller", "50% off #1", "a+b & c"} {
		dir := filepath.Join(t.TempDir(), n)
		s, err := Open(dir)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if err := s.SetSetting("x", "y"); err != nil {
			t.Errorf("%s: %v", n, err)
		}
		if err := s.CopyTo(t.Context(), filepath.Join(dir, "copy.db")); err != nil {
			t.Errorf("%s: %v", n, err)
		}
		s.Close()
		if _, err := os.Stat(filepath.Join(dir, "mail.db")); err != nil {
			t.Errorf("%s: the database is not where it belongs: %v", n, err)
		}
	}
}

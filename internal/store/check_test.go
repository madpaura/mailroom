package store

import "testing"

func TestCheckQuery(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, q := range []string{"hello", "from:ann@x.test subject:\"two words\"", "is:unread newer_than:7d", "in:inbox -is:starred", "after:2026-01-31 larger:5M", "from:ann; bob in:anywhere", "has:attachment"} {
		if err := s.Check(q); err != nil {
			t.Errorf("%q: %v", q, err)
		}
	}
	for _, q := range []string{"", "  ", "-", "after:yesterday", "is:old", "in:Nowhere", "label:None", "newer_than:week", "from:", "in:inbox label:none"} {
		if s.Check(q) == nil {
			t.Errorf("%q was accepted", q)
		}
	}
}

package pst

import (
	"encoding/hex"
	"testing"
	"time"
)

// Written by Outlook: Tuesdays 8:00, one removed, two moved.
const weekly = "043004300b2001000000c0210000010000000000000004000000232000000a0000000000000003000000805c070d40ab070da0d2070d0200000040ab070da0d2070d2035070ddf80e95a0630000009300000e0010000fe01000002005cad070d7aad070d20ad070d0002f8d4070d16d5070d80d4070d00020000000004000000000000000000000004000000000000000000000000000000"

func TestRecurrence(t *testing.T) {
	b, err := hex.DecodeString(weekly)
	if err != nil {
		t.Fatal(err)
	}
	r := recurrence(b, 1252, true)
	if r == nil || r.Rule != "FREQ=WEEKLY;BYDAY=TU;WKST=SU" || r.First.Format("2006-01-02") != "2016-08-02" || r.From != 8*time.Hour || r.To != 8*time.Hour+30*time.Minute {
		t.Fatalf("%+v", r)
	}
	if len(r.Skipped) != 3 || len(r.Exception) != 2 || r.Exception[1].Day.Format("01-02") != "08-30" || r.Exception[1].Start.Format("01-02 15:04") != "08-30 10:00" {
		t.Errorf("%+v", r)
	}
	for i := range b { // cut off anywhere: no crash
		recurrence(b[:i], 1252, true)
	}
}

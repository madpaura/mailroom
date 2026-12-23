package cal

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func at(l *time.Location, s string) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, l)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

func starts(e *Event, l *time.Location, from, to string) string {
	var out []string
	for _, o := range e.Between(at(l, from+" 00:00"), at(l, to+" 00:00"), 100) {
		out = append(out, time.Unix(o.Start, 0).In(l).Format("01-02 15:04"))
	}
	return strings.Join(out, ", ")
}

func TestRepeat(t *testing.T) {
	ny := Load("Eastern Standard Time")
	if ny.String() != "America/New_York" {
		t.Fatal(ny)
	}
	e := &Event{Start: at(ny, "2026-03-04 09:00"), End: at(ny, "2026-03-04 10:00"), Zone: "America/New_York", Rule: "FREQ=WEEKLY;BYDAY=WE"}
	// the clock time stays the same when daylight saving starts on 8 March
	if got := starts(e, ny, "2026-03-01", "2026-03-20"); got != "03-04 09:00, 03-11 09:00, 03-18 09:00" {
		t.Error(got)
	}
	e.Skip = []int64{at(ny, "2026-03-11 09:00")}
	e.Changes = []Change{{At: at(ny, "2026-03-18 09:00"), Start: at(ny, "2026-03-19 15:00"), End: at(ny, "2026-03-19 16:00")}}
	if got := starts(e, ny, "2026-03-01", "2026-03-20"); got != "03-04 09:00, 03-19 15:00" {
		t.Error(got)
	}
	if e.Last() < 1<<39 {
		t.Error("ends")
	}
	e.Rule += ";COUNT=3"
	if e.Last() != at(ny, "2026-03-19 16:00") {
		t.Error(time.Unix(e.Last(), 0))
	}
	last := &Event{Start: at(time.UTC, "2026-01-30 00:00"), End: at(time.UTC, "2026-01-31 00:00"), AllDay: true, Rule: "FREQ=MONTHLY;BYMONTHDAY=28,29,30;BYSETPOS=-1"}
	if got := starts(last, time.UTC, "2026-01-01", "2026-05-01"); got != "01-30 00:00, 02-28 00:00, 03-30 00:00, 04-30 00:00" {
		t.Error(got)
	}
	begin := time.Now()
	odd := &Event{Start: 0, End: 60, Rule: "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30"}
	odd.Between(at(time.UTC, "2026-01-01 00:00"), at(time.UTC, "2027-01-01 00:00"), 10)
	odd.Last()
	if time.Since(begin) > time.Second {
		t.Error("a rule that never matches took", time.Since(begin))
	}
	for _, r := range []string{"FREQ=SECONDLY", "FREQ=HOURLY", "nonsense", "FREQ=DAILY;BYSECOND=1,2,3,4,5"} {
		if CheckRule(r) == nil {
			t.Error("accepted", r)
		}
	}
}

const outlook = "BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nPRODID:Microsoft Exchange Server 2010\r\nVERSION:2.0\r\nBEGIN:VTIMEZONE\r\nTZID:India Standard Time\r\nBEGIN:STANDARD\r\nDTSTART:16010101T000000\r\nTZOFFSETFROM:+0530\r\nTZOFFSETTO:+0530\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\nORGANIZER;CN=\"Rao, Asha: HR\":mailto:asha@x.y\r\nATTENDEE;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE;CN=Me:MAILTO:me@x.y\r\nATTENDEE;ROLE=OPT-PARTICIPANT;PARTSTAT=ACCEPTED:mailto:bo@x.y\r\nDESCRIPTION;LANGUAGE=en-US:Line one\\nLine two\\, with comma and a very long text that is\r\n  folded\r\n" +
	"UID:040000008200E0\r\nSUMMARY;LANGUAGE=en-US:Review\r\nDTSTART;TZID=India Standard Time:20260107T103000\r\nDTEND;TZID=India Standard Time:20260107T113000\r\nRRULE:FREQ=WEEKLY;COUNT=5;INTERVAL=1;BYDAY=WE;WKST=SU\r\nEXDATE;TZID=India Standard Time:20260114T103000\r\nSEQUENCE:2\r\nDTSTAMP:20260101T000000Z\r\nX-MICROSOFT-CDO-BUSYSTATUS:TENTATIVE\r\nBEGIN:VALARM\r\nTRIGGER;RELATED=START:-PT15M\r\nEND:VALARM\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:040000008200E0\r\nRECURRENCE-ID;TZID=India Standard Time:20260121T103000\r\nSUMMARY:Review moved\r\nDTSTART;TZID=India Standard Time:20260122T090000\r\nDTEND;TZID=India Standard Time:20260122T100000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestOutlookInvite(t *testing.T) {
	f, err := Read([]byte(outlook), time.UTC)
	if err != nil || f.Method != "REQUEST" || len(f.Events) != 1 {
		t.Fatal(f, err)
	}
	e := f.Events[0]
	in := Load("Asia/Kolkata")
	check := func(e *Event) {
		t.Helper()
		if got := starts(e, in, "2026-01-01", "2026-03-01"); got != "01-07 10:30, 01-22 09:00, 01-28 10:30, 02-04 10:30" {
			t.Error(got)
		}
		if e.Organizer.Name != "Rao, Asha: HR" || e.Organizer.Email != "asha@x.y" || len(e.Guests) != 2 || e.Guests[1].Status != "accepted" || !e.Guests[1].Optional ||
			e.Notes != "Line one\nLine two, with comma and a very long text that is folded" || e.Seq != 2 || e.Remind != 15 || e.Changes[0].Title != "Review moved" {
			t.Errorf("%+v %+v", e, e.Organizer)
		}
	}
	check(e)
	var b bytes.Buffer
	if err := Write(&b, "REQUEST", f.Events, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(b.String(), "\r\n") {
		if len(l) > 75 {
			t.Error("long line", l)
		}
	}
	g, err := Read(b.Bytes(), time.UTC)
	if err != nil || len(g.Events) != 1 {
		t.Fatal(err, b.String())
	}
	check(g.Events[0])
}

func TestZones(t *testing.T) {
	// a zone with a name nobody knows is found by its offsets, and written ones are read back
	s := "BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:Custom 1\nBEGIN:STANDARD\nTZOFFSETTO:+0100\nEND:STANDARD\nBEGIN:DAYLIGHT\nTZOFFSETTO:+0200\nEND:DAYLIGHT\nEND:VTIMEZONE\nBEGIN:VEVENT\nUID:1\nDTSTART;TZID=Custom 1:20260701T120000\nDURATION:PT30M\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:2\nDTSTART;VALUE=DATE:20260701\nEND:VEVENT\nBEGIN:VTODO\nUID:3\nSUMMARY:Do it\nDUE:20260702\nEND:VTODO\nEND:VCALENDAR"
	f, err := Read([]byte(s), time.UTC)
	if err != nil || len(f.Events) != 2 || len(f.Todos) != 1 {
		t.Fatal(f, err)
	}
	if e := f.Events[0]; e.Start != at(time.UTC, "2026-07-01 10:00") || e.End-e.Start != 1800 {
		t.Error(time.Unix(e.Start, 0).UTC())
	}
	if e := f.Events[1]; !e.AllDay || e.End-e.Start != 86400 {
		t.Error(e)
	}
	for _, z := range []string{"America/New_York", "Europe/London", "Australia/Sydney", "Asia/Kolkata", "America/Sao_Paulo"} {
		var b bytes.Buffer
		Write(&b, "", []*Event{{UID: "a", Start: at(Load(z), "2026-06-01 09:00"), End: at(Load(z), "2026-06-01 10:00"), Zone: z, Rule: "FREQ=DAILY"}}, time.Now(), 0)
		x := strings.ReplaceAll(b.String(), z, "Unknown/Zone") // force the reader to use the offsets
		f, err := Read([]byte(x), time.UTC)
		if err != nil || len(f.Events) != 1 {
			t.Fatal(err)
		}
		if got, want := starts(f.Events[0], time.UTC, "2026-12-01", "2026-12-03"), starts(&Event{Start: at(Load(z), "2026-06-01 09:00"), End: at(Load(z), "2026-06-01 10:00"), Zone: z, Rule: "FREQ=DAILY"}, time.UTC, "2026-12-01", "2026-12-03"); got != want {
			t.Error(z, got, want)
		}
	}
	if _, err := Read([]byte("hello"), time.UTC); err == nil {
		t.Error("no error for other files")
	}
}

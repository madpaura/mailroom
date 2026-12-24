package app

import (
	"fmt"
	"testing"
)

// Approval systems write in the user's name and answer their own first message.
func TestMailFromMyselfIsAlwaysListed(t *testing.T) {
	a := setup(t)
	ac := &Account{Name: "Me", Email: "me@x.y"}
	if err := a.SaveAccount(ac); err != nil {
		t.Fatal(err)
	}
	for i, extra := range []string{"", "In-Reply-To: <1@app>\r\n", "References: <1@app>\r\n"} {
		raw := fmt.Sprintf("From: Me <Me@x.y>\r\nTo: me@x.y\r\nSubject: Approval\r\nDate: Mon, 01 Jun 2026 08:0%d:00 +0000\r\nMessage-ID: <%d@app>\r\n%s\r\nhi\r\n", i, i+1, extra)
		if _, err := a.receive(ac, fmt.Sprint(i), []byte(raw), nil, false); err != nil {
			t.Fatal(err)
		}
	}
	if l, _, err := a.S.List("1", "", 0, 50, true); err != nil || len(l) != 3 {
		t.Error(len(l), err)
	}
}

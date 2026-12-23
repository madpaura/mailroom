package mimex

import (
	"strings"
	"testing"
)

func TestCleanRemovesActiveContent(t *testing.T) {
	in := `<!doctype html><html><head><title>x</title><meta http-equiv=refresh content="0;url=http://evil"><base href="http://evil/"><style>p{color:red}</style><script>alert(1)</script></head>
<body bgcolor="#fff" onload="x()"><p class=MsoNormal style='margin:0;mso-x:y'>Hi<o:p></o:p></p><a href=" java
script:alert(1)">bad</a><a href="https://ok/">ok</a><img src="cid:pic1@x" onerror=go()><img src="https://t/p.gif"><iframe src=x>q</iframe><form action=x><input name=a></form><svg onload=1></svg></body></html>`
	out, remote := Clean(in, func(c string) string { return "/api/file/" + c })
	for _, bad := range []string{"script", "onload", "onerror", "iframe", "refresh", "<base", "<form", "evil"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q survived: %s", bad, out)
		}
	}
	for _, ok := range []string{"p{color:red}", "MsoNormal", "margin:0;mso-x:y", `bgcolor="#fff"`, "/api/file/pic1@x", "https://ok/", "<o:p>"} {
		if !strings.Contains(out, ok) {
			t.Errorf("lost %q: %s", ok, out)
		}
	}
	if remote != 1 {
		t.Errorf("remote=%d", remote)
	}
}

func TestText(t *testing.T) {
	got := Text("<style>a{}</style><p>Hello&nbsp; <b>big</b> world</p><p>Two<br>Three</p><table><tr><td>a</td><td>b</td></tr></table>")
	if got != "Hello big world\nTwo\nThree\na b" {
		t.Errorf("%q", got)
	}
}

func TestFromText(t *testing.T) {
	got := FromText("see www.x.com, <b>\r\n> quoted a@b.co\r\nend")
	for _, w := range []string{`href="http://www.x.com"`, "&lt;b&gt;", "<blockquote", `mailto:a@b.co`, "</blockquote>end"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in %s", w, got)
		}
	}
}

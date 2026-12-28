package server

import (
	"embed"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"mailroom/internal/app"
	"mailroom/internal/store"
)

func TestCleanBase(t *testing.T) {
	for in, want := range map[string]string{"": "", "/": "", "mail": "/mail", "/mail/": "/mail", "/a/b": "/a/b"} {
		if got, err := CleanBase(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"/a b", "/a//b", "/../x", `/a"b`, "https://x/mail"} {
		if _, err := CleanBase(in); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}

func TestSubPath(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(st)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	st.SetSetting("password", string(hash))
	h := (&Server{A: a, S: st, Web: embed.FS{}, Secure: true, Base: "/mail"}).Handler()
	do := func(method, path, body string, hd ...string) *http.Response {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		for i := 0; i < len(hd); i += 2 {
			r.Header.Set(hd[i], hd[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result()
	}
	for path, to := range map[string]string{"/mail": "/mail/", "/mail/": "/mail/login.html", "/": "/mail/login.html"} {
		if r := do("GET", path, ""); r.Header.Get("Location") != to {
			t.Errorf("%s goes to %q, want %q", path, r.Header.Get("Location"), to)
		}
	}
	for _, path := range []string{"/mail/api/boot", "/api/boot"} {
		if r := do("GET", path, ""); r.StatusCode != 401 {
			t.Errorf("%s without signing in: %d", path, r.StatusCode)
		}
	}
	if r := do("GET", "/mail/api/boot", "", "Sec-Fetch-Site", "cross-site"); r.StatusCode != 403 {
		t.Errorf("cross-site request: %d", r.StatusCode)
	}
	for proto, secure := range map[string]bool{"": true, "https": true, "http": false} {
		r := do("POST", "/mail/api/login", `{"password":"correct horse"}`, "X-Mailroom", "1", "X-Forwarded-Proto", proto)
		if r.StatusCode != 200 || len(r.Cookies()) != 1 {
			t.Fatal("sign-in failed", r.StatusCode)
		}
		c := r.Cookies()[0]
		if c.Path != "/mail/" || c.Secure != secure || !c.HttpOnly {
			t.Errorf("proto %q: cookie %+v", proto, c)
		}
		if r := do("GET", "/mail/api/boot", "", "Cookie", c.Name+"="+c.Value); r.StatusCode != 200 {
			t.Errorf("signed in, but boot gives %d", r.StatusCode)
		}
	}
}

func TestDesktopToken(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(st)
	if err != nil {
		t.Fatal(err)
	}
	st.SetSetting("password", "x") // left over from a server; the desktop app must not ask for it
	h := (&Server{A: a, S: st, Web: embed.FS{}, Token: "secret"}).Handler()
	for _, c := range []struct {
		host, token string
		want        int
	}{{"127.0.0.1:1", "secret", 200}, {"127.0.0.1:1", "", 403}, {"127.0.0.1:1", "wrong", 403}, {"evil.example", "secret", 403}} {
		r := httptest.NewRequest("GET", "/api/boot", nil)
		r.Host = c.host
		r.Header.Set("X-Mailroom-Desktop", c.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s with %q: %d, want %d", c.host, c.token, w.Code, c.want)
		}
		if c.want == 200 && !strings.Contains(w.Body.String(), `"password":false`) {
			t.Error("the desktop app must not show password settings")
		}
	}
}

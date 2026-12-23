package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mailroom/internal/store"
)

// open undoes the encryption the way a browser does (RFC 8291).
func open(t *testing.T, priv *ecdh.PrivateKey, auth, b []byte) string {
	t.Helper()
	salt, n := b[:16], int(b[20])
	pub, box := b[21:21+n], b[21+n:]
	peer, err := ecdh.P256().NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := priv.ECDH(peer)
	ikm, _ := hkdf.Key(sha256.New, secret, auth, "WebPush: info\x00"+string(priv.PublicKey().Bytes())+string(pub), 32)
	key, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	c, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(c)
	out, err := g.Open(nil, nonce, box, nil)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimRight(string(out), "\x00\x02")
}

func TestAlerts(t *testing.T) {
	a := setup(t)
	priv, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	got := make(chan Note, 10)
	status := 201
	sv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
			t.Error("not signed")
		}
		w.WriteHeader(status)
		var n Note
		json.Unmarshal([]byte(open(t, priv, auth, b)), &n)
		got <- n
	}))
	defer sv.Close()
	old := pushClient
	pushClient = sv.Client()
	defer func() { pushClient = old }()
	e := base64.RawURLEncoding.EncodeToString
	sub, _ := json.Marshal(map[string]any{"endpoint": sv.URL + "/x", "keys": map[string]string{"auth": e(auth), "p256dh": e(priv.PublicKey().Bytes())}})
	if _, err := a.AddDevice("bad", []byte(`{"endpoint":"http://x","keys":{"auth":"a","p256dh":"b"}}`)); err == nil {
		t.Error("accepted an address without https")
	}
	id, err := a.AddDevice("Phone", sub)
	if err != nil || a.DeviceOf(sv.URL+"/x") != id {
		t.Fatal(id, err)
	}
	mail := func(folder int64, from string) *store.Incoming {
		return &store.Incoming{ID: 77, Folder: folder, Unread: true, Subject: "Hi", Plain: "text here", From: store.Person{Name: from, Email: from + "@x.y"}}
	}
	want := func(title, body string) {
		t.Helper()
		select {
		case n := <-got:
			if n.Title != title || n.Body != body {
				t.Errorf("%+v", n)
			}
		case <-time.After(3 * time.Second):
			t.Error("nothing sent for", title)
		}
	}
	none := func(what string) {
		t.Helper()
		select {
		case n := <-got:
			t.Errorf("%s: %+v", what, n)
		case <-time.After(100 * time.Millisecond):
		}
	}
	a.tellNew([]*store.Incoming{mail(store.Inbox, "Ann"), mail(store.Spam, "Eve")})
	want("Ann", "Hi\ntext here")
	none("spam")
	var many []*store.Incoming
	for range 5 {
		many = append(many, mail(store.Inbox, "Ann"))
	}
	a.tellNew(many)
	want("5 new messages", "From Ann")
	a.SetAlerts(Alerts{Mail: "known"})
	a.tellNew(many)
	none("stranger")
	a.S.Exec(`INSERT INTO contacts VALUES('ann@x.y','Ann',1,1)`)
	a.tellNew(many[:1])
	want("New message", "")
	status = 410
	if err := a.TestDevice(id); err == nil || len(a.Devices()) != 0 {
		t.Error("a device that is gone stayed on the list", err)
	}
}

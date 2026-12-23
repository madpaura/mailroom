package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"mailroom/internal/store"
)

// Note is something the user should hear about. It is shown in open windows
// and sent to every device that asked for alerts, also when no window is open.
type Note struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`            // where a click leads, such as #/f/1
	Tag   string `json:"tag"`            // a later note with the same tag replaces an earlier one
	Mail  int64  `json:"mail,omitempty"` // the message it is about, for the buttons on the note
	Count int    `json:"badge"`          // unread in the inbox, for the app icon
	Quiet bool   `json:"quiet"`          // windows already show this themselves
	At    int64  `json:"at,omitempty"`   // seconds
}

// Alerts says which new mail is worth a note.
type Alerts struct {
	Mail    string `json:"mail"`    // all, known (people written to before), off
	Preview bool   `json:"preview"` // show sender and subject
}

func (a *App) Alerts() Alerts {
	v := Alerts{Mail: "all", Preview: true}
	json.Unmarshal([]byte(a.S.Setting("alerts")), &v)
	return v
}

func (a *App) SetAlerts(v Alerts) error {
	if v.Mail != "known" && v.Mail != "off" {
		v.Mail = "all"
	}
	b, _ := json.Marshal(v)
	return a.S.SetSetting("alerts", string(b))
}

// Device is a browser that receives alerts.
type Device struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Added int64  `json:"added"`
	Error string `json:"error,omitempty"`
	sub   webpush.Subscription
}

func (a *App) Devices() []Device {
	out := []Device{}
	rs, err := a.S.Query(`SELECT id,name,added,error,config FROM devices ORDER BY id`)
	if err != nil {
		return out
	}
	defer rs.Close()
	for rs.Next() {
		var d Device
		var c string
		rs.Scan(&d.ID, &d.Name, &d.Added, &d.Error, &c)
		json.Unmarshal([]byte(c), &d.sub)
		out = append(out, d)
	}
	return out
}

// AddDevice remembers a browser's push address and returns its id.
func (a *App) AddDevice(name string, config json.RawMessage) (id int64, err error) {
	var s webpush.Subscription
	if json.Unmarshal(config, &s) != nil || s.Keys.Auth == "" || s.Keys.P256dh == "" {
		return 0, errors.New("the browser gave an incomplete address for alerts")
	}
	if u, err := url.Parse(s.Endpoint); err != nil || u.Scheme != "https" {
		return 0, errors.New("the browser gave an unusable address for alerts")
	}
	c, _ := json.Marshal(s)
	err = a.S.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO devices(endpoint,name,config,added) VALUES(?,?,?,?) ON CONFLICT(endpoint) DO UPDATE SET name=excluded.name, config=excluded.config, error=''`,
			s.Endpoint, name, string(c), a.Now().Unix()); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT id FROM devices WHERE endpoint=?`, s.Endpoint).Scan(&id)
	})
	return id, err
}

// DeviceOf finds a browser by its push address; 0 when it is not known.
func (a *App) DeviceOf(endpoint string) (id int64) {
	a.S.QueryRow(`SELECT id FROM devices WHERE endpoint=?`, endpoint).Scan(&id)
	return
}

func (a *App) RemoveDevice(id int64) error { return a.S.Exec(`DELETE FROM devices WHERE id=?`, id) }

// pushKeys identify this Mailroom to the push services of the browsers.
func (a *App) pushKeys() (private, public string, err error) {
	a.pushMu.Lock()
	defer a.pushMu.Unlock()
	var k struct{ Private, Public string }
	json.Unmarshal([]byte(a.S.Setting("push")), &k)
	if p := a.unseal(k.Private); p != "" {
		return p, k.Public, nil
	}
	if private, public, err = webpush.GenerateVAPIDKeys(); err != nil {
		return "", "", err
	}
	k.Private, k.Public = a.seal(private), public
	b, _ := json.Marshal(k)
	return private, public, a.S.SetSetting("push", string(b))
}

func (a *App) PushKey() (string, error) {
	_, k, err := a.pushKeys()
	return k, err
}

// Notify tells every open window and every device.
func (a *App) Notify(n Note) {
	n.At = a.Now().Unix()
	a.S.QueryRow(`SELECT unread FROM folders WHERE id=?`, store.Inbox).Scan(&n.Count)
	a.Event("note", n)
	for _, d := range a.Devices() {
		go a.push(d, n)
	}
}

var pushClient webpush.HTTPClient = &http.Client{Timeout: 20 * time.Second}

// push sends a note to one device. The push service only sees encrypted text.
func (a *App) push(d Device, n Note) (err error) {
	private, public, err := a.pushKeys()
	if err != nil {
		return err
	}
	b, _ := json.Marshal(n)
	for try := range 3 {
		if try > 0 {
			time.Sleep(time.Duration(try) * 20 * time.Second)
		}
		var res *http.Response
		res, err = webpush.SendNotificationWithContext(context.Background(), b, &d.sub, &webpush.Options{HTTPClient: pushClient,
			Subscriber: "https://example.com/mailroom", VAPIDPublicKey: public, VAPIDPrivateKey: private, TTL: 86400, Urgency: webpush.UrgencyHigh})
		if err != nil {
			continue
		}
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		res.Body.Close()
		switch {
		case res.StatusCode < 300:
			if d.Error != "" {
				a.S.Exec(`UPDATE devices SET error='' WHERE id=?`, d.ID)
			}
			return nil
		case res.StatusCode == 404 || res.StatusCode == 410: // turned off on the device
			a.RemoveDevice(d.ID)
			return errors.New("this device no longer accepts alerts")
		}
		err = fmt.Errorf("the push service said %s %s", res.Status, strings.TrimSpace(string(msg)))
		if res.StatusCode < 500 && res.StatusCode != 429 {
			break
		}
	}
	log.Printf("alert to %s: %v", d.Name, err)
	a.S.Exec(`UPDATE devices SET error=? WHERE id=?`, err.Error(), d.ID)
	return err
}

// TestDevice sends a sample and reports what went wrong, if anything.
func (a *App) TestDevice(id int64) error {
	for _, d := range a.Devices() {
		if d.ID == id {
			return a.push(d, Note{Title: "Alerts work", Body: "This is what Mailroom looks like when it calls.", URL: "#/f/1", Tag: "test"})
		}
	}
	return errors.New("this device is not signed up for alerts")
}

// tellNew sends notes about mail that has just come in: one for each, or a
// single one when there are many.
func (a *App) tellNew(in []*store.Incoming) {
	v := a.Alerts()
	if v.Mail == "off" {
		return
	}
	var ms []*store.Incoming
	for _, m := range in {
		if m.Folder != store.Inbox || !m.Unread {
			continue
		}
		if v.Mail == "known" {
			var n int
			a.S.QueryRow(`SELECT sent FROM contacts WHERE email=?`, m.From.Email).Scan(&n)
			if n == 0 {
				continue
			}
		}
		ms = append(ms, m)
	}
	if len(ms) == 0 {
		return
	}
	if len(ms) > 3 || !v.Preview {
		n := Note{Title: "New message", URL: "#/f/1", Tag: "mail", Quiet: true}
		if len(ms) > 1 {
			n.Title = fmt.Sprintf("%d new messages", len(ms))
		}
		if v.Preview {
			var who []string
			seen := map[string]bool{}
			for _, m := range ms {
				if l := m.From.Label(); !seen[l] && len(who) < 6 {
					seen[l] = true
					who = append(who, l)
				}
			}
			n.Body = "From " + strings.Join(who, ", ")
		}
		a.Notify(n)
		return
	}
	for _, m := range ms {
		body := m.Subject
		if body == "" {
			body = "(no subject)"
		}
		if s := store.Snippet(m.Plain, 140); s != "" {
			body += "\n" + s
		}
		a.Notify(Note{Title: m.From.Label(), Body: body, URL: fmt.Sprintf("#/m/%d", m.ID), Tag: fmt.Sprintf("m%d", m.ID), Mail: m.ID, Quiet: true})
	}
}

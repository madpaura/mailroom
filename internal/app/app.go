// Package app is the mail logic: accounts, receiving, sending, rules, import.
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mailroom/internal/store"
)

type Server struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // tls, starttls, none
	User     string `json:"user"`
	Pass     string `json:"pass,omitempty"`   // only ever inbound from the UI
	Secret   string `json:"secret,omitempty"` // encrypted at rest, never sent to the UI
	HasPass  bool   `json:"hasPass"`
}

type Account struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Signature string `json:"signature"`
	Receive   bool   `json:"receive"`
	POP       Server `json:"pop"`
	SMTP      Server `json:"smtp"`
	KeepOnPOP bool   `json:"keep"`     // leave mail on the server
	KeepDays  int    `json:"keepDays"` // with KeepOnPOP: remove after this many days, 0 = never
	EveryMin  int    `json:"every"`
	LastSync  int64  `json:"lastSync,omitempty"`
	LastError string `json:"lastError,omitempty"`
	Syncing   bool   `json:"syncing,omitempty"`
}

type App struct {
	S   *store.Store
	key []byte

	mu       sync.Mutex
	subs     map[chan []byte]bool
	status   map[int64]*Account // LastSync, LastError, Syncing only
	jobs     []*Job
	export   *Export
	bak      backupRun
	pushMu   sync.Mutex
	tmpl     sync.Mutex // guards the lists of templates and AI models
	agenda   []alarm    // reminders until agendaTo; nil when it has to be worked out
	agendaTo int64
	unread   int // messages whose attachments still have to be read
	kickOut  chan struct{}
	kickImp  chan struct{}
	Now      func() time.Time

	BackupDir string // offered as the backup folder until the user picks one
}

func New(s *store.Store) (*App, error) {
	p := filepath.Join(s.Dir, "secret.key")
	key, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		key = make([]byte, 32)
		rand.Read(key)
		err = os.WriteFile(p, key, 0o600)
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("secret.key is damaged")
	}
	a := &App{S: s, key: key, subs: map[chan []byte]bool{}, status: map[int64]*Account{},
		kickOut: make(chan struct{}, 1), kickImp: make(chan struct{}, 1), Now: time.Now}
	a.loadJobs()
	return a, nil
}

// Start launches the background workers.
func (a *App) Start() {
	a.dropPartial()
	go a.syncLoop()
	go a.sendLoop()
	go a.importLoop()
	go func() {
		t := time.Now()
		changed, err := a.S.SplitThreads()
		if err != nil {
			log.Print("conversations could not be sorted out: ", err)
		} else if changed {
			log.Printf("sorted out old conversations in %v", time.Since(t).Round(time.Millisecond))
		}
		if changed {
			a.Event("mail", nil)
		}
		a.S.Warm()
	}()
	go a.backupLoop()
	go a.laterLoop()
	go a.alarmLoop()
	go a.fileTextLoop()
	go func() {
		for {
			time.Sleep(6 * time.Hour)
			if !a.importing() {
				a.S.SweepFiles()
			}
		}
	}()
}

func (a *App) gcm() cipher.AEAD {
	b, _ := aes.NewCipher(a.key)
	g, _ := cipher.NewGCM(b)
	return g
}

func (a *App) seal(v string) string {
	g := a.gcm()
	n := make([]byte, g.NonceSize())
	rand.Read(n)
	return base64.StdEncoding.EncodeToString(g.Seal(n, n, []byte(v), nil))
}

func (a *App) unseal(v string) string {
	b, err := base64.StdEncoding.DecodeString(v)
	g := a.gcm()
	if err != nil || len(b) < g.NonceSize() {
		return ""
	}
	out, _ := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], nil)
	return string(out)
}

// Event tells every open window that something changed.
func (a *App) Event(kind string, data any) {
	b, _ := json.Marshal(map[string]any{"kind": kind, "data": data})
	a.mu.Lock()
	defer a.mu.Unlock()
	for c := range a.subs {
		select {
		case c <- b:
		default:
		}
	}
}

func (a *App) Subscribe() (chan []byte, func()) {
	c := make(chan []byte, 64)
	a.mu.Lock()
	a.subs[c] = true
	a.mu.Unlock()
	return c, func() { a.mu.Lock(); delete(a.subs, c); a.mu.Unlock() }
}

func (a *App) Accounts() []*Account { return a.accounts(a.S) }

func (a *App) accounts(db interface {
	Query(string, ...any) (*sql.Rows, error)
}) []*Account {
	rs, err := db.Query(`SELECT id,config FROM accounts ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rs.Close()
	out := []*Account{}
	for rs.Next() {
		var c string
		ac := &Account{}
		var id int64
		rs.Scan(&id, &c)
		json.Unmarshal([]byte(c), ac)
		ac.ID = id
		a.mu.Lock()
		if st := a.status[id]; st != nil {
			ac.LastSync, ac.LastError, ac.Syncing = st.LastSync, st.LastError, st.Syncing
		}
		a.mu.Unlock()
		out = append(out, ac)
	}
	return out
}

func (a *App) Account(id int64) *Account {
	for _, ac := range a.Accounts() {
		if ac.ID == id {
			return ac
		}
	}
	return nil
}

// Public strips secrets before an account goes to the browser.
func (ac *Account) Public() *Account {
	c := *ac
	for _, s := range []*Server{&c.POP, &c.SMTP} {
		s.HasPass, s.Secret, s.Pass = s.Secret != "", "", ""
	}
	return &c
}

// resolve fills passwords the UI left blank from the stored account.
func (a *App) resolve(ac *Account) {
	old := &Account{}
	if ac.ID != 0 {
		if o := a.Account(ac.ID); o != nil {
			old = o
		}
	}
	for _, p := range [][2]*Server{{&ac.POP, &old.POP}, {&ac.SMTP, &old.SMTP}} {
		n, o := p[0], p[1]
		n.Secret = ""
		if n.Pass != "" {
			n.Secret = a.seal(n.Pass)
		} else if n.Host == o.Host || o.Host == "" { // never hand a saved password to a different server
			n.Secret = o.Secret
		}
		n.Pass, n.HasPass = "", false
	}
	ac.LastSync, ac.LastError, ac.Syncing = 0, "", false
}

func (a *App) SaveAccount(ac *Account) error {
	a.resolve(ac)
	id := ac.ID
	err := a.S.Tx(func(tx *sql.Tx) error {
		c, _ := json.Marshal(ac)
		if id == 0 {
			res, err := tx.Exec(`INSERT INTO accounts(config) VALUES(?)`, string(c))
			if err != nil {
				return err
			}
			ac.ID, _ = res.LastInsertId()
			return nil
		}
		_, err := tx.Exec(`UPDATE accounts SET config=? WHERE id=?`, string(c), id)
		return err
	})
	a.Event("accounts", nil)
	return err
}

func (a *App) DeleteAccount(id int64) error {
	defer a.Event("accounts", nil)
	return a.S.Tx(func(tx *sql.Tx) error {
		tx.Exec(`DELETE FROM pop_seen WHERE account=?`, id)
		_, err := tx.Exec(`DELETE FROM accounts WHERE id=?`, id)
		return err
	})
}

// Package server exposes the app to the browser.
package server

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"mailroom/internal/app"
	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

type Server struct {
	A       *app.App
	S       *store.Store
	Web     embed.FS
	Version string
	Secure  bool   // served over https
	Base    string // sub-path behind a reverse proxy, such as /mail; empty for none
	Token   string // set when the desktop app runs us: every request must carry it, and no password is asked

	mu       sync.Mutex
	failures int
	until    time.Time
	upMu     sync.Mutex
	aiMu     sync.Mutex
	chats    map[string]*aiChat
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string  { return e.msg }
func bad(f string, a ...any) error { return httpError{400, fmt.Sprintf(f, a...)} }

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

const appCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	h := func(p string, f handler) {
		m.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			v, err := f(w, r)
			if err != nil {
				code := 500
				var he httpError
				if errors.As(err, &he) {
					code = he.code
				} else if errors.Is(err, sql.ErrNoRows) || os.IsNotExist(err) {
					code = 404
					err = errors.New("not found")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			if v != nil {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				json.NewEncoder(w).Encode(v)
			}
		})
	}
	h("GET /api/boot", s.boot)
	h("GET /api/list", s.list)
	h("GET /api/search", s.search)
	h("GET /api/conv/{id}", s.conv)
	h("GET /api/msg/{id}", s.msg)
	h("GET /api/msg/{id}/html", s.msgHTML)
	h("GET /api/msg/{id}/source", s.source)
	h("GET /api/file/{id}", s.file)
	h("GET /api/file/{id}/eml", s.eml)
	h("GET /api/blob/{sha}", s.blob)
	h("GET /api/editor", s.editor)
	h("POST /api/files", s.attach)
	h("POST /api/act", s.act)
	h("POST /api/undo", s.undo)
	h("POST /api/folder", s.folder)
	h("POST /api/label", s.label)
	h("POST /api/account", s.account)
	h("POST /api/rule", s.rule)
	h("GET /api/rule/from", s.ruleFrom)
	h("GET /api/background", s.background)
	h("POST /api/background", s.setBackground)
	h("GET /api/compose", s.compose)
	h("POST /api/draft", s.draft)
	h("POST /api/send", s.send)
	h("POST /api/unsend", s.unsend)
	h("POST /api/retry", s.retry)
	h("GET /api/contacts", s.contacts)
	h("POST /api/setting", s.setting)
	h("GET /api/browse", s.browse)
	h("POST /api/import", s.importPST)
	h("POST /api/duplicates", s.duplicates)
	h("POST /api/export", s.export)
	h("GET /api/export/file", s.exported)
	h("POST /api/backup", s.backup)
	h("GET /api/row/{id}", s.row)
	h("GET /api/calendar", s.calendar)
	h("GET /api/calendar.ics", s.exportCalendar)
	h("POST /api/calendar/import", s.importCalendar)
	h("GET /api/event/{id}", s.event)
	h("POST /api/event", s.saveEvent)
	h("POST /api/invite", s.answer)
	h("GET /api/tasks", s.tasks)
	h("POST /api/task", s.saveTask)
	h("GET /api/away", s.away)
	h("POST /api/away", s.setAway)
	h("POST /api/template", s.template)
	h("GET /api/alerts", s.alerts)
	h("POST /api/alerts", s.setAlerts)
	h("GET /api/upload", s.uploadState)
	h("PUT /api/upload", s.upload)
	h("POST /api/ai/model", s.aiModel)
	h("GET /api/ai/chat", s.aiShow)
	h("POST /api/ai/chat", s.aiSay)
	h("POST /api/ai/answer", s.aiAnswer)
	h("POST /api/ai/undo", s.aiUndo)
	h("POST /api/ai/write", s.aiWrite)
	h("POST /api/logout", s.logout)
	m.HandleFunc("GET /api/events", s.events)
	sub, _ := fs.Sub(s.Web, "web")
	files := http.FileServerFS(sub)
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && path.Ext(r.URL.Path) == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", `"`+s.Version+`"`)
		w.Header().Set("Cache-Control", "no-cache")
		if isFont(r.URL.Path) || strings.HasPrefix(r.URL.Path, "/bg/") || strings.HasPrefix(r.URL.Path, "/themes/") {
			w.Header().Set("Cache-Control", "private, max-age=604800")
		}
		if r.URL.Path == "/app.webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		files.ServeHTTP(w, r)
	})
	return s.underBase(s.guard(m))
}

// CleanBase checks a sub-path from the settings and returns it as /a/b, or empty for none.
func CleanBase(v string) (string, error) {
	v = strings.Trim(v, "/")
	if v == "" {
		return "", nil
	}
	for _, p := range strings.Split(v, "/") {
		if !basePart.MatchString(p) || p == "." || p == ".." {
			return "", fmt.Errorf("%q is not a usable sub-path; use letters, digits, - and _, for example /mail", v)
		}
	}
	return "/" + v, nil
}

var basePart = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// underBase removes the sub-path from requests. Requests without it are served
// too, because some proxies are set up to remove it before passing them on.
func (s *Server) underBase(next http.Handler) http.Handler {
	if s.Base == "" {
		return next
	}
	strip := http.StripPrefix(s.Base, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == s.Base:
			http.Redirect(w, r, s.Base+"/", http.StatusMovedPermanently)
		case strings.HasPrefix(r.URL.Path, s.Base+"/"):
			strip.ServeHTTP(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// overHTTPS tells whether the browser's side of the connection is encrypted.
// A proxy in front says so itself; claiming otherwise only affects one's own cookie.
func (s *Server) overHTTPS(r *http.Request) bool {
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		return strings.EqualFold(p, "https")
	}
	return s.Secure
}

func loopbackHost(h string) bool {
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	h = strings.Trim(h, "[]")
	ip := net.ParseIP(h)
	return strings.EqualFold(h, "localhost") || (ip != nil && ip.IsLoopback())
}

// guard is the security gate in front of everything.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Content-Security-Policy", appCSP)
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" && strings.HasPrefix(r.URL.Path, "/api/") {
			http.Error(w, "cross-site request refused", 403)
			return
		}
		// A custom header cannot be sent by another site without our consent.
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Mailroom") == "" {
			http.Error(w, "missing header", 403)
			return
		}
		if s.Token != "" {
			// Other programs and users on this computer can reach the port too.
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Mailroom-Desktop")), []byte(s.Token)) != 1 || !loopbackHost(r.Host) {
				http.Error(w, "Open Mailroom from its own window.", 403)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		hash := s.S.Setting("password")
		if hash == "" {
			// No password is only acceptable for this computer itself. Checking
			// Host as well stops a web page from reaching us through DNS tricks.
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			if !loopbackHost(r.Host) || !loopbackHost(ip) {
				http.Error(w, "Set a password first: run `mailroom passwd` on the computer running Mailroom.", 403)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/api/login" {
			s.login(w, r, hash)
			return
		}
		if s.signedIn(r) {
			next.ServeHTTP(w, r)
			return
		}
		switch p := r.URL.Path; {
		case p == "/" || p == "/index.html":
			http.Redirect(w, r, s.Base+"/login.html", http.StatusSeeOther)
		case p == "/login.html" || p == "/login.js" || p == "/app.css" || p == "/fonts.css" || p == "/icon.svg" || p == "/sw.js" || p == "/app.webmanifest" || strings.HasPrefix(p, "/icons/") || isFont(p):
			next.ServeHTTP(w, r)
		default:
			http.Error(w, `{"error":"signed out"}`, 401)
		}
	})
}

func isFont(p string) bool { return strings.HasPrefix(p, "/fonts/") && strings.HasSuffix(p, ".woff2") }

func (s *Server) signedIn(r *http.Request) bool {
	c, err := r.Cookie("mailroom")
	if err != nil {
		return false
	}
	var exp int64
	return s.S.QueryRow(`SELECT expires FROM sessions WHERE token=?`, fmt.Sprint(store.Hash(c.Value), c.Value[:min(8, len(c.Value))])).Scan(&exp) == nil && exp > time.Now().Unix()
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, hash string) {
	s.mu.Lock()
	defer s.mu.Unlock() // one guess at a time
	if wait := time.Until(s.until); wait > 0 {
		http.Error(w, fmt.Sprintf(`{"error":"Too many attempts. Try again in %d seconds."}`, int(wait.Seconds())+1), 429)
		return
	}
	var in struct{ Password string }
	json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		if s.failures++; s.failures >= 5 {
			s.until = time.Now().Add(time.Duration(min(s.failures, 60)) * 5 * time.Second)
		}
		http.Error(w, `{"error":"That password is not right."}`, 403)
		return
	}
	s.failures = 0
	b := make([]byte, 32)
	rand.Read(b)
	t := hex.EncodeToString(b)
	exp := time.Now().Add(90 * 24 * time.Hour)
	s.S.Tx(func(tx *sql.Tx) error {
		tx.Exec(`DELETE FROM sessions WHERE expires<?`, time.Now().Unix())
		_, err := tx.Exec(`INSERT INTO sessions VALUES(?,?)`, fmt.Sprint(store.Hash(t), t[:8]), exp.Unix())
		return err
	})
	http.SetCookie(w, &http.Cookie{Name: "mailroom", Value: t, Path: s.Base + "/", Expires: exp, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.overHTTPS(r)})
	json.NewEncoder(w).Encode(map[string]string{"base": s.Base})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := s.S.Exec(`DELETE FROM devices`); err != nil { // a lost phone must not keep getting mail
		return nil, err
	}
	return map[string]any{}, s.S.Exec(`DELETE FROM sessions`)
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<20)).Decode(v); err != nil {
		return bad("bad request: %v", err)
	}
	return nil
}

func pathID(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return n
}

type folder struct {
	ID     int64  `json:"id"`
	Parent int64  `json:"parent"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Total  int64  `json:"total"`
	Unread int64  `json:"unread"`
}

func (s *Server) folders() ([]folder, error) {
	rs, err := s.S.Query(`SELECT id,parent,name,kind,total,unread FROM folders WHERE kind<>'reserved' ORDER BY id>100, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []folder{}
	for rs.Next() {
		var f folder
		rs.Scan(&f.ID, &f.Parent, &f.Name, &f.Kind, &f.Total, &f.Unread)
		out = append(out, f)
	}
	return out, rs.Err()
}

func (s *Server) boot(w http.ResponseWriter, r *http.Request) (any, error) {
	fs, err := s.folders()
	if err != nil {
		return nil, err
	}
	labels := []map[string]any{}
	rs, err := s.S.Query(`SELECT id,name,color FROM labels ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	for rs.Next() {
		var id int64
		var n, c string
		rs.Scan(&id, &n, &c)
		labels = append(labels, map[string]any{"id": id, "name": n, "color": c})
	}
	rs.Close()
	var acc []*app.Account
	for _, a := range s.A.Accounts() {
		acc = append(acc, a.Public())
	}
	if acc == nil {
		acc = []*app.Account{}
	}
	set := s.S.Setting("ui")
	if set == "" {
		set = "{}"
	}
	return map[string]any{"folders": fs, "labels": labels, "accounts": acc, "rules": s.A.Rules(), "jobs": s.A.Jobs(), "exports": s.A.Exports(), "backup": s.A.Backup(), "filesLeft": s.A.FilesLeft(), "tasksDue": s.A.TasksDue(), "away": s.A.AwayNow(), "templates": s.A.Templates(), "ai": s.A.AISettings(),
		"settings": json.RawMessage(set), "version": s.Version, "password": s.Token == "" && s.S.Setting("password") != ""}, nil
}

func (s *Server) grouped() bool {
	return !strings.Contains(s.S.Setting("ui"), `"group":false`)
}

// The first page is small so it shows at once; the ones after it are loaded ahead of scrolling.
func pageSize(cursor int64) int {
	if cursor > 0 {
		return 200
	}
	return 60
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	cur, _ := strconv.ParseInt(q.Get("cursor"), 10, 64)
	rows, next, err := s.S.List(q.Get("view"), q.Get("filter"), cur, pageSize(cur), s.grouped())
	if err != nil {
		return nil, err
	}
	return map[string]any{"rows": rows, "next": next}, nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) (any, error) {
	t := time.Now()
	v := r.URL.Query()
	cur, _ := strconv.ParseInt(v.Get("cursor"), 10, 64)
	limit := pageSize(cur)
	if v.Get("quick") != "" {
		limit = 8
	}
	q := s.S.Parse(v.Get("q"))
	rows, next, err := s.S.Search(q, cur, limit, s.grouped())
	if err != nil {
		return nil, err
	}
	// Each may have to fetch a message body from disk, so do several at a time.
	var wg sync.WaitGroup
	for k := range 6 {
		wg.Go(func() {
			for i := k; i < len(rows); i += 6 {
				s.S.MatchSnippet(&rows[i], q.Terms)
			}
		})
	}
	wg.Wait()
	return map[string]any{"rows": rows, "next": next, "terms": q.Terms, "ms": float64(time.Since(t).Microseconds()) / 1000}, nil
}

func (s *Server) conv(w http.ResponseWriter, r *http.Request) (any, error) {
	f, _ := strconv.ParseInt(r.URL.Query().Get("folder"), 10, 64)
	if v := r.URL.Query().Get("only"); v != "" { // conversations switched off
		var c int64
		id, _ := strconv.ParseInt(v, 10, 64)
		if err := s.S.QueryRow(`SELECT conv,folder FROM messages WHERE id=?`, id).Scan(&c, &f); err != nil {
			return nil, err
		}
		rows, err := s.S.Conversation(c, f)
		for _, x := range rows {
			if x.ID == id {
				return []store.Row{x}, err
			}
		}
		return []store.Row{}, err
	}
	return s.S.Conversation(pathID(r), f)
}

func (s *Server) msg(w http.ResponseWriter, r *http.Request) (any, error) {
	m, err := s.S.Load(pathID(r))
	if err != nil {
		return nil, err
	}
	_, remote := mimex.Clean(m.HTML, nil)
	return map[string]any{"invite": s.A.InviteIn(m), "id": m.ID, "folder": m.Folder, "subject": m.Subject, "from": m.From, "to": m.To, "date": m.Date.Unix(),
		"files": m.Files, "remote": remote, "raw": m.Raw != "", "headers": m.Headers, "unsubscribe": unsubscribe(m.Headers), "messageId": m.MessageID}, nil
}

func header(raw, key string) string {
	h, err := mail.ReadMessage(strings.NewReader(strings.TrimLeft(raw, "\r\n") + "\r\n\r\n"))
	if err != nil {
		return ""
	}
	return h.Header.Get(key)
}

func unsubscribe(raw string) string {
	for _, p := range strings.Split(header(raw, "List-Unsubscribe"), ",") {
		if p = strings.Trim(strings.TrimSpace(p), "<>"); strings.HasPrefix(p, "https://") {
			return p
		}
	}
	return ""
}

const frameHead = `<style>:where(html){color-scheme:light;background:#fff}:where(body){margin:4px 2px;font-family:Calibri,Carlito,"Segoe UI",Arial,sans-serif;font-size:11pt;color:#202124;overflow-wrap:break-word}:where(img){max-width:100%}:where(pre){white-space:pre-wrap}</style>`

func frameCSP(images, sandbox bool) string {
	img := "'self' data:"
	if images {
		img += " https: http:"
	}
	c := "default-src 'none'; img-src " + img + "; style-src 'unsafe-inline'; font-src data:; form-action 'none'; base-uri 'self'; frame-ancestors 'self'"
	if sandbox {
		c += "; sandbox allow-same-origin allow-popups allow-popups-to-escape-sandbox"
	}
	return c
}

// fileURLs points embedded pictures at their files. The address holds the hash of
// the content and not a number, because a sender could guess a number and get
// one of our files embedded in the reply.
func (s *Server) fileURLs(files []store.File) func(string) string {
	return func(cid string) string {
		if u, err := url.PathUnescape(cid); err == nil {
			cid = u
		}
		for _, f := range files {
			if f.CID != "" && strings.EqualFold(f.CID, cid) {
				return s.Base + f.URL()
			}
		}
		return ""
	}
}

func writeFrame(w http.ResponseWriter, body string, images, sandbox bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", frameCSP(images, sandbox))
	w.Header().Set("Cache-Control", "private, max-age=600")
	// Keep the author's doctype first: it decides how the browser lays the mail out.
	doctype := ""
	if t := strings.TrimSpace(body); len(t) > 9 && strings.EqualFold(t[:9], "<!doctype") {
		if i := strings.IndexByte(t, '>'); i > 0 {
			doctype, body = t[:i+1], t[i+1:]
		}
	}
	io.WriteString(w, doctype+`<meta charset="utf-8"><meta name="viewport" content="width=device-width"><base target="_blank">`+frameHead+body)
}

func (s *Server) msgHTML(w http.ResponseWriter, r *http.Request) (any, error) {
	m, err := s.S.Load(pathID(r))
	if err != nil {
		return nil, err
	}
	body := m.HTML
	if strings.TrimSpace(body) == "" {
		body = mimex.FromText(m.Text)
	} else {
		body, _ = mimex.Clean(body, s.fileURLs(m.Files))
	}
	q := r.URL.Query()
	if q.Get("print") != "" {
		body = printHead(m) + body
	}
	writeFrame(w, body, q.Get("images") == "1", q.Get("print") == "")
	return nil, nil
}

func printHead(m *store.Incoming) string {
	var to []string
	for _, p := range m.To {
		to = append(to, p.Label())
	}
	e := htmlEscape
	return `<div style="font-family:Arial,sans-serif;border-bottom:1px solid #999;margin-bottom:14px;padding-bottom:8px"><h2 style="margin:0 0 6px;font-size:16pt">` + e(m.Subject) + `</h2><div style="font-size:10pt"><b>` +
		e(m.From.Name) + `</b> &lt;` + e(m.From.Email) + `&gt;<br>` + e(m.Date.Format("Mon, 2 Jan 2006 15:04")) + `<br>To: ` + e(strings.Join(to, "; ")) + `</div></div>`
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;").Replace(s)
}

func (s *Server) source(w http.ResponseWriter, r *http.Request) (any, error) {
	m, err := s.S.Load(pathID(r))
	if err != nil {
		return nil, err
	}
	if m.Raw == "" {
		return nil, bad("Mail imported from Outlook has no original source.")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": safeName(m.Subject) + ".eml"}))
	w.Header().Set("Content-Type", "message/rfc822")
	http.ServeFile(w, r, s.S.FilePath(m.Raw))
	return nil, nil
}

func safeName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(n))
	if n == "" {
		return "message"
	}
	return n
}

// Only types that cannot run script are ever shown in the browser.
var inlineOK = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true, "image/avif": true,
	"application/pdf": true, "text/plain": true, "audio/mpeg": true, "audio/wav": true, "audio/ogg": true, "video/mp4": true, "video/webm": true}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, name, typ, sha string) (any, error) {
	f, err := os.Open(s.S.FilePath(sha))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	typ = strings.ToLower(strings.TrimSpace(strings.SplitN(typ, ";", 2)[0]))
	switch typ {
	case "image/jpg", "image/pjpeg":
		typ = "image/jpeg"
	case "image/x-png":
		typ = "image/png"
	case "", "application/octet-stream":
		if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
			typ = strings.SplitN(t, ";", 2)[0]
		} else {
			typ = "application/octet-stream"
		}
	}
	disp := "attachment"
	if inlineOK[typ] && r.URL.Query().Get("dl") == "" {
		disp = "inline"
	}
	if typ == "text/plain" {
		typ = "text/plain; charset=utf-8"
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": safeName(name)}))
	if typ != "application/pdf" { // browsers' PDF viewers refuse to start inside a sandbox
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; media-src 'self'; img-src 'self'; sandbox; frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "script-src 'none'; frame-ancestors 'self'")
	}
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil, nil
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) (any, error) {
	f, err := s.S.File(pathID(r))
	if err != nil {
		return nil, err
	}
	return s.serve(w, r, f.Name, f.MIME, f.SHA)
}

func (s *Server) blob(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	return s.serve(w, r, q.Get("name"), q.Get("mime"), r.PathValue("sha"))
}

// eml shows a message that was attached to another message.
func (s *Server) eml(w http.ResponseWriter, r *http.Request) (any, error) {
	f, err := s.S.File(pathID(r))
	if err != nil {
		return nil, err
	}
	if f.Size > 64<<20 {
		return nil, bad("This attached message is too large to preview. Download it instead.")
	}
	raw, err := os.ReadFile(s.S.FilePath(f.SHA))
	if err != nil {
		return nil, err
	}
	m, err := mimex.Parse(raw)
	if err != nil {
		return nil, bad("This attached message could not be read.")
	}
	body := m.HTML
	if body == "" {
		body = mimex.FromText(m.Text)
	}
	body, _ = mimex.Clean(body, func(cid string) string {
		for _, p := range m.Parts {
			if strings.EqualFold(p.CID, cid) {
				return dataURI(p.MIME, p.Data)
			}
		}
		return ""
	})
	in := &store.Incoming{Subject: m.Subject, From: m.From, To: m.To, Date: m.Date}
	names := ""
	for _, p := range m.Parts {
		names += `<span style="display:inline-block;border:1px solid #ccc;border-radius:12px;padding:2px 10px;margin:4px 4px 0 0;font:9pt Arial">` + htmlEscape(p.Name) + `</span>`
	}
	writeFrame(w, printHead(in)+names+body, false, true)
	return nil, nil
}

func (s *Server) editor(w http.ResponseWriter, r *http.Request) (any, error) {
	writeFrame(w, `<style>:where(body){margin:12px 16px;min-height:120px;outline:none}:where(blockquote){margin:0 0 0 6px;padding-left:12px;border-left:2px solid #c5cad3}</style><body></body>`, false, true)
	return nil, nil
}

func (s *Server) attach(w http.ResponseWriter, r *http.Request) (any, error) {
	name := safeName(r.URL.Query().Get("name"))
	sha, n, err := s.S.SaveFile(io.LimitReader(r.Body, 200<<20))
	if err != nil {
		return nil, err
	}
	typ := strings.SplitN(mime.TypeByExtension(strings.ToLower(filepath.Ext(name))), ";", 2)[0]
	if typ == "" {
		typ = "application/octet-stream"
	}
	return store.File{Name: name, MIME: typ, Size: n, SHA: sha}, nil
}

func (s *Server) contacts(w http.ResponseWriter, r *http.Request) (any, error) {
	q := strings.NewReplacer("%", "", "_", `\_`).Replace(strings.TrimSpace(r.URL.Query().Get("q")))
	out := []store.Person{}
	if q == "" {
		return out, nil
	}
	rs, err := s.S.Query(`SELECT name,email FROM contacts WHERE email LIKE ?1||'%' ESCAPE '\' OR name LIKE ?1||'%' ESCAPE '\' OR name LIKE '% '||?1||'%' ESCAPE '\' ORDER BY sent DESC, seen DESC LIMIT 8`, q)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var p store.Person
		rs.Scan(&p.Name, &p.Email)
		out = append(out, p)
	}
	return out, nil
}

func (s *Server) setting(w http.ResponseWriter, r *http.Request) (any, error) {
	var v map[string]any
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	b, _ := json.Marshal(v)
	return map[string]any{}, s.S.SetSetting("ui", string(b))
}

// The user's own background picture is a single file next to the database.
func (s *Server) backgroundPath() string { return filepath.Join(s.S.Dir, "background") }

func (s *Server) background(w http.ResponseWriter, r *http.Request) (any, error) {
	b, err := os.ReadFile(s.backgroundPath())
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable") // the address changes with the picture
	w.Write(b)
	return nil, nil
}

func (s *Server) setBackground(w http.ResponseWriter, r *http.Request) (any, error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 20<<20))
	if err != nil {
		return nil, bad("That picture is too large.")
	}
	if t := http.DetectContentType(b); t != "image/jpeg" && t != "image/png" && t != "image/webp" {
		return nil, bad("That is not a picture Mailroom can show.")
	}
	tmp := s.backgroundPath() + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return nil, err
	}
	return map[string]any{}, os.Rename(tmp, s.backgroundPath())
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no") // nginx would hold events back
	w.Header().Set("Cache-Control", "no-store")
	c, stop := s.A.Subscribe()
	defer stop()
	io.WriteString(w, ": hi\n\n")
	fl.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			io.WriteString(w, ": ping\n\n")
		case b := <-c:
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fl.Flush()
	}
}

func (s *Server) browse(w http.ResponseWriter, r *http.Request) (any, error) {
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	dir = filepath.Clean(dir)
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, bad("Cannot open %s", dir)
	}
	type ent struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Dir  bool   `json:"dir"`
		Size int64  `json:"size"`
	}
	out := []ent{}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		x := strings.ToLower(filepath.Ext(p))
		if st.IsDir() || x == ".pst" || x == ".ost" {
			out = append(out, ent{e.Name(), p, st.IsDir(), st.Size()})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return !out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return map[string]any{"dir": dir, "parent": filepath.Dir(dir), "entries": out}, nil
}

func (s *Server) backup(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Do   string `json:"do"` // save, run, cancel
		On   bool   `json:"on"`
		Dir  string `json:"dir"`
		At   string `json:"at"`
		Keep int    `json:"keep"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	switch in.Do {
	case "run":
		if b := s.A.Backup(); b.Done == 0 { // checks and marks the folder
			if err := s.A.SetBackup(b.On, b.Dir, b.At, b.Keep); err != nil {
				return nil, bad("%v", err)
			}
		}
		go s.A.RunBackup()
	case "cancel":
		s.A.CancelBackup()
	default:
		if err := s.A.SetBackup(in.On, in.Dir, in.At, in.Keep); err != nil {
			return nil, bad("%v", err)
		}
	}
	return s.A.Backup(), nil
}

// row is the list entry of one message, for links that lead to it.
func (s *Server) row(w http.ResponseWriter, r *http.Request) (any, error) { return s.S.Row(pathID(r)) }

func (s *Server) alerts(w http.ResponseWriter, r *http.Request) (any, error) {
	k, err := s.A.PushKey()
	return map[string]any{"set": s.A.Alerts(), "devices": s.A.Devices(), "key": k, "me": s.A.DeviceOf(r.URL.Query().Get("endpoint"))}, err
}

func (s *Server) setAlerts(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		app.Alerts
		Do   string          `json:"do"`
		ID   int64           `json:"id"`
		Name string          `json:"name"`
		Sub  json.RawMessage `json:"sub"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	var err error
	switch in.Do {
	case "save":
		err = s.A.SetAlerts(in.Alerts)
	case "add":
		in.ID, err = s.A.AddDevice(clipText(in.Name, 80), in.Sub)
	case "remove":
		err = s.A.RemoveDevice(in.ID)
	case "test":
		err = s.A.TestDevice(in.ID)
	}
	if err != nil {
		return nil, bad("%v", err)
	}
	return map[string]any{"id": in.ID}, nil
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (s *Server) duplicates(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Remove bool `json:"remove"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	moved, left, err := s.A.Duplicates(in.Remove)
	return map[string]int{"moved": moved, "left": left}, err
}

func (s *Server) importPST(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Path    string `json:"path"`
		Merge   bool   `json:"merge"`
		Dedupe  bool   `json:"dedupe"`
		OnlyCal bool   `json:"onlyCal"`
		Cancel  int64  `json:"cancel"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Cancel != 0 {
		s.A.CancelJob(in.Cancel)
		return map[string]any{}, nil
	}
	if err := s.A.Import(filepath.Clean(in.Path), in.Merge, in.Dedupe, false, in.OnlyCal); err != nil {
		return nil, bad("%v", err)
	}
	return map[string]any{}, nil
}

func (s *Server) uploadPath(r *http.Request) (string, error) {
	n := safeName(r.URL.Query().Get("name"))
	if x := strings.ToLower(filepath.Ext(n)); x != ".pst" && x != ".ost" {
		return "", bad("Only .pst and .ost files can be uploaded.")
	}
	dir := filepath.Join(s.S.Dir, "uploads")
	return filepath.Join(dir, n), os.MkdirAll(dir, 0o700)
}

// uploadState says how much of a file has arrived, so an interrupted upload resumes.
func (s *Server) uploadState(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.uploadPath(r)
	if err != nil {
		return nil, err
	}
	size := r.URL.Query().Get("size")
	st, err := os.Stat(p + "." + safeName(size) + ".part")
	if err != nil {
		return map[string]int64{"have": 0}, nil
	}
	return map[string]int64{"have": st.Size()}, nil
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) (any, error) {
	s.upMu.Lock()
	defer s.upMu.Unlock()
	p, err := s.uploadPath(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	off, _ := strconv.ParseInt(q.Get("offset"), 10, 64)
	size, _ := strconv.ParseInt(q.Get("size"), 10, 64)
	tmp := fmt.Sprintf("%s.%d.part", p, size)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, _ := f.Stat()
	if st.Size() != off {
		return map[string]int64{"have": st.Size()}, nil // the browser continues from here
	}
	f.Seek(off, io.SeekStart)
	n, err := io.Copy(f, io.LimitReader(r.Body, size-off))
	if err != nil {
		f.Truncate(off)
		return nil, err
	}
	have := off + n
	if have == size {
		if err := f.Close(); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, p); err != nil {
			return nil, err
		}
		if err := s.A.Import(p, q.Get("merge") == "1", q.Get("dedupe") == "1", true, q.Get("cal") == "1"); err != nil {
			return nil, bad("%v", err)
		}
	}
	return map[string]int64{"have": have}, nil
}

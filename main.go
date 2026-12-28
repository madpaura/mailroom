// Mailroom is a personal mail client: one program, one data folder, a web UI.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"mailroom/internal/app"
	"mailroom/internal/mimex"
	"mailroom/internal/server"
	"mailroom/internal/store"
)

//go:embed web
var web embed.FS

func main() {
	log.SetFlags(log.LstdFlags)
	home, _ := os.UserHomeDir()
	data := flag.String("data", filepath.Join(home, ".local", "share", "mailroom"), "folder that holds all mail")
	listen := flag.String("listen", "127.0.0.1:8420", "address to listen on; use 0.0.0.0:8420 to allow other computers")
	useTLS := flag.Bool("tls", false, "serve https with a self-signed certificate")
	basePath := flag.String("base", "", "sub-path when served through a reverse proxy, for example /mail")
	backup := flag.String("backup", "", "folder to offer for backups")
	desktop := flag.Bool("desktop", false, "started by the desktop app: read a secret from standard input, serve only whoever knows it, and stop when the input closes")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: mailroom [flags]                  start\n       mailroom [flags] passwd           set the sign-in password\n       mailroom [flags] restore [day]    bring back a backup from the -backup folder; the newest, or a day such as 2026-12-23")
		flag.PrintDefaults()
	}
	flag.Parse()
	base, err := server.CleanBase(*basePath)
	if err != nil {
		log.Fatal(err)
	}

	store.PlainText = mimex.Text
	if flag.Arg(0) == "restore" {
		if *backup == "" {
			log.Fatal("Say where the backup is: mailroom -backup /folder restore")
		}
		if err := os.MkdirAll(*data, 0o700); err != nil {
			log.Fatal(err)
		}
		if _, err := lockData(*data); err != nil {
			log.Fatal(err)
		}
		if err := app.Restore(*backup, *data, flag.Arg(1), log.Printf); err != nil {
			log.Fatal(err)
		}
		return
	}
	var token string
	if *desktop {
		if token, err = readToken(os.Stdin); err != nil {
			log.Fatal(err)
		}
	}
	s, err := store.Open(*data)
	if err != nil {
		log.Fatalf("cannot open %s: %v", *data, err)
	}
	defer s.Close()
	if flag.Arg(0) == "passwd" {
		if err := passwd(s); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	lock, err := lockData(*data)
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Close()
	host, _, _ := net.SplitHostPort(*listen)
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) && s.Setting("password") == "" {
		log.Fatal("Other computers can only connect once a password is set. Run: mailroom passwd")
	}
	if base != "" && s.Setting("password") == "" {
		log.Fatal("Behind a proxy Mailroom needs a password. Run: mailroom passwd")
	}
	a, err := app.New(s)
	if err != nil {
		log.Fatal(err)
	}
	a.BackupDir = *backup
	h := &server.Server{A: a, S: s, Web: web, Version: version(), Secure: *useTLS, Base: base, Token: token}
	srv := &http.Server{Addr: *listen, Handler: h.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	a.Start()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *desktop {
		go func() { // the app closes our input to stop us, and so does the system if the app crashes
			io.Copy(io.Discard, os.Stdin)
			stop()
		}()
		fmt.Printf("READY %s\n", ln.Addr())
	}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(c)
		srv.Close()
	}()
	if *useTLS {
		cert, key := filepath.Join(*data, "tls.crt"), filepath.Join(*data, "tls.key")
		if err := ensureCert(cert, key); err != nil {
			log.Fatal(err)
		}
		log.Printf("Mailroom is running at https://%s%s/", ln.Addr(), base)
		err = srv.ServeTLS(ln, cert, key)
	} else {
		log.Printf("Mailroom is running at http://%s%s/", ln.Addr(), base)
		err = srv.Serve(ln)
	}
	if !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
	}
}

// readToken reads the first line without taking anything after it.
func readToken(r io.Reader) (string, error) {
	var t []byte
	for b := make([]byte, 1); len(t) < 200; t = append(t, b[0]) {
		if _, err := io.ReadFull(r, b); err != nil {
			return "", errors.New("the desktop app did not send its secret")
		}
		if b[0] == '\n' {
			break
		}
	}
	if len(t) < 32 {
		return "", errors.New("the secret of the desktop app is too short")
	}
	return string(t), nil
}

// lockData keeps two copies of the program from using one data folder.
func lockData(data string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(data, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	taken, err := lockFile(f)
	if taken {
		err = errors.New("Mailroom is already running with this data folder. Stop it first.")
	}
	return f, err
}

func version() string {
	h := sha256.New()
	fs.WalkDir(web, ".", func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			b, _ := web.ReadFile(p)
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func passwd(s *store.Store) error {
	read := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	p, err := read("New Mailroom password: ")
	if err != nil {
		return err
	}
	if len(p) < 8 || len(p) > 72 {
		return errors.New("use between 8 and 72 characters")
	}
	q, err := read("Repeat it: ")
	if err != nil {
		return err
	}
	if p != q {
		return errors.New("the two did not match; nothing was changed")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(p), 12)
	if err != nil {
		return err
	}
	s.Exec(`DELETE FROM sessions`)
	return s.SetSetting("password", string(h))
}

func ensureCert(cert, key string) error {
	if b, err := os.ReadFile(cert); err == nil {
		if p, _ := pem.Decode(b); p != nil {
			if c, err := x509.ParseCertificate(p.Bytes); err == nil && time.Until(c.NotAfter) > 30*24*time.Hour {
				return nil
			}
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	n, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	t := &x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "Mailroom on " + host}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().AddDate(2, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{host, host + ".local", "localhost"}, BasicConstraintsValid: true}
	ifs, _ := net.InterfaceAddrs()
	for _, a := range ifs {
		if ip, ok := a.(*net.IPNet); ok {
			t.IPAddresses = append(t.IPAddresses, ip.IP)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return err
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

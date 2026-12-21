package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
)

type config struct {
	domain, account, aside, dir string
	orca, workspace             string
	mailbox                     bool
}

func parseConfig(args []string) (config, error) {
	var c config
	home, err := os.UserHomeDir()
	if err != nil {
		return c, err
	}
	f := flag.NewFlagSet("mac-agent", flag.ContinueOnError)
	f.StringVar(&c.domain, "domain", "", "relay parent domain")
	f.StringVar(&c.account, "account", "", "Aside account:profile")
	f.StringVar(&c.aside, "aside", "", "absolute path to Aside CLI")
	f.StringVar(&c.orca, "orca", "", "absolute path to Orca CLI (optional)")
	f.StringVar(&c.workspace, "orca-workspace", "", "absolute path to an existing Orca workspace")
	f.BoolVar(&c.mailbox, "orca-mailbox", false, "create the Orca mailbox (run inside an Orca terminal)")
	f.StringVar(&c.dir, "state", filepath.Join(home, "Library", "Application Support", "SecondPhoneMac"), "private state directory")
	if err := f.Parse(args); err != nil {
		return c, err
	}
	if c.mailbox || c.orca != "" || c.workspace != "" {
		if f.NArg() != 0 || !filepath.IsAbs(c.orca) || !filepath.IsAbs(c.dir) || strings.ContainsAny(c.orca+c.dir, "\r\n") {
			return c, errors.New("invalid Orca options")
		}
		if _, err := exec.LookPath(c.orca); err != nil {
			return c, err
		}
		if c.mailbox {
			return c, nil
		}
		if st, err := os.Stat(c.workspace); !filepath.IsAbs(c.workspace) || err != nil || !st.IsDir() {
			return c, errors.New("invalid Orca workspace")
		}
	}
	if f.NArg() != 0 || !regexp.MustCompile(`^([a-z0-9][a-z0-9-]*\.)+[a-z]{2,}$`).MatchString(c.domain) ||
		!regexp.MustCompile(`^u[0-9]+:[a-zA-Z0-9-]+$`).MatchString(c.account) || !filepath.IsAbs(c.dir) || !filepath.IsAbs(c.aside) {
		return c, errors.New("specify -domain example.org -account u0:profile-id -aside /absolute/path/to/aside")
	}
	if _, err := exec.LookPath(c.aside); err != nil {
		return c, err
	}
	return c, nil
}

func deviceKey(path string) (ed25519.PrivateKey, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		return key, writePrivate(path, key)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("device key must be private")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key := ed25519.PrivateKey(raw)
	if len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) {
		return nil, errors.New("invalid device key, refusing to change identity")
	}
	return key, nil
}

func dialogScript(code string) string {
	return fmt.Sprintf(`display dialog "직접 시작한 연결만 승인하세요. 맥 연결 코드를 다른 사람에게 알려주지 마세요." & return & return & "%s" with title "SecondPhone Mac · 10분 동안 유효" buttons {"확인"} default button 1 giving up after 600`, code)
}

func notifyOwner(code string) {
	// No notification history, shell, process arguments, stdout or stderr.
	go func() {
		cmd := exec.Command("/usr/bin/osascript", "-")
		cmd.Stdin = strings.NewReader(dialogScript(code))
		if cmd.Run() != nil {
			logf("pairing dialog unavailable")
		}
	}()
}

func serveRelay(c config, key ed25519.PrivateKey, s *Server) error {
	host := strings.TrimPrefix(s.base, "https://")
	cfg := client.CertManager(host, filepath.Join(c.dir, "certs"), "", "")
	l, err := client.Listen(client.Options{RelayAddr: "relay." + c.domain + ":443", Key: key, OnState: func(state string) {
		status, _, _ := strings.Cut(state, " ")
		logf("relay %s", status)
	}})
	if err != nil {
		return err
	}
	defer l.Close()
	srv := &http.Server{
		Handler: s, ReadHeaderTimeout: 30 * time.Second, ReadTimeout: 45 * time.Second, IdleTimeout: 90 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: log.New(io.Discard, "", 0),
	}
	return srv.Serve(tls.NewListener(l, cfg))
}

func run(c config) error {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(c.dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("state must be a private directory (0700)")
	}
	if c.mailbox {
		return makeMailbox(c.orca, c.dir)
	}
	lock, err := os.Open(c.dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("cannot lock state directory: %w", err)
	}
	key, err := deviceKey(filepath.Join(c.dir, "device.key"))
	if err != nil {
		return err
	}
	host := client.Host(key.Public().(ed25519.PublicKey), c.domain)
	s, err := newServer("https://"+host, filepath.Join(c.dir, "oauth.json"), nil)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	signingKey := sha256.Sum256(append([]byte("secondphone/media/v1/"), key...))
	s.media = &mediaStore{dir: filepath.Join(home, "Downloads", "secondphone"), base: s.base, key: signingKey[:]}
	s.notify = notifyOwner
	s.localKey = key.Public().(ed25519.PublicKey)
	if _, err := s.serveOwner(filepath.Join(c.dir, "owner.sock")); err != nil {
		logf("owner commands unavailable: %v", err)
	}
	s.useMuse(asideChat(c.aside, c.account))
	s.muse.cont = asideContinue(c.aside, c.account)
	s.muse.activePath = filepath.Join(home, ".local", "state", "orca-tools", "phone-desk", "muse-active.json")
	s.muse.inspect = asideReadMode(c.aside, c.account, true)
	if c.orca != "" {
		orca := newOrcaBridge(c.orca, c.dir, c.workspace)
		if err := orca.load(); err != nil {
			return err
		}
		s.enableOruna(orca.send, orca.read)
		go orca.run(context.Background())
	}
	if err := s.muse.resume(filepath.Join(c.dir, "threads.json"), asideRead(c.aside, c.account), time.Now()); err != nil {
		return err
	}
	go s.muse.monitorActiveMuse()
	logf("connector %s/mcp", s.base)
	return serveRelay(c, key, s)
}

func main() {
	syscall.Umask(0077)
	if len(os.Args) > 1 && (os.Args[1] == "owner" || os.Args[1] == "token") {
		if err := ownerCLI(os.Args[1:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "status" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(statusLine(filepath.Join(home, "Library", "Application Support", "SecondPhoneMac"), time.Now()))
		return
	}
	c, err := parseConfig(os.Args[1:])
	if err == nil {
		err = run(c)
	}
	if err != nil {
		log.Fatal(err)
	}
}

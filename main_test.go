package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

// fakePortal imitates the captive portal: /session/ answers result:true only after a login.
type fakePortal struct {
	mu        sync.Mutex
	connected bool
	logins    int
	lastBody  string
	lastAuth  string
}

func (p *fakePortal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/session/":
		if r.Header.Get("Content-Type") != "" {
			http.Error(w, "unexpected content-type on GET", http.StatusBadRequest)
			return
		}
		if p.connected {
			io.WriteString(w, `{"result":true,"message":null}`)
		} else {
			io.WriteString(w, `{"result":false,"message":"not-connected"}`)
		}
	case r.Method == http.MethodPost && r.URL.Path == "/account/login":
		b, _ := io.ReadAll(r.Body)
		p.logins++
		p.lastBody = string(b)
		p.lastAuth = r.Header.Get("X-Test")
		p.connected = true
		io.WriteString(w, `{"result":true,"sessionDuration":"30"}`)
	default:
		http.NotFound(w, r)
	}
}

func (p *fakePortal) state() (bool, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.connected, p.logins
}

func newTestRefresher(srv *httptest.Server) *refresher {
	t := true
	cfg := &Config{
		URL:           srv.URL + "/account/login",
		CheckURL:      srv.URL + "/session/",
		CheckInterval: Duration(time.Minute),
		CheckExpect:   `"result":true`,
		Headers:       map[string]string{"Content-Type": "application/json", "X-Test": "yes", "Content-Length": "999"},
		RunOnStart:    &t,
	}
	return &refresher{cfg: cfg, body: []byte(`{"u":"x"}`), client: srv.Client()}
}

func TestCheckAndLogin(t *testing.T) {
	p := &fakePortal{}
	srv := httptest.NewServer(p)
	defer srv.Close()
	r := newTestRefresher(srv)
	ctx := context.Background()

	// not connected -> one login, then connected
	r.checkAndLogin(ctx)
	if c, n := p.state(); !c || n != 1 {
		t.Fatalf("after first check: connected=%v logins=%d, want true 1", c, n)
	}
	if p.lastBody != `{"u":"x"}` || p.lastAuth != "yes" {
		t.Fatalf("login body/header = %q/%q", p.lastBody, p.lastAuth)
	}

	// connected -> no login
	r.checkAndLogin(ctx)
	if _, n := p.state(); n != 1 {
		t.Fatalf("login sent while connected: logins=%d", n)
	}

	// session expires -> login again
	p.mu.Lock()
	p.connected = false
	p.mu.Unlock()
	r.checkAndLogin(ctx)
	if c, n := p.state(); !c || n != 2 {
		t.Fatalf("after expiry: connected=%v logins=%d, want true 2", c, n)
	}
}

func TestCheckFailsOnBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer srv.Close()
	r := newTestRefresher(srv)
	r.cfg.CheckExpect = ""
	if ok, _ := r.check(context.Background()); ok {
		t.Fatal("check passed on 502")
	}
}

func TestLoadConfigNeedsTrigger(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		f := dir + "/c.json"
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	if _, _, err := loadConfig(write(`{"url":"http://x"}`)); err == nil {
		t.Fatal("config without interval and check_url accepted")
	}
	cfg, _, err := loadConfig(write(`{"url":"http://x","check_url":"http://x/s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(cfg.CheckInterval) != time.Minute {
		t.Fatalf("default check_interval = %v, want 1m", time.Duration(cfg.CheckInterval))
	}
}

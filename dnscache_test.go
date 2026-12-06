package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeNet records dial addresses and lookups; dials to addresses in down fail.
type fakeNet struct {
	dialed  []string
	lookups int
	dns     []string
	dnsErr  error
	down    map[string]bool
}

func (f *fakeNet) dialer() *cachingDialer {
	d := newCachingDialer()
	d.dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		f.dialed = append(f.dialed, addr)
		if f.down[addr] {
			return nil, errors.New("unreachable")
		}
		c, _ := net.Pipe()
		return c, nil
	}
	d.lookup = func(context.Context, string) ([]string, error) {
		f.lookups++
		return f.dns, f.dnsErr
	}
	return d
}

func (f *fakeNet) dialOK(t *testing.T, d *cachingDialer, addr string) {
	t.Helper()
	c, err := d.DialContext(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestCachingDialerAsksDNSOnce(t *testing.T) {
	f := &fakeNet{dns: []string{"10.0.0.1", "10.0.0.2"}}
	d := f.dialer()
	f.dialOK(t, d, "Portal.test:443")
	f.dnsErr = errors.New("DNS down") // later connections must not need DNS
	f.dialOK(t, d, "portal.test:443")
	f.dialOK(t, d, "portal.test:443")
	if got := strings.Join(f.dialed, " "); got != "10.0.0.1:443 10.0.0.1:443 10.0.0.1:443" || f.lookups != 1 {
		t.Fatalf("dialed %s with %d lookups", got, f.lookups)
	}
}

func TestCachingDialerReplacesDeadAddress(t *testing.T) {
	f := &fakeNet{dns: []string{"10.0.0.1"}}
	d := f.dialer()
	f.dialOK(t, d, "portal.test:443")

	// The portal moved: the cached address fails, DNS gives the new one, which is cached.
	f.down = map[string]bool{"10.0.0.1:443": true}
	f.dns = []string{"10.0.0.1", "10.0.0.9"}
	f.dialed = nil
	f.dialOK(t, d, "portal.test:443")
	f.dialOK(t, d, "portal.test:443")
	if got := strings.Join(f.dialed, " "); got != "10.0.0.1:443 10.0.0.9:443 10.0.0.9:443" || f.lookups != 2 {
		t.Fatalf("dialed %s with %d lookups", got, f.lookups)
	}
}

func TestCachingDialerKeepsAddressWhenDNSFails(t *testing.T) {
	f := &fakeNet{dns: []string{"10.0.0.1"}}
	d := f.dialer()
	f.dialOK(t, d, "portal.test:443")

	f.down = map[string]bool{"10.0.0.1:443": true}
	f.dnsErr = errors.New("DNS down")
	if _, err := d.DialContext(context.Background(), "tcp", "portal.test:443"); err == nil {
		t.Fatal("want an error when both the cached address and DNS fail")
	}
	// The portal is back: the old address is tried first, without DNS.
	f.down = nil
	f.dialed = nil
	lookups := f.lookups
	f.dialOK(t, d, "portal.test:443")
	if got := strings.Join(f.dialed, " "); got != "10.0.0.1:443" || f.lookups != lookups {
		t.Fatalf("dialed %s, %d new lookups", got, f.lookups-lookups)
	}
}

func TestCachingDialerIPLiteral(t *testing.T) {
	f := &fakeNet{}
	d := f.dialer()
	f.dialOK(t, d, "192.0.2.1:80")
	if f.dialed[0] != "192.0.2.1:80" || f.lookups != 0 {
		t.Fatalf("dialed %v with %d lookups", f.dialed, f.lookups)
	}
}

// Over real HTTPS: the second request connects by the cached IP while DNS is down, and the
// certificate is still checked against the host name (httptest's cert is for example.com).
func TestCachingDialerHTTPS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())

	d := newCachingDialer()
	dnsUp := true
	d.lookup = func(context.Context, string) ([]string, error) {
		if !dnsUp {
			return nil, errors.New("DNS down")
		}
		return []string{"127.0.0.1"}, nil
	}
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = d.DialContext
	tr.DisableKeepAlives = true // every request dials
	client := &http.Client{Transport: tr}

	for i := range 2 {
		resp, err := client.Get("https://example.com:" + port + "/")
		if err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		resp.Body.Close()
		dnsUp = false
	}
}

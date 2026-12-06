package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
)

// cachedDialTimeout bounds the attempt to reach a cached address before asking DNS again.
const cachedDialTimeout = 5 * time.Second

// cachingDialer asks DNS only for the first connection to a host, then connects to the address
// that worked for as long as it answers (until the restart). The operator's DNS is slow, and
// while the portal session is lost DNS through the VPN does not answer at all.
// TLS still checks the certificate against the host name from the URL.
//
// When the cached address does not answer, DNS is asked again and an address that works replaces
// it. If DNS fails too, the cached address is kept and tried first next time.
type cachingDialer struct {
	mu     sync.Mutex
	ips    map[string]string // lowercase host -> IP
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	lookup func(ctx context.Context, host string) ([]string, error)
}

func newCachingDialer() *cachingDialer {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &cachingDialer{ips: map[string]string{}, dial: d.DialContext, lookup: net.DefaultResolver.LookupHost}
}

func (d *cachingDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) != nil {
		return d.dial(ctx, network, addr)
	}
	key := strings.ToLower(host)
	d.mu.Lock()
	cached := d.ips[key]
	d.mu.Unlock()

	var errs []error
	if cached != "" {
		cctx, cancel := context.WithTimeout(ctx, cachedDialTimeout)
		conn, err := d.dial(cctx, network, net.JoinHostPort(cached, port))
		cancel()
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		errs = append(errs, fmt.Errorf("cached %s: %w", cached, err))
	}

	addrs, err := d.lookup(ctx, host)
	if err != nil {
		return nil, errors.Join(append(errs, err)...)
	}
	for _, ip := range addrs {
		if ip == cached {
			continue // just failed
		}
		conn, err := d.dial(ctx, network, net.JoinHostPort(ip, port))
		if err != nil {
			errs = append(errs, err)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		d.mu.Lock()
		d.ips[key] = ip
		d.mu.Unlock()
		if cached == "" {
			slog.Info("address cached", "host", host, "ip", ip)
		} else {
			slog.Warn("cached address does not answer, using a new one from DNS", "host", host, "old", cached, "ip", ip)
		}
		return conn, nil
	}
	if len(errs) == 0 {
		errs = append(errs, fmt.Errorf("DNS gave no address for %s", host))
	}
	return nil, errors.Join(errs...)
}

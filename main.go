// connect-refresher keeps a captive-portal session alive by sending a POST request (the login)
// to a configured URL with configured headers and body.
//
// Two triggers, either or both:
//   - check_url: GET it every check_interval; when the answer does not look connected
//     (non-2xx, or the body lacks check_expect), send the login at once;
//   - interval: send the login every interval regardless.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type Config struct {
	URL        string            `json:"url"`
	Interval   Duration          `json:"interval"`
	Timeout    Duration          `json:"timeout"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	BodyFile   string            `json:"body_file"`
	RunOnStart *bool             `json:"run_on_start"`
	LogBody    bool              `json:"log_response_body"`

	CheckURL      string   `json:"check_url"`
	CheckInterval Duration `json:"check_interval"`
	CheckExpect   string   `json:"check_expect"`

	// Optional: the portal ends a session SessionDuration after the login that opened it.
	// From NearEndWindow before that moment the check runs every CheckIntervalNearEnd.
	SessionDuration      Duration `json:"session_duration"`
	NearEndWindow        Duration `json:"near_end_window"`
	CheckIntervalNearEnd Duration `json:"check_interval_near_end"`
}

// Duration accepts Go duration strings in JSON, e.g. "30s", "5m", "1h30m".
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string like \"30s\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func loadConfig(path string) (*Config, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}

	if cfg.URL == "" {
		return nil, nil, errors.New("config: url is required")
	}
	if cfg.Interval < 0 || cfg.CheckInterval < 0 {
		return nil, nil, errors.New("config: intervals must not be negative")
	}
	if cfg.CheckURL != "" && cfg.CheckInterval == 0 {
		cfg.CheckInterval = Duration(time.Minute)
	}
	if cfg.SessionDuration < 0 || cfg.NearEndWindow < 0 || cfg.CheckIntervalNearEnd < 0 {
		return nil, nil, errors.New("config: session settings must not be negative")
	}
	if cfg.SessionDuration > 0 {
		if cfg.CheckURL == "" {
			return nil, nil, errors.New("config: session_duration needs check_url")
		}
		if cfg.NearEndWindow == 0 {
			cfg.NearEndWindow = Duration(2 * time.Minute)
		}
		if cfg.CheckIntervalNearEnd == 0 {
			cfg.CheckIntervalNearEnd = Duration(15 * time.Second)
		}
	}
	if cfg.CheckURL == "" && cfg.Interval == 0 {
		return nil, nil, errors.New("config: set interval (e.g. \"15m\") or check_url, or both")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = Duration(30 * time.Second)
	}
	if cfg.RunOnStart == nil {
		t := true
		cfg.RunOnStart = &t
	}
	if cfg.Body != "" && cfg.BodyFile != "" {
		return nil, nil, errors.New("config: set either body or body_file, not both")
	}

	body := []byte(cfg.Body)
	if cfg.BodyFile != "" {
		body, err = os.ReadFile(cfg.BodyFile)
		if err != nil {
			return nil, nil, fmt.Errorf("read body_file: %w", err)
		}
	}
	return &cfg, body, nil
}

type refresher struct {
	cfg    *Config
	body   []byte
	client *http.Client
	// connected is the result of the last check: nil before the first one.
	connected *bool
	// sessionStart is when our login opened the current session; zero if unknown
	// (e.g. the session was already open at startup).
	sessionStart time.Time
	now          func() time.Time
}

// nextCheckDelay: check_interval normally; check_interval_near_end from near_end_window before
// the expected end of the session (and after it, until the session is seen lost).
func (r *refresher) nextCheckDelay() time.Duration {
	normal := time.Duration(r.cfg.CheckInterval)
	if r.sessionStart.IsZero() || r.cfg.SessionDuration <= 0 {
		return normal
	}
	fastFrom := r.sessionStart.Add(time.Duration(r.cfg.SessionDuration) - time.Duration(r.cfg.NearEndWindow))
	until := fastFrom.Sub(r.now())
	if until <= 0 {
		return time.Duration(r.cfg.CheckIntervalNearEnd)
	}
	return min(normal, until)
}

func (r *refresher) newRequest(ctx context.Context, method, url string, body []byte) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, err
	}
	for k, v := range r.cfg.Headers {
		switch http.CanonicalHeaderKey(k) {
		case "Host":
			req.Host = v
			continue
		case "Content-Length":
			continue // computed from the body
		case "Content-Type":
			if body == nil {
				continue
			}
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

// login sends the configured POST request. Returns true on a 2xx answer.
func (r *refresher) login(ctx context.Context, reason string) bool {
	req, err := r.newRequest(ctx, http.MethodPost, r.cfg.URL, r.body)
	if err != nil {
		slog.Error("build request", "err", err)
		return false
	}
	start := time.Now()
	resp, err := r.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("login failed", "reason", reason, "url", r.cfg.URL, "err", err, "elapsed", time.Since(start))
		}
		return false
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	attrs := []any{"reason", reason, "status", resp.StatusCode, "elapsed", time.Since(start).Round(time.Millisecond)}
	if r.cfg.LogBody || resp.StatusCode >= 400 {
		attrs = append(attrs, "response", string(respBody))
	}
	if resp.StatusCode >= 400 {
		slog.Warn("login returned error status", attrs...)
		return false
	}
	slog.Info("login ok", attrs...)
	return true
}

// check asks check_url whether the session is alive.
func (r *refresher) check(ctx context.Context) (bool, string) {
	req, err := r.newRequest(ctx, http.MethodGet, r.cfg.CheckURL, nil)
	if err != nil {
		return false, err.Error()
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	detail := fmt.Sprintf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, detail
	}
	if r.cfg.CheckExpect != "" && !bytes.Contains(b, []byte(r.cfg.CheckExpect)) {
		return false, detail
	}
	return true, detail
}

// checkAndLogin logs only changes of the state, so a healthy session leaves no log lines.
func (r *refresher) checkAndLogin(ctx context.Context) {
	ok, detail := r.check(ctx)
	if ctx.Err() != nil {
		return
	}
	if ok {
		if r.connected == nil || !*r.connected {
			slog.Info("session active")
		}
		r.connected = &ok
		// The session lives longer than expected (opened by someone else, or the portal changed):
		// forget its start, back to the normal interval until it is lost.
		if !r.sessionStart.IsZero() && r.cfg.SessionDuration > 0 &&
			r.now().After(r.sessionStart.Add(time.Duration(r.cfg.SessionDuration+r.cfg.NearEndWindow))) {
			slog.Warn("session outlived session_duration", "opened", r.sessionStart.Format(time.TimeOnly))
			r.sessionStart = time.Time{}
		}
		return
	}
	if r.connected == nil || *r.connected {
		lived := ""
		if !r.sessionStart.IsZero() {
			lived = r.now().Sub(r.sessionStart).Round(time.Second).String()
		}
		slog.Warn("session lost", "lived", lived, "check", detail)
	}
	r.connected = &ok
	r.sessionStart = time.Time{}
	loginAt := r.now()
	if r.login(ctx, "session lost") {
		// re-check now: a successful login answer does not always mean the session is open
		if ok2, d2 := r.check(ctx); ok2 {
			r.sessionStart = loginAt
			attrs := []any{}
			if r.cfg.SessionDuration > 0 {
				attrs = append(attrs, "expected_end", loginAt.Add(time.Duration(r.cfg.SessionDuration)).Format(time.TimeOnly))
			}
			slog.Info("session restored", attrs...)
			r.connected = &ok2
		} else if ctx.Err() == nil {
			slog.Warn("still not connected after login", "check", d2)
		}
	}
}

func (r *refresher) run(ctx context.Context) {
	var checkC, loginC <-chan time.Time
	var checkT *time.Timer
	if r.cfg.CheckURL != "" {
		checkT = time.NewTimer(time.Duration(r.cfg.CheckInterval))
		defer checkT.Stop()
		checkC = checkT.C
	}
	if r.cfg.Interval > 0 {
		t := time.NewTicker(time.Duration(r.cfg.Interval))
		defer t.Stop()
		loginC = t.C
	}

	if *r.cfg.RunOnStart {
		if r.cfg.CheckURL != "" {
			r.checkAndLogin(ctx)
		} else {
			r.login(ctx, "start")
		}
	}
	if checkT != nil {
		checkT.Reset(r.nextCheckDelay())
	}
	for {
		select {
		case <-ctx.Done():
			slog.Info("stopping")
			return
		case <-checkC:
			r.checkAndLogin(ctx)
			checkT.Reset(r.nextCheckDelay())
		case <-loginC:
			r.login(ctx, "interval")
		}
	}
}

// newClient connects through the address cache, so DNS is asked only for the first connection
// and when the cached address stops answering.
func newClient(cfg *Config) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = newCachingDialer().DialContext
	return &http.Client{Timeout: time.Duration(cfg.Timeout), Transport: tr}
}

func main() {
	configPath := flag.String("config", "config.json", "path to JSON config file")
	once := flag.Bool("once", false, "send a single login request and exit")
	flag.Parse()

	cfg, body, err := loadConfig(*configPath)
	if err != nil {
		slog.Error("startup", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := &refresher{cfg: cfg, body: body, client: newClient(cfg), now: time.Now}
	if *once {
		r.login(ctx, "once")
		return
	}

	slog.Info("started", "url", cfg.URL,
		"interval", time.Duration(cfg.Interval).String(),
		"check_url", cfg.CheckURL, "check_interval", time.Duration(cfg.CheckInterval).String(),
		"session_duration", time.Duration(cfg.SessionDuration).String(),
		"near_end", time.Duration(cfg.CheckIntervalNearEnd).String()+" in last "+time.Duration(cfg.NearEndWindow).String())
	r.run(ctx)
}

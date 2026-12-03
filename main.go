// connect-refresher periodically sends a POST request to a configured URL
// with configured headers and body.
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
	if cfg.Interval <= 0 {
		return nil, nil, errors.New("config: interval must be > 0 (e.g. \"5m\")")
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

func send(ctx context.Context, client *http.Client, cfg *Config, body []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		slog.Error("build request", "err", err)
		return
	}
	for k, v := range cfg.Headers {
		switch http.CanonicalHeaderKey(k) {
		case "Host":
			req.Host = v
			continue
		case "Content-Length":
			continue // computed from the body
		}
		req.Header.Set(k, v)
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("request failed", "url", cfg.URL, "err", err, "elapsed", time.Since(start))
		}
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	attrs := []any{"status", resp.StatusCode, "elapsed", time.Since(start).Round(time.Millisecond)}
	if cfg.LogBody || resp.StatusCode >= 400 {
		attrs = append(attrs, "response", string(respBody))
	}
	if resp.StatusCode >= 400 {
		slog.Warn("request returned error status", attrs...)
	} else {
		slog.Info("request ok", attrs...)
	}
}

func main() {
	configPath := flag.String("config", "config.json", "path to JSON config file")
	once := flag.Bool("once", false, "send a single request and exit")
	flag.Parse()

	cfg, body, err := loadConfig(*configPath)
	if err != nil {
		slog.Error("startup", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := &http.Client{Timeout: time.Duration(cfg.Timeout)}

	if *once {
		send(ctx, client, cfg, body)
		return
	}

	slog.Info("started", "url", cfg.URL, "interval", time.Duration(cfg.Interval).String())
	if *cfg.RunOnStart {
		send(ctx, client, cfg, body)
	}

	ticker := time.NewTicker(time.Duration(cfg.Interval))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("stopping")
			return
		case <-ticker.C:
			send(ctx, client, cfg, body)
		}
	}
}

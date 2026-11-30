// Package cli is the surgefront command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/signal"
	"strings"
	"time"

	"github.com/zaheercena/surgefront/internal/app"
	"github.com/zaheercena/surgefront/internal/buildinfo"
	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/logging"
)

const usageText = `surgefront — traffic orchestration infrastructure

Usage:
  surgefront serve
  surgefront migrate
  surgefront health [--url URL] [--ready] [--timeout 3s]
  surgefront version

serve and migrate read SURGEFRONT_* environment variables.
health does not. By default it probes the local liveness endpoint.
`

// Run executes one command and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer, lookup config.Lookup) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:], stderr, lookup)
	case "migrate":
		return runMigrate(args[1:], stderr, lookup)
	case "health":
		return runHealth(args[1:], stderr, lookup)
	case "version", "--version", "-version":
		fmt.Fprintf(stdout, "surgefront %s\ncommit: %s\nbuilt: %s\n", buildinfo.Version, buildinfo.Commit, buildinfo.Date)
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usageText)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usageText)
		return 2
	}
}

func runServe(args []string, stderr io.Writer, lookup config.Lookup) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "serve does not take arguments")
		return 2
	}
	cfg, code := load(stderr, lookup, config.Needs{Database: true, Redis: true})
	if code != 0 {
		return code
	}
	logger := logging.New(stderr, cfg.Log.Level, cfg.Log.Format)
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()
	if err := app.New(cfg, logger).Serve(ctx); err != nil {
		logger.Error("server stopped", "error", logging.Redact(err.Error()))
		return 1
	}
	logger.Info("server stopped")
	return 0
}

func runMigrate(args []string, stderr io.Writer, lookup config.Lookup) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "migrate does not take arguments")
		return 2
	}
	cfg, code := load(stderr, lookup, config.Needs{Database: true})
	if code != 0 {
		return code
	}
	logger := logging.New(stderr, cfg.Log.Level, cfg.Log.Format)
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()
	if err := app.New(cfg, logger).Migrate(ctx); err != nil {
		logger.Error("migration failed", "error", logging.Redact(err.Error()))
		return 1
	}
	return 0
}

func load(stderr io.Writer, lookup config.Lookup, needs config.Needs) (config.Config, int) {
	cfg, err := config.Load(lookup)
	if err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return config.Config{}, 1
	}
	if err := cfg.Validate(needs); err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return config.Config{}, 1
	}
	return cfg, 0
}

func runHealth(args []string, stderr io.Writer, lookup config.Lookup) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rawURL := fs.String("url", "", "full health or readiness URL")
	ready := fs.Bool("ready", false, "probe readiness instead of liveness")
	timeout := fs.Duration("timeout", 3*time.Second, "request timeout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(fs.Args()) != 0 {
		fmt.Fprintln(stderr, "health does not take positional arguments")
		return 2
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "timeout must be positive")
		return 2
	}
	if *rawURL != "" && *ready {
		fmt.Fprintln(stderr, "pass either --url or --ready")
		return 2
	}

	target := *rawURL
	if target == "" {
		addr := ":8080"
		if lookup != nil {
			if v, ok := lookup("SURGEFRONT_HTTP_ADDR"); ok && strings.TrimSpace(v) != "" {
				addr = strings.TrimSpace(v)
			}
		}
		var err error
		target, err = defaultHealthURL(addr, *ready)
		if err != nil {
			fmt.Fprintf(stderr, "health address: %v\n", err)
			return 2
		}
	}
	if err := validateHealthURL(target); err != nil {
		fmt.Fprintf(stderr, "health url: %v\n", err)
		return 2
	}
	if err := probe(target, *timeout); err != nil {
		fmt.Fprintf(stderr, "health check %s failed: %v\n", logging.Redact(target), err)
		return 1
	}
	return 0
}

func defaultHealthURL(addr string, ready bool) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	path := "/api/v1/health"
	if ready {
		path = "/api/v1/ready"
	}
	return "http://" + net.JoinHostPort(host, port) + path, nil
}

func validateHealthURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("scheme must be http or https")
	}
	if u.Host == "" {
		return errors.New("host is required")
	}
	return nil
}

func probe(target string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

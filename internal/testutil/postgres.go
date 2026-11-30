// Package testutil starts PostgreSQL for tests.
package testutil

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

// StartPostgres downloads, if needed, and starts a temporary PostgreSQL 16 server.
// The returned DSN uses 127.0.0.1 and sslmode=disable. stop terminates the server.
func StartPostgres() (dsn string, stop func() error, err error) {
	var last error
	for attempt := 1; attempt <= 3; attempt++ {
		dsn, stop, err = startOnce()
		if err == nil {
			return dsn, stop, nil
		}
		last = err
	}
	return "", nil, last
}

func startOnce() (string, func() error, error) {
	port, err := freePort()
	if err != nil {
		return "", nil, err
	}
	runtime, err := os.MkdirTemp("", "surgefront-pg-")
	if err != nil {
		return "", nil, err
	}
	logs := &lockedBuffer{}
	cfg := embeddedpostgres.DefaultConfig().
		Version(embeddedpostgres.V16).
		Port(uint32(port)).
		Database("surgefront").
		Username("surgefront").
		Password("surgefront").
		Locale("C").
		Encoding("UTF8").
		StartTimeout(3 * time.Minute).
		Logger(logs).
		RuntimePath(runtime).
		CachePath(filepath.Join(os.TempDir(), "surgefront-embedded-postgres")).
		StartParameters(map[string]string{
			"listen_addresses":   "127.0.0.1",
			"max_connections":    "30",
			"fsync":              "off",
			"synchronous_commit": "off",
			"full_page_writes":   "off",
		})

	db := embeddedpostgres.NewDatabase(cfg)
	if err := withCacheLock(func() error { return db.Start() }); err != nil {
		_ = db.Stop()
		_ = os.RemoveAll(runtime)
		return "", nil, fmt.Errorf("start postgres: %w\n%s", err, logs.Tail(4096))
	}
	dsn := fmt.Sprintf("postgres://surgefront:surgefront@127.0.0.1:%d/surgefront?sslmode=disable", port)
	stop := func() error {
		stopErr := db.Stop()
		rmErr := os.RemoveAll(runtime)
		return errors.Join(stopErr, rmErr)
	}
	return dsn, stop, nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		return 0, err
	}
	return port, nil
}

func withCacheLock(fn func() error) error {
	dir := filepath.Join(os.TempDir(), "surgefront-embedded-postgres")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "start.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *lockedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *lockedBuffer) Tail(n int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.b.String()
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

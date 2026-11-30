// Package migrate applies forward-only SQL migrations.
//
// Each migration file runs in one PostgreSQL transaction. A session advisory
// lock prevents two processes from migrating at the same time. Applied files
// are identified by version, name, and a SHA-256 checksum of the file bytes.
// Editing a file after it has been applied is an error. There is no down command:
// schema changes ship as new files.
package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// lockKey serializes migrations. It is an arbitrary constant, not derived from input.
const lockKey int64 = 7482931654039281

var migrationFile = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.up\.sql$`)

const schemaMigrationsSQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version bigint PRIMARY KEY,
    name text NOT NULL,
    checksum text NOT NULL,
    applied_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT schema_migrations_version_positive CHECK (version > 0),
    CONSTRAINT schema_migrations_name_format CHECK (name ~ '^[a-z0-9_]+$'),
    CONSTRAINT schema_migrations_checksum_format CHECK (checksum ~ '^[0-9a-f]{64}$')
);
COMMENT ON TABLE schema_migrations IS 'Applied SQL migrations. Do not edit rows; checksums must match the files compiled into the binary.';
`

// File is one versioned SQL migration.
type File struct {
	Version  int
	Name     string
	SQL      string
	Checksum string
}

// Applied is a row recorded in schema_migrations.
type Applied struct {
	Version  int
	Name     string
	Checksum string
}

type settings struct {
	lockWait time.Duration
}

// Apply migrates conn to the files in fsys.
func Apply(ctx context.Context, logger *slog.Logger, conn *pgx.Conn, fsys fs.FS) error {
	return apply(ctx, logger, conn, fsys, settings{lockWait: 60 * time.Second})
}

func apply(ctx context.Context, logger *slog.Logger, conn *pgx.Conn, fsys fs.FS, s settings) error {
	if err := acquire(ctx, conn, s.lockWait); err != nil {
		return err
	}
	defer release(conn)

	for _, stmt := range []string{
		"SET statement_timeout = '5min'",
		"SET lock_timeout = '15s'",
		"SET search_path = public",
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("prepare migration session: %w", err)
		}
	}

	files, err := Load(fsys)
	if err != nil {
		return err
	}
	if err := ensureSchemaMigrations(ctx, conn); err != nil {
		return err
	}
	applied, err := readApplied(ctx, conn)
	if err != nil {
		return err
	}
	pending, err := Plan(files, applied)
	if err != nil {
		return err
	}
	for _, file := range pending {
		if err := applyFile(ctx, logger, conn, file); err != nil {
			return err
		}
	}
	if logger != nil {
		logger.InfoContext(ctx, "migrations complete", "pending", len(pending), "total", len(files))
	}
	return nil
}

// Load reads migration files from fsys.
// SQL files that do not match NNNN_name.up.sql are rejected.
func Load(fsys fs.FS) ([]File, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	files := make([]File, 0, len(entries))
	seen := make(map[int]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if len(name) < 4 || name[len(name)-4:] != ".sql" {
			continue
		}
		match := migrationFile.FindStringSubmatch(name)
		if match == nil {
			return nil, fmt.Errorf("migrations: invalid filename %s", name)
		}
		version, err := strconv.Atoi(match[1])
		if err != nil || version < 1 {
			return nil, fmt.Errorf("migrations: invalid version in %s", name)
		}
		if prev, ok := seen[version]; ok {
			return nil, fmt.Errorf("migrations: duplicate version %d in %s and %s", version, prev, name)
		}
		seen[version] = name
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("migrations: read %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		files = append(files, File{
			Version:  version,
			Name:     match[2],
			SQL:      string(body),
			Checksum: hex.EncodeToString(sum[:]),
		})
	}
	if len(files) == 0 {
		return nil, errors.New("migrations: no migration files found")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Version < files[j].Version })
	return files, nil
}

// Plan returns the migrations that still need to run.
// A checksum or name mismatch, a missing applied file, or a file older than
// the newest applied version that was never recorded is an error.
func Plan(files []File, applied []Applied) ([]File, error) {
	byVersion := make(map[int]File, len(files))
	for _, file := range files {
		byVersion[file.Version] = file
	}
	appliedSet := make(map[int]Applied, len(applied))
	maxApplied := 0
	for _, row := range applied {
		appliedSet[row.Version] = row
		if row.Version > maxApplied {
			maxApplied = row.Version
		}
		file, ok := byVersion[row.Version]
		if !ok {
			return nil, fmt.Errorf("migrations: applied version %d (%s) is missing from the filesystem", row.Version, row.Name)
		}
		if file.Checksum != row.Checksum {
			return nil, fmt.Errorf("migrations: checksum mismatch for version %d (%s)", row.Version, file.Name)
		}
		if file.Name != row.Name {
			return nil, fmt.Errorf("migrations: name mismatch for version %d: database has %s, file has %s", row.Version, row.Name, file.Name)
		}
	}
	pending := make([]File, 0)
	for _, file := range files {
		if _, ok := appliedSet[file.Version]; ok {
			continue
		}
		if file.Version <= maxApplied {
			return nil, fmt.Errorf("migrations: version %d (%s) is not recorded and is older than applied version %d", file.Version, file.Name, maxApplied)
		}
		pending = append(pending, file)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].Version < pending[j].Version })
	return pending, nil
}

func ensureSchemaMigrations(ctx context.Context, conn *pgx.Conn) error {
	stmts, err := Split(schemaMigrationsSQL)
	if err != nil {
		return fmt.Errorf("schema_migrations: %w", err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin schema_migrations: %w", err)
	}
	for i, stmt := range stmts {
		if err := validateStatement(stmt); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("schema_migrations statement %d: %w", i+1, err)
		}
		if _, err := tx.Exec(ctx, stmt); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("schema_migrations statement %d: %w", i+1, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit schema_migrations: %w", err)
	}
	return nil
}

func readApplied(ctx context.Context, conn *pgx.Conn) ([]Applied, error) {
	rows, err := conn.Query(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()
	var applied []Applied
	for rows.Next() {
		var version int64
		var row Applied
		if err := rows.Scan(&version, &row.Name, &row.Checksum); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		if version > math.MaxInt {
			return nil, fmt.Errorf("schema_migrations version %d does not fit in an int", version)
		}
		row.Version = int(version)
		applied = append(applied, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	return applied, nil
}

func applyFile(ctx context.Context, logger *slog.Logger, conn *pgx.Conn, file File) error {
	stmts, err := Split(file.SQL)
	if err != nil {
		return fmt.Errorf("migration %04d %s: %w", file.Version, file.Name, err)
	}
	if len(stmts) == 0 {
		return fmt.Errorf("migration %04d %s has no statements", file.Version, file.Name)
	}
	for i, stmt := range stmts {
		if err := validateStatement(stmt); err != nil {
			return fmt.Errorf("migration %04d %s statement %d: %w", file.Version, file.Name, i+1, err)
		}
	}
	if logger != nil {
		logger.InfoContext(ctx, "applying migration", "version", file.Version, "name", file.Name)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration %04d %s: %w", file.Version, file.Name, err)
	}
	for i, stmt := range stmts {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %04d %s statement %d: %w", file.Version, file.Name, i+1, err)
		}
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`,
		file.Version, file.Name, file.Checksum,
	); err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("record migration %04d %s: %w", file.Version, file.Name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %04d %s: %w", file.Version, file.Name, err)
	}
	return nil
}

func acquire(ctx context.Context, conn *pgx.Conn, wait time.Duration) error {
	if wait <= 0 {
		return errors.New("migration lock wait must be positive")
	}
	deadline := time.Now().Add(wait)
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("acquire migration lock: %w", err)
		}
		var locked bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&locked); err != nil {
			return fmt.Errorf("acquire migration lock: %w", err)
		}
		if locked {
			return nil
		}
		if !time.Now().Before(deadline) {
			return errors.New("timed out waiting for migration lock")
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("acquire migration lock: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

func release(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", lockKey)
}

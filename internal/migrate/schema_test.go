package migrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/zaheercena/surgefront/internal/testutil"
	"github.com/zaheercena/surgefront/migrations"
)

func TestMain(m *testing.M) {
	url, stop, err := testutil.StartPostgres()
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres: %v\n", err)
		os.Exit(1)
	}
	testDatabaseURL = url
	code := m.Run()
	if err := stop(); err != nil {
		fmt.Fprintf(os.Stderr, "stop postgres: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

var testDatabaseURL string

func TestMigrationsAreIdempotent(t *testing.T) {
	conn := testConn(t)
	logger := discard()
	if err := Apply(context.Background(), logger, conn, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background(), logger, conn, migrations.FS); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("applied migrations = %d", n)
	}
}

func TestSchemaRules(t *testing.T) {
	conn := testConn(t)
	if err := Apply(context.Background(), discard(), conn, migrations.FS); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	slug := unique("acme")

	var orgID string
	var created, updated time.Time
	err := conn.QueryRow(ctx, `
		INSERT INTO organizations (name, slug)
		VALUES ('Acme', $1)
		RETURNING id, created_at, updated_at
	`, slug).Scan(&orgID, &created, &updated)
	if err != nil {
		t.Fatal(err)
	}

	_, err = conn.Exec(ctx, `INSERT INTO organizations (name, slug) VALUES ('Bad', 'Not A Slug')`)
	if !isCode(err, "23514") {
		t.Fatalf("slug check = %v", err)
	}

	time.Sleep(30 * time.Millisecond)
	if _, err := conn.Exec(ctx, `UPDATE organizations SET name = 'Acme Renamed' WHERE id = $1`, orgID); err != nil {
		t.Fatal(err)
	}
	var updatedAfter time.Time
	if err := conn.QueryRow(ctx, `SELECT updated_at FROM organizations WHERE id = $1`, orgID).Scan(&updatedAfter); err != nil {
		t.Fatal(err)
	}
	if !updatedAfter.After(updated) {
		t.Fatalf("updated_at %s did not move past %s", updatedAfter, updated)
	}

	var email string
	var userID string
	err = conn.QueryRow(ctx, `
		INSERT INTO users (email, display_name)
		VALUES ('Ada@Example.com', 'Ada')
		RETURNING id, email
	`).Scan(&userID, &email)
	if err != nil {
		t.Fatal(err)
	}
	if email != "ada@example.com" {
		t.Fatalf("email = %s", email)
	}
	_, err = conn.Exec(ctx, `INSERT INTO users (email, display_name) VALUES ('ada@example.com', 'Duplicate')`)
	if !isCode(err, "23505") {
		t.Fatalf("duplicate email = %v", err)
	}

	_, err = conn.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role)
		VALUES ($1, $2, 'owner')
	`, orgID, userID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role)
		VALUES ($1, $2, 'viewer')
	`, orgID, userID)
	if !isCode(err, "23505") {
		t.Fatalf("duplicate membership = %v", err)
	}
	var otherID string
	err = conn.QueryRow(ctx, `
		INSERT INTO users (email, display_name)
		VALUES ('other@example.com', 'Other')
		RETURNING id
	`).Scan(&otherID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role)
		VALUES ($1, $2, 'superuser')
	`, orgID, otherID)
	if !isCode(err, "23514") {
		t.Fatalf("role check = %v", err)
	}

	if _, err := conn.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, orgID); err != nil {
		t.Fatal(err)
	}
	var memberships int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE user_id = $1`, userID).Scan(&memberships); err != nil {
		t.Fatal(err)
	}
	if memberships != 0 {
		t.Fatalf("memberships survived organization delete: %d", memberships)
	}
	var users int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = $1`, userID).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if users != 1 {
		t.Fatal("user should remain after the organization is deleted")
	}
}

func TestChecksumMismatch(t *testing.T) {
	conn := testConn(t)
	if err := Apply(context.Background(), discard(), conn, migrations.FS); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var original string
	if err := conn.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version = 1`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `UPDATE schema_migrations SET checksum = $1 WHERE version = 1`, original)
	})
	bogus := strings.Repeat("ab", 32)
	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET checksum = $1 WHERE version = 1`, bogus); err != nil {
		t.Fatal(err)
	}
	err := Apply(ctx, discard(), conn, migrations.FS)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v", err)
	}
}

func TestMigrationLockTimeout(t *testing.T) {
	holder := testConn(t)
	worker := testConn(t)
	ctx := context.Background()
	var locked bool
	if err := holder.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	if !locked {
		t.Fatal("lock was not acquired")
	}
	t.Cleanup(func() {
		_, _ = holder.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
	})

	err := apply(ctx, discard(), worker, migrations.FS, settings{lockWait: 200 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for migration lock") {
		t.Fatalf("err = %v", err)
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	admin := testConn(t)
	if _, err := admin.Exec(context.Background(), `CREATE DATABASE surgefront_rollback`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS surgefront_rollback WITH (FORCE)`)
	})

	cfg, err := pgx.ParseConfig(testDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = "surgefront_rollback"
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	fsys := fstest.MapFS{
		"0001_partial.up.sql": {Data: []byte("CREATE TABLE should_rollback (id int);\nSELECT missing_relation;\n")},
	}
	if err := Apply(ctx, discard(), conn, fsys); err == nil {
		t.Fatal("expected migration error")
	}
	var exists bool
	if err := conn.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public' AND c.relname = 'should_rollback'
		)
	`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("failed migration left a table behind")
	}
}

func testConn(t *testing.T) *pgx.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, testDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func discard() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func isCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func unique(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()%1_000_000_000)
}

package migrate

import (
	"strings"
	"testing"

	"github.com/zaheercena/surgefront/migrations"
)

func TestSplitStatements(t *testing.T) {
	script := `
SELECT 1; -- trailing comment with a ; semicolon

CREATE FUNCTION f() RETURNS int
LANGUAGE plpgsql
AS $fn$
BEGIN
    RETURN 1;
END;
$fn$;

SELECT 'semicolons; stay';
/* block ; comment */
SELECT 2;
`
	stmts, err := Split(script)
	if err != nil {
		t.Fatal(err)
	}
	if len(stmts) != 4 {
		t.Fatalf("statements = %d\n%#v", len(stmts), stmts)
	}
	if !strings.Contains(stmts[1], "RETURN 1;") || strings.TrimSpace(stmts[1]) == "RETURN 1" {
		t.Fatalf("function body was split: %s", stmts[1])
	}
	if !strings.Contains(stmts[2], "semicolons; stay") {
		t.Fatalf("string was split: %s", stmts[2])
	}
}

func TestSplitErrors(t *testing.T) {
	for _, script := range []string{"SELECT 'unterminated", "SELECT $tag$unterminated", "SELECT /* unterminated"} {
		if _, err := Split(script); err == nil {
			t.Fatalf("expected error for %q", script)
		}
	}
}

func TestValidateStatement(t *testing.T) {
	if err := validateStatement("CREATE INDEX CONCURRENTLY idx ON t (id)"); err == nil {
		t.Fatal("expected CONCURRENTLY to be rejected")
	}
	if err := validateStatement("BEGIN"); err == nil {
		t.Fatal("expected BEGIN to be rejected")
	}
	if err := validateStatement("CREATE TABLE t (id int)"); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationsSplitCleanly(t *testing.T) {
	files, err := Load(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Version != 1 || files[0].Name != "identity" || files[1].Version != 2 || files[1].Name != "control" {
		t.Fatalf("files = %d", len(files))
	}
	var sawFunction bool
	for _, file := range files {
		stmts, err := Split(file.SQL)
		if err != nil {
			t.Fatal(err)
		}
		if len(stmts) < 8 {
			t.Fatalf("%s has %d statements", file.Name, len(stmts))
		}
		for i, stmt := range stmts {
			if err := validateStatement(stmt); err != nil {
				t.Fatalf("%s statement %d: %v\n%s", file.Name, i+1, err, stmt)
			}
			if strings.Contains(stmt, "surgefront_set_updated_at") && strings.Contains(stmt, "RETURN NEW") {
				sawFunction = true
			}
			if strings.TrimSpace(stmt) == "RETURN NEW" {
				t.Fatal("function body was split")
			}
		}
	}
	if !sawFunction {
		t.Fatal("updated_at function was not kept intact")
	}
}

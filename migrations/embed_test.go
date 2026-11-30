package migrations

import (
	"bytes"
	"testing"
)

func TestIdentityMigrationEmbedded(t *testing.T) {
	body, err := FS.ReadFile("0001_identity.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte("CREATE TABLE organizations")) {
		t.Fatal("identity migration is missing organizations")
	}
}

// Package migrations contains the SQL files compiled into the surgefront binary.
package migrations

import "embed"

// FS is the set of forward-only migration files.
//
//go:embed *.sql
var FS embed.FS

// Package buildinfo holds version metadata injected at link time.
package buildinfo

// Version, Commit, and Date identify the built binary.
// The Makefile and Dockerfile override them with -ldflags.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

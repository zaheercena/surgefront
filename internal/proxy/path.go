package proxy

import (
	"errors"
	"net/url"
	"path"
	"strings"
)

var errBadPath = errors.New("request path is invalid")

// CanonicalPath applies the same path rules the proxy uses for routing.
func CanonicalPath(raw string) (string, error) {
	return canonicalize(raw)
}

// canonicalize rejects traversal, encoded slashes, and dot segments.
// A trailing slash other than the root is removed so /checkout/ matches /checkout.
func canonicalize(raw string) (string, error) {
	if raw == "" {
		raw = "/"
	}
	if !strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") || strings.ContainsRune(raw, 0) {
		return "", errBadPath
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return "", errBadPath
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil || strings.Contains(decoded, "\\") || strings.ContainsRune(decoded, 0) {
		return "", errBadPath
	}
	trimmed := strings.TrimRight(decoded, "/")
	if trimmed == "" {
		trimmed = "/"
	}
	cleaned := path.Clean(decoded)
	if cleaned != trimmed && cleaned != decoded {
		return "", errBadPath
	}
	if !strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "..") {
		return "", errBadPath
	}
	return cleaned, nil
}

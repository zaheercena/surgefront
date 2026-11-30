package control

import (
	"errors"
	"strings"
)

// Classify maps a service error to an HTTP status and a public code.
// ok is false when the error must be logged and hidden from the client.
func Classify(err error) (status int, code, msg string, ok bool) {
	if err == nil {
		return 0, "", "", false
	}
	var coded codedError
	if errors.As(err, &coded) {
		return coded.status, coded.code, coded.msg, true
	}
	var field FieldError
	if errors.As(err, &field) {
		return 400, "invalid", field.Msg, true
	}
	var limited RateError
	if errors.As(err, &limited) {
		return 429, "rate_limited", "too many requests", true
	}
	switch {
	case errors.Is(err, ErrUnauthorized):
		return 401, "unauthorized", "unauthorized", true
	case errors.Is(err, ErrForbidden):
		return 403, "forbidden", safeText(err, "forbidden"), true
	case errors.Is(err, ErrNotFound):
		return 404, "not_found", "not found", true
	case errors.Is(err, ErrConflict), errors.Is(err, ErrReferenced), errors.Is(err, ErrIdempotency):
		return 409, "conflict", safeText(err, "conflict"), true
	case errors.Is(err, ErrInvalid):
		return 400, "invalid", safeText(err, "invalid"), true
	default:
		return 0, "", "", false
	}
}

func safeText(err error, fallback string) string {
	msg := err.Error()
	if strings.Contains(msg, "SQLSTATE") || strings.Contains(msg, "ERROR:") {
		return fallback
	}
	for _, prefix := range []string{"conflict: ", "referenced: ", "idempotency conflict: ", "invalid: ", "forbidden: "} {
		if rest, ok := strings.CutPrefix(msg, prefix); ok && rest != "" {
			return rest
		}
	}
	return fallback
}

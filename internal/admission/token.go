// Package admission signs and checks admission tokens.
//
// A token is HMAC-SHA256 over a versioned payload. The proxy can verify the
// signature without asking Redis. Revocation and single use are separate
// checks: the signature does not prove the session is still admitted.
package admission

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	version   = 1
	skew      = 30 * time.Second
	keyBytes  = 32
	separator = "."
)

// ErrToken means the token is missing, malformed, expired, or signed by an unknown key.
var ErrToken = errors.New("admission token is invalid")

// ErrReplayed means a single-use token was presented again.
var ErrReplayed = errors.New("admission token was already used")

// Claims is the signed body of an admission token.
type Claims struct {
	Version  int    `json:"v"`
	ID       string `json:"jti"`
	Session  string `json:"sid"`
	Queue    string `json:"qid"`
	Host     string `json:"host"`
	Route    string `json:"route"`
	Match    string `json:"match"`
	Campaign string `json:"cmp,omitempty"`
	Issued   int64  `json:"iat"`
	Expires  int64  `json:"exp"`
}

// Keys verifies every configured key and signs with the first one.
type Keys struct {
	active  string
	secrets map[string][]byte
}

// ParseKeys reads kid:base64 pairs separated by commas.
// Each secret must decode to 32 bytes. The first pair is the signing key.
// An empty string is a key set that cannot sign.
func ParseKeys(raw string) (Keys, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Keys{secrets: map[string][]byte{}}, nil
	}
	keys := Keys{secrets: map[string][]byte{}}
	parts := strings.Split(raw, ",")
	for i, part := range parts {
		part = strings.TrimSpace(part)
		kid, secret, ok := strings.Cut(part, ":")
		if !ok || !validKeyID(kid) {
			return Keys{}, fmt.Errorf("SURGEFRONT_TOKEN_KEYS entry %d must be kid:base64", i+1)
		}
		if _, exists := keys.secrets[kid]; exists {
			return Keys{}, fmt.Errorf("SURGEFRONT_TOKEN_KEYS repeats %s", kid)
		}
		decoded, err := base64.StdEncoding.DecodeString(secret)
		if err != nil || len(decoded) != keyBytes {
			return Keys{}, fmt.Errorf("SURGEFRONT_TOKEN_KEYS %s must be 32 bytes of standard base64", kid)
		}
		keys.secrets[kid] = decoded
		if i == 0 {
			keys.active = kid
		}
	}
	return keys, nil
}

// CanSign reports whether a signing key is configured.
func (k Keys) CanSign() bool {
	return k.active != "" && len(k.secrets[k.active]) == keyBytes
}

// Sign returns a token for claims. It sets the version, id, and timestamps when empty.
func (k Keys) Sign(claims Claims, now time.Time, ttl time.Duration) (string, error) {
	secret := k.secrets[k.active]
	if len(secret) != keyBytes {
		return "", errors.New("no admission signing key")
	}
	if claims.ID == "" {
		id, err := newID()
		if err != nil {
			return "", err
		}
		claims.ID = id
	}
	claims.Version = version
	claims.Issued = now.Unix()
	claims.Expires = now.Add(ttl).Unix()
	return seal(k.active, secret, claims)
}

// Verify checks the signature and the lifetime. Host, route, and session checks
// belong to the caller.
func (k Keys) Verify(token string, now time.Time) (Claims, error) {
	kid, body, raw, sig, ok := splitToken(token)
	if !ok {
		return Claims{}, ErrToken
	}
	secret := k.secrets[kid]
	if len(secret) != keyBytes {
		return Claims{}, ErrToken
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(kid))
	_, _ = mac.Write([]byte(separator))
	_, _ = mac.Write([]byte(body))
	sum := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(sum, got) {
		return Claims{}, ErrToken
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return Claims{}, ErrToken
	}
	if claims.Version != version || claims.ID == "" || claims.Session == "" || claims.Queue == "" || claims.Host == "" || claims.Route == "" || claims.Match == "" {
		return Claims{}, ErrToken
	}
	issued := time.Unix(claims.Issued, 0)
	expires := time.Unix(claims.Expires, 0)
	if now.Add(skew).Before(issued) || !now.Before(expires.Add(skew)) {
		return Claims{}, ErrToken
	}
	return claims, nil
}

func seal(kid string, secret []byte, claims Claims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(kid))
	_, _ = mac.Write([]byte(separator))
	_, _ = mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return kid + separator + body + separator + sig, nil
}

func splitToken(token string) (kid, body string, raw []byte, sig string, ok bool) {
	kid, rest, ok := strings.Cut(token, separator)
	if !ok || !validKeyID(kid) {
		return "", "", nil, "", false
	}
	body, sig, ok = strings.Cut(rest, separator)
	if !ok || body == "" || sig == "" || strings.Contains(sig, separator) {
		return "", "", nil, "", false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return "", "", nil, "", false
	}
	return kid, body, decoded, sig, true
}

func validKeyID(kid string) bool {
	if len(kid) < 1 || len(kid) > 32 {
		return false
	}
	for i := 0; i < len(kid); i++ {
		c := kid[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

func newID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("token id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

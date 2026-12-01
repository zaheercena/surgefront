package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// APIKey is a stored credential. Secret is set only on the response that creates it.
type APIKey struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Prefix    string    `json:"prefix"`
	Scopes    []string  `json:"scopes"`
	Secret    string    `json:"secret,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func generateKey() (token, prefix string, hash []byte, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", nil, err
	}
	prefix = hex.EncodeToString(buf[:4])
	token = "sf_" + prefix + "_" + base64.RawURLEncoding.EncodeToString(buf[4:])
	sum := sha256.Sum256([]byte(token))
	return token, prefix, sum[:], nil
}

func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if len(token) < 16 || len(token) > 200 || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

func tokenPrefix(token string) (string, bool) {
	rest, ok := strings.CutPrefix(token, "sf_")
	if !ok {
		return "", false
	}
	prefix, _, ok := strings.Cut(rest, "_")
	if !ok || len(prefix) != 8 {
		return "", false
	}
	for _, c := range prefix {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return prefix, true
}

// Authenticate checks the Authorization header. A database error is returned as-is.
func (s *Service) Authenticate(ctx context.Context, header string) (Principal, error) {
	token, ok := bearerToken(header)
	if !ok {
		return Principal{}, ErrUnauthorized
	}
	prefix, ok := tokenPrefix(token)
	if !ok {
		return Principal{}, ErrUnauthorized
	}
	var id, org string
	var scopes []string
	var hash []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, organization_id, scopes, secret_hash
		FROM api_keys
		WHERE prefix = $1 AND revoked_at IS NULL
	`, prefix).Scan(&id, &org, &scopes, &hash)
	sum := sha256.Sum256([]byte(token))
	if errors.Is(err, pgx.ErrNoRows) {
		subtle.ConstantTimeCompare(sum[:], make([]byte, 32))
		return Principal{}, ErrUnauthorized
	}
	if err != nil {
		return Principal{}, err
	}
	if subtle.ConstantTimeCompare(sum[:], hash) != 1 {
		return Principal{}, ErrUnauthorized
	}
	set := make(map[string]bool, len(scopes))
	for _, scope := range scopes {
		set[scope] = true
	}
	return Principal{KeyID: id, OrgID: org, Scopes: set}, nil
}

// Describe returns the authenticated key. It does not return the secret.
func (s *Service) Describe(ctx context.Context, p Principal) (Result, error) {
	var name, prefix string
	var scopes []string
	err := s.pool.QueryRow(ctx, `
		SELECT name, prefix, scopes FROM api_keys
		WHERE id = $1 AND organization_id = $2 AND revoked_at IS NULL
	`, p.KeyID, p.OrgID).Scan(&name, &prefix, &scopes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, ErrUnauthorized
	}
	if err != nil {
		return Result{}, err
	}
	if scopes == nil {
		scopes = []string{}
	}
	sort.Strings(scopes)
	return Result{Status: 200, Body: map[string]any{
		"key_id":          p.KeyID,
		"organization_id": p.OrgID,
		"name":            name,
		"prefix":          prefix,
		"scopes":          scopes,
	}}, nil
}

// CreateOrganization inserts a tenant. The caller is the bootstrap CLI.
func CreateOrganization(ctx context.Context, pool *pgxpool.Pool, name, slug string) (string, error) {
	name = strings.TrimSpace(name)
	slug = strings.TrimSpace(slug)
	if len(name) < 1 || len(name) > 200 {
		return "", invalid("name must be 1-200 characters")
	}
	if !slugPattern.MatchString(slug) {
		return "", invalid("slug must be lowercase letters, digits, and hyphens")
	}
	var id string
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO organizations (name, slug) VALUES ($1, $2) RETURNING id
		`, name, slug).Scan(&id); err != nil {
			return err
		}
		return writeAudit(ctx, tx, id, "", "organization.create", "organization", id)
	})
	if err != nil {
		return "", mapWrite(err)
	}
	return id, nil
}

// IssueAPIKey creates a key for an organization slug and returns the secret once.
func IssueAPIKey(ctx context.Context, pool *pgxpool.Pool, orgSlug, name string, scopes []string) (APIKey, error) {
	name = strings.TrimSpace(name)
	if len(name) < 1 || len(name) > 200 {
		return APIKey{}, invalid("name must be 1-200 characters")
	}
	scopes, err := normalizeScopes(scopes)
	if err != nil {
		return APIKey{}, err
	}
	var key APIKey
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var org string
		if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE slug = $1`, orgSlug).Scan(&org); err != nil {
			return missing(err)
		}
		token, prefix, hash, err := generateKey()
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO api_keys (organization_id, name, prefix, secret_hash, scopes)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at
		`, org, name, prefix, hash, scopes).Scan(&key.ID, &key.CreatedAt); err != nil {
			return err
		}
		if err := writeAudit(ctx, tx, org, "", "api_key.create", "api_key", key.ID); err != nil {
			return err
		}
		key.Name = name
		key.Prefix = prefix
		key.Scopes = scopes
		key.Secret = token
		return nil
	})
	if err != nil {
		return APIKey{}, mapWrite(err)
	}
	return key, nil
}

func (s *Service) CreateAPIKey(ctx context.Context, p Principal, idem, hash string, body []byte) (Result, error) {
	var in struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) < 1 || len(in.Name) > 200 {
		return Result{}, invalid("name must be 1-200 characters")
	}
	scopes, err := normalizeScopes(in.Scopes)
	if err != nil {
		return Result{}, err
	}
	for _, scope := range scopes {
		if !p.Allows(scope) {
			return Result{}, fmt.Errorf("%w: cannot grant %s", ErrForbidden, scope)
		}
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		token, prefix, sum, err := generateKey()
		if err != nil {
			return 0, nil, err
		}
		var key APIKey
		if err := tx.QueryRow(ctx, `
			INSERT INTO api_keys (organization_id, name, prefix, secret_hash, scopes)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at
		`, p.OrgID, in.Name, prefix, sum, scopes).Scan(&key.ID, &key.CreatedAt); err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "api_key.create", "api_key", key.ID); err != nil {
			return 0, nil, err
		}
		key.Name = in.Name
		key.Prefix = prefix
		key.Scopes = scopes
		key.Secret = token
		return 201, key, nil
	})
}

func (s *Service) ListAPIKeys(ctx context.Context, p Principal, limit int, cursor string) (Result, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, prefix, scopes, created_at
		FROM api_keys
		WHERE organization_id = $1 AND revoked_at IS NULL
		  AND ($2::timestamptz IS NULL OR (created_at, id) < ($2, $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4
	`, p.OrgID, at, id, limit+1)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []APIKey{}
	for rows.Next() {
		var key APIKey
		if err := rows.Scan(&key.ID, &key.Name, &key.Prefix, &key.Scopes, &key.CreatedAt); err != nil {
			return Result{}, err
		}
		if key.Scopes == nil {
			key.Scopes = []string{}
		}
		items = append(items, key)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return trimPage(items, limit, func(key APIKey) time.Time { return key.CreatedAt }, func(key APIKey) string { return key.ID }), nil
}

func (s *Service) RevokeAPIKey(ctx context.Context, p Principal, id string) error {
	if !uuidPattern.MatchString(id) {
		return ErrNotFound
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE api_keys SET revoked_at = clock_timestamp()
			WHERE id = $1 AND organization_id = $2 AND revoked_at IS NULL
		`, id, p.OrgID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "api_key.revoke", "api_key", id)
	})
	return mapWrite(err)
}

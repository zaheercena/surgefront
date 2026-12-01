package control

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Member is a user attached to the authenticated organization.
// Roles are stored here. API authorization uses key scopes, not these roles.
type Member struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
}

var memberRoles = map[string]bool{
	"owner": true, "administrator": true, "operator": true, "viewer": true,
}

// ListMembers returns memberships for the organization. It does not return credentials.
func (s *Service) ListMembers(ctx context.Context, p Principal) (Result, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, u.id, u.email, u.display_name, m.role, m.created_at
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT 200
	`, p.OrgID)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []Member{}
	for rows.Next() {
		var item Member
		if err := rows.Scan(&item.ID, &item.UserID, &item.Email, &item.DisplayName, &item.Role, &item.CreatedAt); err != nil {
			return Result{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return Result{Status: 200, Body: map[string]any{"data": items}}, nil
}

// CreateMember attaches a person to the organization.
// An email that already exists is reused. A password is not stored.
func (s *Service) CreateMember(ctx context.Context, p Principal, idem, hash string, body []byte) (Result, error) {
	var in struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	email, name, role, err := memberFields(in.Email, in.DisplayName, in.Role)
	if err != nil {
		return Result{}, err
	}
	res, err := s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		var userID string
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = $1`, email).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx, `
				INSERT INTO users (email, display_name) VALUES ($1, $2) RETURNING id
			`, email, name).Scan(&userID); err != nil {
				return 0, nil, err
			}
		} else if err != nil {
			return 0, nil, err
		}
		item := Member{UserID: userID, Email: email, DisplayName: name, Role: role}
		err = tx.QueryRow(ctx, `
			INSERT INTO memberships (organization_id, user_id, role)
			VALUES ($1, $2, $3)
			RETURNING id, created_at
		`, p.OrgID, userID, role).Scan(&item.ID, &item.CreatedAt)
		if err != nil {
			return 0, nil, err
		}
		if err := tx.QueryRow(ctx, `SELECT display_name, email FROM users WHERE id = $1`, userID).Scan(&item.DisplayName, &item.Email); err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "member.create", "membership", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return res, nil
}

// UpdateMember changes the role of a membership in this organization.
func (s *Service) UpdateMember(ctx context.Context, p Principal, id string, body []byte) (Result, error) {
	if err := requireUUID(id); err != nil {
		return Result{}, ErrNotFound
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	role := strings.ToLower(strings.TrimSpace(in.Role))
	if !memberRoles[role] {
		return Result{}, invalid("role must be owner, administrator, operator, or viewer")
	}
	var item Member
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE memberships SET role = $3
			WHERE id = $1 AND organization_id = $2
			RETURNING id, user_id, role, created_at
		`, id, p.OrgID, role).Scan(&item.ID, &item.UserID, &item.Role, &item.CreatedAt)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT email, display_name FROM users WHERE id = $1`, item.UserID).Scan(&item.Email, &item.DisplayName); err != nil {
			return err
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "member.update", "membership", item.ID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return Result{Status: 200, Body: item}, nil
}

// DeleteMember removes the membership. The user row is kept.
func (s *Service) DeleteMember(ctx context.Context, p Principal, id string) error {
	if err := requireUUID(id); err != nil {
		return ErrNotFound
	}
	return mapWrite(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM memberships WHERE id = $1 AND organization_id = $2`, id, p.OrgID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "member.delete", "membership", id)
	}))
}

func memberFields(email, name, role string) (string, string, string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	role = strings.ToLower(strings.TrimSpace(role))
	if len(email) < 3 || len(email) > 320 || strings.ContainsAny(email, " \t") || strings.Count(email, "@") != 1 {
		return "", "", "", invalid("email is invalid")
	}
	local, domain, _ := strings.Cut(email, "@")
	if local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", "", "", invalid("email is invalid")
	}
	if len(name) < 1 || len(name) > 200 {
		return "", "", "", invalid("display_name must be 1-200 characters")
	}
	if !memberRoles[role] {
		return "", "", "", invalid("role must be owner, administrator, operator, or viewer")
	}
	return email, name, role, nil
}

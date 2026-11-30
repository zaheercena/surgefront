package control

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaheercena/surgefront/internal/proxy"
)

const policySelect = `id, name, description, action, enabled, active_from, active_until,
	discipline, capacity, admission_count, admission_window_ms, max_admitted,
	session_ttl_ms, admission_ttl_ms, token_ttl_ms, max_priority, priority,
	replay, overflow, on_error, created_at, updated_at`

func (s *Service) CreateUpstream(ctx context.Context, p Principal, idem, hash string, body []byte) (Result, error) {
	in, interval, err := normalizeUpstream(body)
	if err != nil {
		return Result{}, err
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		row := tx.QueryRow(ctx, `
			INSERT INTO upstreams (organization_id, name, url, health_path, health_interval_ms)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at, updated_at
		`, p.OrgID, in.Name, in.URL, nullString(in.HealthPath), interval)
		item := upstreamFrom(in, interval)
		if err := row.Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "upstream.create", "upstream", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
}

func (s *Service) ListUpstreams(ctx context.Context, p Principal, name string, limit int, cursor string) (Result, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, url, health_path, health_interval_ms, created_at, updated_at
		FROM upstreams
		WHERE organization_id = $1 AND ($2 = '' OR name = $2)
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $5
	`, p.OrgID, name, at, id, limit+1)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []Upstream{}
	for rows.Next() {
		item, err := scanUpstream(rows)
		if err != nil {
			return Result{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return trimPage(items, limit, func(u Upstream) time.Time { return u.CreatedAt }, func(u Upstream) string { return u.ID }), nil
}

func (s *Service) GetUpstream(ctx context.Context, p Principal, id string) (Upstream, error) {
	if err := requireUUID(id); err != nil {
		return Upstream{}, err
	}
	row := s.pool.QueryRow(ctx, `
		SELECT id, name, url, health_path, health_interval_ms, created_at, updated_at
		FROM upstreams WHERE id = $1 AND organization_id = $2
	`, id, p.OrgID)
	item, err := scanUpstream(row)
	return item, missing(err)
}

func (s *Service) UpdateUpstream(ctx context.Context, p Principal, id string, body []byte) (Result, error) {
	if err := requireUUID(id); err != nil {
		return Result{}, err
	}
	in, interval, err := normalizeUpstream(body)
	if err != nil {
		return Result{}, err
	}
	var item Upstream
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `
			UPDATE upstreams
			SET name = $3, url = $4, health_path = $5, health_interval_ms = $6
			WHERE id = $1 AND organization_id = $2
			RETURNING id, created_at, updated_at
		`, id, p.OrgID, in.Name, in.URL, nullString(in.HealthPath), interval)
		item = upstreamFrom(in, interval)
		if err := row.Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return missing(err)
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "upstream.update", "upstream", id)
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return Result{Status: 200, Body: item}, nil
}

func (s *Service) DeleteUpstream(ctx context.Context, p Principal, id string) error {
	return s.deleteRow(ctx, p, id, "upstream", `DELETE FROM upstreams WHERE id = $1 AND organization_id = $2`)
}

func (s *Service) CreatePolicy(ctx context.Context, p Principal, idem, hash string, body []byte) (Result, error) {
	in, err := normalizePolicy(body)
	if err != nil {
		return Result{}, err
	}
	if err := s.allowOpen(in); err != nil {
		return Result{}, err
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		item, err := insertPolicy(ctx, tx, p, in)
		if err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "policy.create", "policy", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
}

func (s *Service) ListPolicies(ctx context.Context, p Principal, name string, limit int, cursor string) (Result, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+policySelect+`
		FROM policies
		WHERE organization_id = $1 AND ($2 = '' OR name = $2)
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $5
	`, p.OrgID, name, at, id, limit+1)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []Policy{}
	for rows.Next() {
		item, err := scanPolicy(rows)
		if err != nil {
			return Result{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return trimPage(items, limit, func(item Policy) time.Time { return item.CreatedAt }, func(item Policy) string { return item.ID }), nil
}

func (s *Service) GetPolicy(ctx context.Context, p Principal, id string) (Policy, error) {
	if err := requireUUID(id); err != nil {
		return Policy{}, err
	}
	row := s.pool.QueryRow(ctx, `SELECT `+policySelect+` FROM policies WHERE id = $1 AND organization_id = $2`, id, p.OrgID)
	item, err := scanPolicy(row)
	return item, missing(err)
}

func (s *Service) UpdatePolicy(ctx context.Context, p Principal, id string, body []byte) (Result, error) {
	if err := requireUUID(id); err != nil {
		return Result{}, err
	}
	in, err := normalizePolicy(body)
	if err != nil {
		return Result{}, err
	}
	if err := s.allowOpen(in); err != nil {
		return Result{}, err
	}
	var item Policy
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		current, err := scanPolicy(tx.QueryRow(ctx, `SELECT `+policySelect+` FROM policies WHERE id = $1 AND organization_id = $2`, id, p.OrgID))
		if err != nil {
			return missing(err)
		}
		if current.Action != in.Action {
			return fmt.Errorf("%w: action cannot change", ErrConflict)
		}
		if current.Queue != nil && in.Queue != nil && (current.Queue.Discipline != in.Queue.Discipline || current.Queue.MaxPriority != in.Queue.MaxPriority) {
			return fmt.Errorf("%w: discipline and max_priority cannot change", ErrConflict)
		}
		item, err = updatePolicy(ctx, tx, p.OrgID, id, in)
		if err != nil {
			return err
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "policy.update", "policy", id)
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return Result{Status: 200, Body: item}, nil
}

func (s *Service) DeletePolicy(ctx context.Context, p Principal, id string) error {
	return s.deleteRow(ctx, p, id, "policy", `DELETE FROM policies WHERE id = $1 AND organization_id = $2`)
}

func (s *Service) CreateDomain(ctx context.Context, p Principal, idem, hash string, body []byte) (Result, error) {
	in, err := normalizeDomain(body)
	if err != nil {
		return Result{}, err
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		if err := ownUpstream(ctx, tx, p.OrgID, in.UpstreamID); err != nil {
			return 0, nil, err
		}
		if err := ownPolicyOptional(ctx, tx, p.OrgID, in.DefaultPolicyID); err != nil {
			return 0, nil, err
		}
		item := Domain{Host: in.Host, UpstreamID: in.UpstreamID, DefaultPolicyID: in.DefaultPolicyID, Enabled: in.Enabled}
		err := tx.QueryRow(ctx, `
			INSERT INTO domains (organization_id, host, upstream_id, default_policy_id, enabled)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at, updated_at
		`, p.OrgID, in.Host, in.UpstreamID, nullString(in.DefaultPolicyID), in.Enabled).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "domain.create", "domain", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
}

func (s *Service) ListDomains(ctx context.Context, p Principal, host string, limit int, cursor string) (Result, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, host, upstream_id, default_policy_id, enabled, created_at, updated_at
		FROM domains
		WHERE organization_id = $1 AND ($2 = '' OR host = $2)
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $5
	`, p.OrgID, host, at, id, limit+1)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []Domain{}
	for rows.Next() {
		item, err := scanDomain(rows)
		if err != nil {
			return Result{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return trimPage(items, limit, func(d Domain) time.Time { return d.CreatedAt }, func(d Domain) string { return d.ID }), nil
}

func (s *Service) GetDomain(ctx context.Context, p Principal, id string) (Domain, error) {
	if err := requireUUID(id); err != nil {
		return Domain{}, err
	}
	item, err := scanDomain(s.pool.QueryRow(ctx, `
		SELECT id, host, upstream_id, default_policy_id, enabled, created_at, updated_at
		FROM domains WHERE id = $1 AND organization_id = $2
	`, id, p.OrgID))
	return item, missing(err)
}

func (s *Service) UpdateDomain(ctx context.Context, p Principal, id string, body []byte) (Result, error) {
	if err := requireUUID(id); err != nil {
		return Result{}, err
	}
	in, err := normalizeDomain(body)
	if err != nil {
		return Result{}, err
	}
	var item Domain
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := ownUpstream(ctx, tx, p.OrgID, in.UpstreamID); err != nil {
			return err
		}
		if err := ownPolicyOptional(ctx, tx, p.OrgID, in.DefaultPolicyID); err != nil {
			return err
		}
		item = Domain{Host: in.Host, UpstreamID: in.UpstreamID, DefaultPolicyID: in.DefaultPolicyID, Enabled: in.Enabled}
		err := tx.QueryRow(ctx, `
			UPDATE domains
			SET host = $3, upstream_id = $4, default_policy_id = $5, enabled = $6
			WHERE id = $1 AND organization_id = $2
			RETURNING id, created_at, updated_at
		`, id, p.OrgID, in.Host, in.UpstreamID, nullString(in.DefaultPolicyID), in.Enabled).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return missing(err)
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "domain.update", "domain", id)
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return Result{Status: 200, Body: item}, nil
}

func (s *Service) DeleteDomain(ctx context.Context, p Principal, id string) error {
	return s.deleteRow(ctx, p, id, "domain", `DELETE FROM domains WHERE id = $1 AND organization_id = $2`)
}

func (s *Service) CreateRoute(ctx context.Context, p Principal, domainID, idem, hash string, body []byte) (Result, error) {
	if err := requireUUID(domainID); err != nil {
		return Result{}, err
	}
	in, err := normalizeRoute(body)
	if err != nil {
		return Result{}, err
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		if err := ownDomain(ctx, tx, p.OrgID, domainID); err != nil {
			return 0, nil, err
		}
		if err := ownPolicy(ctx, tx, p.OrgID, in.PolicyID); err != nil {
			return 0, nil, err
		}
		position := 0
		if in.Position != nil {
			position = *in.Position
		} else {
			if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM routes WHERE domain_id = $1`, domainID).Scan(&position); err != nil {
				return 0, nil, err
			}
		}
		item := routeFrom(in, position)
		err := tx.QueryRow(ctx, `
			INSERT INTO routes (domain_id, path, match_kind, methods, policy_id, stream, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING id, created_at, updated_at
		`, domainID, in.Path, in.Match, in.Methods, in.PolicyID, in.Stream, position).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "route.create", "route", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
}

func (s *Service) ListRoutes(ctx context.Context, p Principal, domainID string) (Result, error) {
	if err := requireUUID(domainID); err != nil {
		return Result{}, err
	}
	if err := ownDomain(ctx, s.pool, p.OrgID, domainID); err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, path, match_kind, methods, policy_id, stream, position, created_at, updated_at
		FROM routes WHERE domain_id = $1 ORDER BY position, id
	`, domainID)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []Route{}
	for rows.Next() {
		item, err := scanRoute(rows)
		if err != nil {
			return Result{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return Result{Status: 200, Body: pageBody{Data: items}}, nil
}

func (s *Service) UpdateRoute(ctx context.Context, p Principal, domainID, routeID string, body []byte) (Result, error) {
	if err := requireUUID(domainID); err != nil || requireUUID(routeID) != nil {
		if err != nil {
			return Result{}, err
		}
		return Result{}, requireUUID(routeID)
	}
	in, err := normalizeRoute(body)
	if err != nil {
		return Result{}, err
	}
	var item Route
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := ownDomain(ctx, tx, p.OrgID, domainID); err != nil {
			return err
		}
		if err := ownPolicy(ctx, tx, p.OrgID, in.PolicyID); err != nil {
			return err
		}
		var position int
		err := tx.QueryRow(ctx, `SELECT position FROM routes WHERE id = $1 AND domain_id = $2`, routeID, domainID).Scan(&position)
		if err != nil {
			return missing(err)
		}
		if in.Position != nil {
			position = *in.Position
		}
		item = routeFrom(in, position)
		err = tx.QueryRow(ctx, `
			UPDATE routes
			SET path = $3, match_kind = $4, methods = $5, policy_id = $6, stream = $7, position = $8
			WHERE id = $1 AND domain_id = $2
			RETURNING id, created_at, updated_at
		`, routeID, domainID, in.Path, in.Match, in.Methods, in.PolicyID, in.Stream, position).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return missing(err)
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "route.update", "route", routeID)
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return Result{Status: 200, Body: item}, nil
}

func (s *Service) DeleteRoute(ctx context.Context, p Principal, domainID, routeID string) error {
	if err := requireUUID(domainID); err != nil {
		return err
	}
	if err := requireUUID(routeID); err != nil {
		return err
	}
	return mapWrite(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := ownDomain(ctx, tx, p.OrgID, domainID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM routes WHERE id = $1 AND domain_id = $2`, routeID, domainID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "route.delete", "route", routeID)
	}))
}

func (s *Service) CreateCampaign(ctx context.Context, p Principal, idem, hash string, body []byte) (Result, error) {
	in, err := normalizeCampaign(body)
	if err != nil {
		return Result{}, err
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		item := Campaign{Name: in.Name, Description: in.Description, Status: "draft", StartsAt: in.StartsAt, EndsAt: in.EndsAt}
		err := tx.QueryRow(ctx, `
			INSERT INTO campaigns (organization_id, name, description, starts_at, ends_at)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at, updated_at
		`, p.OrgID, in.Name, in.Description, in.StartsAt, in.EndsAt).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "campaign.create", "campaign", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
}

func (s *Service) ListCampaigns(ctx context.Context, p Principal, status string, limit int, cursor string) (Result, error) {
	if status != "" && status != "draft" && status != "active" && status != "inactive" {
		return Result{}, invalid("status must be draft, active, or inactive")
	}
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, description, status, starts_at, ends_at, created_at, updated_at
		FROM campaigns
		WHERE organization_id = $1 AND ($2 = '' OR status = $2)
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $5
	`, p.OrgID, status, at, id, limit+1)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []Campaign{}
	for rows.Next() {
		item, err := scanCampaign(rows)
		if err != nil {
			return Result{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return trimPage(items, limit, func(c Campaign) time.Time { return c.CreatedAt }, func(c Campaign) string { return c.ID }), nil
}

func (s *Service) GetCampaign(ctx context.Context, p Principal, id string) (Campaign, error) {
	if err := requireUUID(id); err != nil {
		return Campaign{}, err
	}
	item, err := scanCampaign(s.pool.QueryRow(ctx, `
		SELECT id, name, description, status, starts_at, ends_at, created_at, updated_at
		FROM campaigns WHERE id = $1 AND organization_id = $2
	`, id, p.OrgID))
	if err != nil {
		return Campaign{}, missing(err)
	}
	item.Targets, err = s.listTargets(ctx, id)
	return item, err
}

func (s *Service) UpdateCampaign(ctx context.Context, p Principal, id string, body []byte) (Result, error) {
	if err := requireUUID(id); err != nil {
		return Result{}, err
	}
	in, err := normalizeCampaign(body)
	if err != nil {
		return Result{}, err
	}
	var item Campaign
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE campaigns
			SET name = $3, description = $4, starts_at = $5, ends_at = $6
			WHERE id = $1 AND organization_id = $2
			RETURNING id, name, description, status, starts_at, ends_at, created_at, updated_at
		`, id, p.OrgID, in.Name, in.Description, in.StartsAt, in.EndsAt).Scan(
			&item.ID, &item.Name, &item.Description, &item.Status, &item.StartsAt, &item.EndsAt, &item.CreatedAt, &item.UpdatedAt,
		)
		if err != nil {
			return missing(err)
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "campaign.update", "campaign", id)
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	item.Targets, err = s.listTargets(ctx, id)
	if err != nil {
		return Result{}, err
	}
	return Result{Status: 200, Body: item}, nil
}

func (s *Service) DeleteCampaign(ctx context.Context, p Principal, id string) error {
	if err := requireUUID(id); err != nil {
		return err
	}
	return mapWrite(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT status FROM campaigns WHERE id = $1 AND organization_id = $2`, id, p.OrgID).Scan(&status)
		if err != nil {
			return missing(err)
		}
		if status == "active" {
			return fmt.Errorf("%w: deactivate the campaign before deleting it", ErrConflict)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM campaigns WHERE id = $1 AND organization_id = $2`, id, p.OrgID); err != nil {
			return err
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "campaign.delete", "campaign", id)
	}))
}

func (s *Service) SetCampaignStatus(ctx context.Context, p Principal, id, status, idem, hash string) (Result, error) {
	if err := requireUUID(id); err != nil {
		return Result{}, err
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		item, err := scanCampaign(tx.QueryRow(ctx, `
			SELECT id, name, description, status, starts_at, ends_at, created_at, updated_at
			FROM campaigns WHERE id = $1 AND organization_id = $2
		`, id, p.OrgID))
		if err != nil {
			return 0, nil, missing(err)
		}
		action := "campaign.deactivate"
		switch status {
		case "active":
			action = "campaign.activate"
			if item.Status == "active" {
				return 200, item, nil
			}
			if item.EndsAt != nil && !time.Now().Before(*item.EndsAt) {
				return 0, nil, fmt.Errorf("%w: campaign schedule has ended", ErrConflict)
			}
		case "inactive":
			if item.Status == "inactive" {
				return 200, item, nil
			}
			if item.Status != "active" {
				return 0, nil, fmt.Errorf("%w: campaign is not active", ErrConflict)
			}
		default:
			return 0, nil, invalid("status is invalid")
		}
		err = tx.QueryRow(ctx, `
			UPDATE campaigns SET status = $3
			WHERE id = $1 AND organization_id = $2
			RETURNING id, name, description, status, starts_at, ends_at, created_at, updated_at
		`, id, p.OrgID, status).Scan(&item.ID, &item.Name, &item.Description, &item.Status, &item.StartsAt, &item.EndsAt, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return 0, nil, err
		}
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, action, "campaign", id); err != nil {
			return 0, nil, err
		}
		return 200, item, nil
	})
}

func (s *Service) CreateTarget(ctx context.Context, p Principal, campaignID, idem, hash string, body []byte) (Result, error) {
	if err := requireUUID(campaignID); err != nil {
		return Result{}, err
	}
	var in struct {
		PolicyID string `json:"policy_id"`
		DomainID string `json:"domain_id"`
		RouteID  string `json:"route_id"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	if err := requireUUID(in.PolicyID); err != nil || requireUUID(in.DomainID) != nil {
		return Result{}, invalid("policy_id and domain_id are required")
	}
	if in.RouteID != "" {
		if err := requireUUID(in.RouteID); err != nil {
			return Result{}, invalid("route_id is invalid")
		}
	}
	return s.once(ctx, p.OrgID, idem, hash, func(tx pgx.Tx) (int, any, error) {
		if err := ownCampaign(ctx, tx, p.OrgID, campaignID); err != nil {
			return 0, nil, err
		}
		if err := ownPolicy(ctx, tx, p.OrgID, in.PolicyID); err != nil {
			return 0, nil, err
		}
		if err := ownDomain(ctx, tx, p.OrgID, in.DomainID); err != nil {
			return 0, nil, err
		}
		if in.RouteID != "" {
			var n int
			err := tx.QueryRow(ctx, `SELECT 1 FROM routes WHERE id = $1 AND domain_id = $2`, in.RouteID, in.DomainID).Scan(&n)
			if err != nil {
				return 0, nil, missing(err)
			}
		}
		var item CampaignTarget
		err := tx.QueryRow(ctx, `
			INSERT INTO campaign_policies (campaign_id, policy_id, domain_id, route_id)
			VALUES ($1, $2, $3, $4)
			RETURNING id, created_at
		`, campaignID, in.PolicyID, in.DomainID, nullString(in.RouteID)).Scan(&item.ID, &item.CreatedAt)
		if err != nil {
			return 0, nil, err
		}
		item.PolicyID = in.PolicyID
		item.DomainID = in.DomainID
		item.RouteID = in.RouteID
		if err := writeAudit(ctx, tx, p.OrgID, p.KeyID, "campaign_policy.create", "campaign_policy", item.ID); err != nil {
			return 0, nil, err
		}
		return 201, item, nil
	})
}

func (s *Service) DeleteTarget(ctx context.Context, p Principal, campaignID, targetID string) error {
	if err := requireUUID(campaignID); err != nil || requireUUID(targetID) != nil {
		return ErrNotFound
	}
	return mapWrite(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := ownCampaign(ctx, tx, p.OrgID, campaignID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM campaign_policies WHERE id = $1 AND campaign_id = $2`, targetID, campaignID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, "campaign_policy.delete", "campaign_policy", targetID)
	}))
}

func (s *Service) ListAudit(ctx context.Context, p Principal, limit int, cursor string) (Result, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Result{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, actor_key_id, action, resource_type, resource_id, created_at
		FROM audit_logs
		WHERE organization_id = $1
		  AND ($2::timestamptz IS NULL OR (created_at, id) < ($2, $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4
	`, p.OrgID, at, id, limit+1)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	items := []AuditEvent{}
	for rows.Next() {
		var item AuditEvent
		var actor, resource *string
		if err := rows.Scan(&item.ID, &actor, &item.Action, &item.ResourceType, &resource, &item.CreatedAt); err != nil {
			return Result{}, err
		}
		if actor != nil {
			item.ActorKeyID = *actor
		}
		if resource != nil {
			item.ResourceID = *resource
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return trimPage(items, limit, func(e AuditEvent) time.Time { return e.CreatedAt }, func(e AuditEvent) string { return e.ID }), nil
}

func (s *Service) deleteRow(ctx context.Context, p Principal, id, kind, sql string) error {
	if err := requireUUID(id); err != nil {
		return err
	}
	return mapWrite(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, id, p.OrgID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return writeAudit(ctx, tx, p.OrgID, p.KeyID, kind+".delete", kind, id)
	}))
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func ownUpstream(ctx context.Context, q querier, org, id string) error {
	var n int
	err := q.QueryRow(ctx, `SELECT 1 FROM upstreams WHERE id = $1 AND organization_id = $2`, id, org).Scan(&n)
	return missing(err)
}

func ownPolicy(ctx context.Context, q querier, org, id string) error {
	var n int
	err := q.QueryRow(ctx, `SELECT 1 FROM policies WHERE id = $1 AND organization_id = $2`, id, org).Scan(&n)
	return missing(err)
}

func ownPolicyOptional(ctx context.Context, q querier, org, id string) error {
	if id == "" {
		return nil
	}
	return ownPolicy(ctx, q, org, id)
}

func ownDomain(ctx context.Context, q querier, org, id string) error {
	var n int
	err := q.QueryRow(ctx, `SELECT 1 FROM domains WHERE id = $1 AND organization_id = $2`, id, org).Scan(&n)
	return missing(err)
}

func ownCampaign(ctx context.Context, q querier, org, id string) error {
	var n int
	err := q.QueryRow(ctx, `SELECT 1 FROM campaigns WHERE id = $1 AND organization_id = $2`, id, org).Scan(&n)
	return missing(err)
}

func (s *Service) listTargets(ctx context.Context, campaignID string) ([]CampaignTarget, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, policy_id, domain_id, route_id, created_at
		FROM campaign_policies WHERE campaign_id = $1 ORDER BY created_at, id
	`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CampaignTarget{}
	for rows.Next() {
		var item CampaignTarget
		var route *string
		if err := rows.Scan(&item.ID, &item.PolicyID, &item.DomainID, &route, &item.CreatedAt); err != nil {
			return nil, err
		}
		if route != nil {
			item.RouteID = *route
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func insertPolicy(ctx context.Context, tx pgx.Tx, p Principal, in normalizedPolicy) (Policy, error) {
	item := policyFrom(in)
	err := tx.QueryRow(ctx, `
		INSERT INTO policies (
			organization_id, name, description, action, enabled, active_from, active_until,
			discipline, capacity, admission_count, admission_window_ms, max_admitted,
			session_ttl_ms, admission_ttl_ms, token_ttl_ms, max_priority, priority, replay, overflow, on_error
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12,
			$13, $14, $15, $16, $17, $18, $19, $20
		) RETURNING id, created_at, updated_at
	`, policyArgs(p.OrgID, in)...).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func updatePolicy(ctx context.Context, tx pgx.Tx, org, id string, in normalizedPolicy) (Policy, error) {
	item := policyFrom(in)
	args := policyArgs(org, in)
	args = append([]any{id}, args...)
	err := tx.QueryRow(ctx, `
		UPDATE policies SET
			name = $3, description = $4, action = $5, enabled = $6, active_from = $7, active_until = $8,
			discipline = $9, capacity = $10, admission_count = $11, admission_window_ms = $12, max_admitted = $13,
			session_ttl_ms = $14, admission_ttl_ms = $15, token_ttl_ms = $16, max_priority = $17, priority = $18,
			replay = $19, overflow = $20, on_error = $21
		WHERE id = $1 AND organization_id = $2
		RETURNING id, created_at, updated_at
	`, args...).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
	return item, missing(err)
}

func policyArgs(org string, in normalizedPolicy) []any {
	args := []any{org, in.Name, in.Description, in.Action, in.Enabled, in.ActiveFrom, in.ActiveUntil}
	if in.Queue == nil {
		for i := 0; i < 13; i++ {
			args = append(args, nil)
		}
		return args
	}
	q := in.Queue
	return append(args,
		q.Discipline, q.Capacity, q.AdmissionCount, in.window.Milliseconds(), q.MaxAdmitted,
		in.sessionTTL.Milliseconds(), in.admission.Milliseconds(), in.token.Milliseconds(),
		q.MaxPriority, q.Priority, q.Replay, q.Overflow, q.OnError,
	)
}

func policyFrom(in normalizedPolicy) Policy {
	item := Policy{
		Name: in.Name, Description: in.Description, Action: in.Action, Enabled: in.Enabled,
		ActiveFrom: in.ActiveFrom, ActiveUntil: in.ActiveUntil, Queue: in.Queue,
		window: in.window, sessionTTL: in.sessionTTL, admissionTTL: in.admission, tokenTTL: in.token,
	}
	return item
}

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	var discipline, replay, overflow, onError *string
	var capacity, admissionCount, maxAdmitted, maxPriority, priority *int
	var window, session, admission, token *int64
	err := row.Scan(
		&p.ID, &p.Name, &p.Description, &p.Action, &p.Enabled, &p.ActiveFrom, &p.ActiveUntil,
		&discipline, &capacity, &admissionCount, &window, &maxAdmitted, &session, &admission, &token,
		&maxPriority, &priority, &replay, &overflow, &onError, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil || discipline == nil {
		return p, err
	}
	p.window = time.Duration(*window) * time.Millisecond
	p.sessionTTL = time.Duration(*session) * time.Millisecond
	p.admissionTTL = time.Duration(*admission) * time.Millisecond
	p.tokenTTL = time.Duration(*token) * time.Millisecond
	p.Queue = &QueueView{
		Discipline: *discipline, Capacity: *capacity, AdmissionCount: *admissionCount,
		AdmissionWindow: p.window.String(), MaxAdmitted: *maxAdmitted,
		SessionTTL: p.sessionTTL.String(), AdmissionTTL: p.admissionTTL.String(), TokenTTL: p.tokenTTL.String(),
		MaxPriority: *maxPriority, Priority: *priority, Replay: *replay, Overflow: *overflow, OnError: *onError,
	}
	return p, nil
}

func scanUpstream(row pgx.Row) (Upstream, error) {
	var item Upstream
	var health *string
	var interval *int64
	err := row.Scan(&item.ID, &item.Name, &item.URL, &health, &interval, &item.CreatedAt, &item.UpdatedAt)
	if health != nil {
		item.HealthPath = *health
	}
	if interval != nil {
		item.HealthInterval = (time.Duration(*interval) * time.Millisecond).String()
	}
	return item, err
}

func scanDomain(row pgx.Row) (Domain, error) {
	var item Domain
	var policy *string
	err := row.Scan(&item.ID, &item.Host, &item.UpstreamID, &policy, &item.Enabled, &item.CreatedAt, &item.UpdatedAt)
	if policy != nil {
		item.DefaultPolicyID = *policy
	}
	return item, err
}

func scanRoute(row pgx.Row) (Route, error) {
	var item Route
	err := row.Scan(&item.ID, &item.Path, &item.Match, &item.Methods, &item.PolicyID, &item.Stream, &item.Position, &item.CreatedAt, &item.UpdatedAt)
	if item.Methods == nil {
		item.Methods = []string{}
	}
	return item, err
}

func scanCampaign(row pgx.Row) (Campaign, error) {
	var item Campaign
	err := row.Scan(&item.ID, &item.Name, &item.Description, &item.Status, &item.StartsAt, &item.EndsAt, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func upstreamFrom(in upstreamInput, interval *int64) Upstream {
	item := Upstream{Name: in.Name, URL: in.URL, HealthPath: in.HealthPath}
	if interval != nil {
		item.HealthInterval = (time.Duration(*interval) * time.Millisecond).String()
	}
	return item
}

type domainInput struct {
	Host            string
	UpstreamID      string
	DefaultPolicyID string
	Enabled         bool
}

func normalizeDomain(body []byte) (domainInput, error) {
	var raw struct {
		Host            string `json:"host"`
		UpstreamID      string `json:"upstream_id"`
		DefaultPolicyID string `json:"default_policy_id"`
		Enabled         *bool  `json:"enabled"`
	}
	if err := decodeJSON(body, &raw); err != nil {
		return domainInput{}, err
	}
	host, err := normalizeHost(raw.Host)
	if err != nil {
		return domainInput{}, err
	}
	if err := requireUUID(raw.UpstreamID); err != nil {
		return domainInput{}, invalid("upstream_id is invalid")
	}
	if raw.DefaultPolicyID != "" {
		if err := requireUUID(raw.DefaultPolicyID); err != nil {
			return domainInput{}, invalid("default_policy_id is invalid")
		}
	}
	enabled := true
	if raw.Enabled != nil {
		enabled = *raw.Enabled
	}
	return domainInput{Host: host, UpstreamID: raw.UpstreamID, DefaultPolicyID: raw.DefaultPolicyID, Enabled: enabled}, nil
}

type routeInput struct {
	Path     string
	Match    string
	Methods  []string
	PolicyID string
	Stream   bool
	Position *int
}

func normalizeRoute(body []byte) (routeInput, error) {
	var raw struct {
		Path     string   `json:"path"`
		Match    string   `json:"match"`
		Methods  []string `json:"methods"`
		PolicyID string   `json:"policy_id"`
		Stream   bool     `json:"stream"`
		Position *int     `json:"position"`
	}
	if err := decodeJSON(body, &raw); err != nil {
		return routeInput{}, err
	}
	path, err := normalizeRoutePath(raw.Path)
	if err != nil {
		return routeInput{}, err
	}
	match := strings.ToLower(strings.TrimSpace(raw.Match))
	if match == "" {
		match = "prefix"
	}
	if match != "exact" && match != "prefix" {
		return routeInput{}, invalid("match must be exact or prefix")
	}
	methods, err := normalizeMethods(raw.Methods)
	if err != nil {
		return routeInput{}, err
	}
	if err := requireUUID(raw.PolicyID); err != nil {
		return routeInput{}, invalid("policy_id is invalid")
	}
	if raw.Position != nil && (*raw.Position < 0 || *raw.Position > 1_000_000) {
		return routeInput{}, invalid("position must be between 0 and 1000000")
	}
	return routeInput{Path: path, Match: match, Methods: methods, PolicyID: raw.PolicyID, Stream: raw.Stream, Position: raw.Position}, nil
}

func normalizeRoutePath(raw string) (string, error) {
	path, err := proxy.CanonicalPath(raw)
	if err != nil {
		return "", invalid("path is invalid")
	}
	return path, nil
}

func normalizeMethods(in []string) ([]string, error) {
	if len(in) == 0 {
		return []string{}, nil
	}
	allowed := map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, method := range in {
		method = strings.ToUpper(strings.TrimSpace(method))
		if !allowed[method] || seen[method] {
			return nil, invalid("method is unknown or repeated")
		}
		seen[method] = true
		out = append(out, method)
	}
	sort.Strings(out)
	return out, nil
}

type campaignInput struct {
	Name        string
	Description string
	StartsAt    *time.Time
	EndsAt      *time.Time
}

func normalizeCampaign(body []byte) (campaignInput, error) {
	var raw struct {
		Name        string     `json:"name"`
		Description *string    `json:"description"`
		StartsAt    *time.Time `json:"starts_at"`
		EndsAt      *time.Time `json:"ends_at"`
	}
	if err := decodeJSON(body, &raw); err != nil {
		return campaignInput{}, err
	}
	out := campaignInput{Name: strings.TrimSpace(raw.Name), StartsAt: raw.StartsAt, EndsAt: raw.EndsAt}
	if err := validName(out.Name); err != nil {
		return campaignInput{}, err
	}
	if raw.Description != nil {
		out.Description = strings.TrimSpace(*raw.Description)
		if len(out.Description) > 2000 {
			return campaignInput{}, invalid("description must be at most 2000 characters")
		}
	}
	if out.StartsAt != nil && out.EndsAt != nil && !out.StartsAt.Before(*out.EndsAt) {
		return campaignInput{}, invalid("starts_at must be before ends_at")
	}
	return out, nil
}

func routeFrom(in routeInput, position int) Route {
	methods := in.Methods
	if methods == nil {
		methods = []string{}
	}
	return Route{Path: in.Path, Match: in.Match, Methods: methods, PolicyID: in.PolicyID, Stream: in.Stream, Position: position}
}

func requireUUID(id string) error {
	if !uuidPattern.MatchString(id) {
		return ErrNotFound
	}
	return nil
}

func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func (s *Service) allowOpen(in normalizedPolicy) error {
	if in.Queue != nil && in.Queue.OnError == "open" && !s.allowFailOpen {
		return invalid("on_error open requires SURGEFRONT_ALLOW_FAIL_OPEN=true")
	}
	return nil
}

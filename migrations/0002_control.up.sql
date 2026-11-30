-- Control plane: API keys, upstreams, domains, routes, policies, campaigns, and audit.
-- Queue sessions stay in Redis. This schema does not store session ids or token secrets.
-- An API key secret is stored only as a SHA-256 hash. Idempotency responses may
-- contain a newly issued secret or admission token for up to 24 hours.

CREATE TABLE api_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL,
    prefix text NOT NULL,
    secret_hash bytea NOT NULL,
    scopes text[] NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    CONSTRAINT api_keys_name_length CHECK (char_length(btrim(name)) BETWEEN 1 AND 200),
    CONSTRAINT api_keys_prefix_format CHECK (prefix ~ '^[0-9a-f]{8}$'),
    CONSTRAINT api_keys_secret_hash_length CHECK (octet_length(secret_hash) = 32),
    CONSTRAINT api_keys_scopes_present CHECK (cardinality(scopes) >= 1),
    CONSTRAINT api_keys_scopes_known CHECK (scopes <@ ARRAY['control:read', 'control:write', 'admission', 'keys:manage']::text[]),
    CONSTRAINT api_keys_prefix_unique UNIQUE (prefix),
    CONSTRAINT api_keys_org_name_unique UNIQUE (organization_id, name)
);

COMMENT ON TABLE api_keys IS 'Organization API credentials. secret_hash is SHA-256 of the full bearer token. The token is not recoverable.';

CREATE INDEX api_keys_organization_idx ON api_keys (organization_id, created_at DESC, id DESC);

CREATE TABLE upstreams (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL,
    url text NOT NULL,
    health_path text,
    health_interval_ms bigint,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT upstreams_name_format CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9-]{0,63}$'),
    CONSTRAINT upstreams_url_length CHECK (char_length(url) BETWEEN 8 AND 500),
    CONSTRAINT upstreams_health_path CHECK (health_path IS NULL OR (health_path LIKE '/%' AND char_length(health_path) <= 512)),
    CONSTRAINT upstreams_health_interval CHECK (
        (health_path IS NULL AND health_interval_ms IS NULL)
        OR (health_path IS NOT NULL AND health_interval_ms BETWEEN 1000 AND 60000)
    ),
    CONSTRAINT upstreams_org_name_unique UNIQUE (organization_id, name)
);

COMMENT ON TABLE upstreams IS 'Origin base URLs owned by one organization. The proxy still refuses a blocked address at dial time.';

CREATE INDEX upstreams_organization_idx ON upstreams (organization_id, created_at DESC, id DESC);

CREATE TRIGGER upstreams_set_updated_at
    BEFORE UPDATE ON upstreams
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE policies (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    action text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    active_from timestamptz,
    active_until timestamptz,
    discipline text,
    capacity integer,
    admission_count integer,
    admission_window_ms bigint,
    max_admitted integer,
    session_ttl_ms bigint,
    admission_ttl_ms bigint,
    token_ttl_ms bigint,
    max_priority integer,
    priority integer,
    replay text,
    overflow text,
    on_error text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT policies_name_format CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9-]{0,63}$'),
    CONSTRAINT policies_description_length CHECK (char_length(description) <= 2000),
    CONSTRAINT policies_action CHECK (action IN ('bypass', 'reject', 'queue')),
    CONSTRAINT policies_schedule CHECK (active_from IS NULL OR active_until IS NULL OR active_from < active_until),
    CONSTRAINT policies_org_name_unique UNIQUE (organization_id, name),
    CONSTRAINT policies_queue_shape CHECK (
        (
            action <> 'queue'
            AND discipline IS NULL
            AND capacity IS NULL
            AND admission_count IS NULL
            AND admission_window_ms IS NULL
            AND max_admitted IS NULL
            AND session_ttl_ms IS NULL
            AND admission_ttl_ms IS NULL
            AND token_ttl_ms IS NULL
            AND max_priority IS NULL
            AND priority IS NULL
            AND replay IS NULL
            AND overflow IS NULL
            AND on_error IS NULL
        )
        OR (
            action = 'queue'
            AND discipline IN ('fifo', 'priority')
            AND capacity BETWEEN 1 AND 1000000
            AND admission_count BETWEEN 1 AND 1000000
            AND admission_window_ms BETWEEN 1 AND 86400000
            AND max_admitted BETWEEN 1 AND 1000000
            AND session_ttl_ms BETWEEN 1000 AND 86400000
            AND admission_ttl_ms BETWEEN 1000 AND 86400000
            AND token_ttl_ms BETWEEN 1000 AND admission_ttl_ms
            AND overflow = 'reject'
            AND replay IN ('session', 'single_use')
            AND on_error IN ('closed', 'open')
            AND (
                (discipline = 'fifo' AND max_priority = 0 AND priority = 0)
                OR (discipline = 'priority' AND max_priority BETWEEN 1 AND 10000 AND priority BETWEEN 0 AND max_priority)
            )
        )
    )
);

COMMENT ON TABLE policies IS 'Bypass, reject, and queue rules. The policy id is the Redis queue id.';

CREATE INDEX policies_organization_idx ON policies (organization_id, created_at DESC, id DESC);

CREATE TRIGGER policies_set_updated_at
    BEFORE UPDATE ON policies
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE domains (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    host text NOT NULL,
    upstream_id uuid NOT NULL REFERENCES upstreams (id) ON DELETE RESTRICT,
    default_policy_id uuid REFERENCES policies (id) ON DELETE RESTRICT,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT domains_host_unique UNIQUE (host),
    CONSTRAINT domains_host_format CHECK (
        char_length(host) BETWEEN 1 AND 253
        AND host = lower(host)
        AND host !~ '[ /\\@*?%#:]'
        AND right(host, 1) <> '.'
    )
);

COMMENT ON TABLE domains IS 'One host belongs to one organization. Hosts are stored lowercase and without a port.';

CREATE INDEX domains_organization_idx ON domains (organization_id, created_at DESC, id DESC);

CREATE TRIGGER domains_set_updated_at
    BEFORE UPDATE ON domains
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE routes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain_id uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
    path text NOT NULL,
    match_kind text NOT NULL,
    methods text[] NOT NULL DEFAULT '{}',
    policy_id uuid NOT NULL REFERENCES policies (id) ON DELETE RESTRICT,
    stream boolean NOT NULL DEFAULT false,
    position integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT routes_match CHECK (match_kind IN ('exact', 'prefix')),
    CONSTRAINT routes_path CHECK (char_length(path) BETWEEN 1 AND 512 AND path LIKE '/%'),
    CONSTRAINT routes_position CHECK (position BETWEEN 0 AND 1000000),
    CONSTRAINT routes_methods CHECK (
        methods <@ ARRAY['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS']::text[]
    ),
    CONSTRAINT routes_identity_unique UNIQUE (domain_id, match_kind, path, methods)
);

COMMENT ON TABLE routes IS 'Path rules for one domain. Lower position wins a tie. methods empty matches every method.';

CREATE INDEX routes_domain_idx ON routes (domain_id, position, id);

CREATE TRIGGER routes_set_updated_at
    BEFORE UPDATE ON routes
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE campaigns (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'draft',
    starts_at timestamptz,
    ends_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT campaigns_name_format CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9-]{0,63}$'),
    CONSTRAINT campaigns_description_length CHECK (char_length(description) <= 2000),
    CONSTRAINT campaigns_status CHECK (status IN ('draft', 'active', 'inactive')),
    CONSTRAINT campaigns_schedule CHECK (starts_at IS NULL OR ends_at IS NULL OR starts_at < ends_at),
    CONSTRAINT campaigns_org_name_unique UNIQUE (organization_id, name)
);

COMMENT ON TABLE campaigns IS 'A scheduled override. status active is not enough: starts_at and ends_at still bound enforcement.';

CREATE INDEX campaigns_organization_idx ON campaigns (organization_id, created_at DESC, id DESC);

CREATE TRIGGER campaigns_set_updated_at
    BEFORE UPDATE ON campaigns
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE campaign_policies (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    campaign_id uuid NOT NULL REFERENCES campaigns (id) ON DELETE CASCADE,
    policy_id uuid NOT NULL REFERENCES policies (id) ON DELETE RESTRICT,
    domain_id uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
    route_id uuid REFERENCES routes (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

COMMENT ON TABLE campaign_policies IS 'Binds a campaign to a domain, or to one route on that domain when route_id is set.';

CREATE UNIQUE INDEX campaign_policies_route_unique
    ON campaign_policies (campaign_id, route_id)
    WHERE route_id IS NOT NULL;

CREATE UNIQUE INDEX campaign_policies_domain_unique
    ON campaign_policies (campaign_id, domain_id)
    WHERE route_id IS NULL;

CREATE INDEX campaign_policies_campaign_idx ON campaign_policies (campaign_id);

CREATE TABLE audit_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    actor_key_id uuid REFERENCES api_keys (id) ON DELETE SET NULL,
    action text NOT NULL,
    resource_type text NOT NULL,
    resource_id uuid,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT audit_logs_action_length CHECK (char_length(action) BETWEEN 1 AND 80),
    CONSTRAINT audit_logs_resource_length CHECK (char_length(resource_type) BETWEEN 1 AND 40)
);

COMMENT ON TABLE audit_logs IS 'Mutations of control-plane records. Admission decisions and session ids are not stored here.';

CREATE INDEX audit_logs_organization_idx ON audit_logs (organization_id, created_at DESC, id DESC);

CREATE TABLE idempotency_keys (
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    idempotency_key text NOT NULL,
    request_hash text NOT NULL,
    status_code integer NOT NULL,
    response jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (organization_id, idempotency_key),
    CONSTRAINT idempotency_keys_format CHECK (idempotency_key ~ '^[A-Za-z0-9_-]{8,128}$'),
    CONSTRAINT idempotency_keys_hash CHECK (request_hash ~ '^[0-9a-f]{64}$'),
    CONSTRAINT idempotency_keys_status CHECK (status_code = 0 OR status_code BETWEEN 100 AND 599)
);

COMMENT ON TABLE idempotency_keys IS 'Stores the response of one POST for 24 hours. The response can contain a new API key secret or an admission token.';

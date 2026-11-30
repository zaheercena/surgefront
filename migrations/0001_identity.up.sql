-- Identity and tenancy foundation.
-- Emails are stored in lowercase. Authentication credentials are intentionally
-- absent until the authentication design is implemented.
-- Roles are the fixed initial set: owner, administrator, operator, viewer.

CREATE OR REPLACE FUNCTION surgefront_set_updated_at()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at = clock_timestamp();
    RETURN NEW;
END;
$$;

COMMENT ON FUNCTION surgefront_set_updated_at() IS 'Sets updated_at from the statement clock so it changes inside a later transaction.';

CREATE TABLE organizations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    slug text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT organizations_name_length CHECK (char_length(btrim(name)) BETWEEN 1 AND 200),
    CONSTRAINT organizations_slug_format CHECK (slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$'),
    CONSTRAINT organizations_slug_length CHECK (char_length(slug) BETWEEN 1 AND 63),
    CONSTRAINT organizations_slug_unique UNIQUE (slug)
);

COMMENT ON TABLE organizations IS 'Tenant root. Later tenant-owned tables reference organizations(id).';

CREATE TRIGGER organizations_set_updated_at
    BEFORE UPDATE ON organizations
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL,
    display_name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT users_email_length CHECK (char_length(email) BETWEEN 3 AND 320),
    CONSTRAINT users_email_format CHECK (email ~ '^[^@[:space:]]+@[^@[:space:]]+\.[^@[:space:]]+$'),
    CONSTRAINT users_display_name_length CHECK (char_length(btrim(display_name)) BETWEEN 1 AND 200)
);

COMMENT ON TABLE users IS 'Human identity shared across organizations. Credential storage is deferred.';

CREATE UNIQUE INDEX users_email_unique ON users (lower(email));

CREATE OR REPLACE FUNCTION surgefront_normalize_user_email()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.email = lower(btrim(NEW.email));
    RETURN NEW;
END;
$$;

CREATE TRIGGER users_normalize_email
    BEFORE INSERT OR UPDATE OF email ON users
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_normalize_user_email();

CREATE TRIGGER users_set_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

CREATE TABLE memberships (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT memberships_role_valid CHECK (role IN ('owner', 'administrator', 'operator', 'viewer')),
    CONSTRAINT memberships_organization_user_unique UNIQUE (organization_id, user_id)
);

COMMENT ON TABLE memberships IS 'Grants one fixed role to a user inside an organization.';

CREATE INDEX memberships_user_id_idx ON memberships (user_id);

CREATE TRIGGER memberships_set_updated_at
    BEFORE UPDATE ON memberships
    FOR EACH ROW
    EXECUTE FUNCTION surgefront_set_updated_at();

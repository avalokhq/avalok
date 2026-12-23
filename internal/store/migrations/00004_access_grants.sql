-- +goose Up
-- Access by product labels (docs/design/access-model.md). Owner and viewer are per product,
-- granted by access_grants; the account type (users.role) only decides platform-wide rights.

-- Account types: admin | auditor | member | guest. Product Owners and Observers become members.
UPDATE users SET role = 'member' WHERE role NOT IN ('admin', 'auditor', 'guest');
ALTER TABLE users ALTER COLUMN role SET DEFAULT 'member';
-- Account expiry: after it passes the account is disabled (required for guests).
ALTER TABLE users ADD COLUMN expires_at timestamptz;
CREATE INDEX users_expires_idx ON users (expires_at) WHERE expires_at IS NOT NULL;

-- Team policies over source labels and the per-product people lists are replaced by grants.
DROP TABLE access_policies;
ALTER TABLE products DROP COLUMN owner_teams;
ALTER TABLE products DROP COLUMN owner_users;
ALTER TABLE products DROP COLUMN viewer_users;

CREATE TABLE access_grants (
    id          text PRIMARY KEY,
    level       text NOT NULL CHECK (level IN ('owner', 'viewer')),
    scope       text NOT NULL CHECK (scope IN ('selector', 'products', 'all')),
    -- scope = selector: a label selector over product labels.
    selector    jsonb,
    -- scope = products: picked products.
    product_ids text[] NOT NULL DEFAULT '{}',
    team_ids    text[] NOT NULL DEFAULT '{}',
    user_ids    text[] NOT NULL DEFAULT '{}',
    expires_at  timestamptz,
    -- bounded_by: set when an owner (not an admin) created the grant. It then only ever covers
    -- products that user owns at the time of each check.
    bounded_by  text NOT NULL DEFAULT '',
    note        text NOT NULL DEFAULT '',
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX access_grants_teams_idx ON access_grants USING gin (team_ids);
CREATE INDEX access_grants_users_idx ON access_grants USING gin (user_ids);
CREATE INDEX access_grants_products_idx ON access_grants USING gin (product_ids);

-- +goose Down
DROP TABLE access_grants;
ALTER TABLE products ADD COLUMN owner_teams text[] NOT NULL DEFAULT '{}';
ALTER TABLE products ADD COLUMN owner_users text[] NOT NULL DEFAULT '{}';
ALTER TABLE products ADD COLUMN viewer_users text[] NOT NULL DEFAULT '{}';
CREATE INDEX products_owners_idx ON products USING gin (owner_teams);
CREATE INDEX products_owner_users_idx ON products USING gin (owner_users);
CREATE INDEX products_viewer_users_idx ON products USING gin (viewer_users);
CREATE TABLE access_policies (
    id          text PRIMARY KEY,
    team_id     text NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    position    int NOT NULL DEFAULT 0,
    role        text NOT NULL,
    selector    jsonb NOT NULL DEFAULT '{}',
    description text NOT NULL DEFAULT '',
    product_id  text REFERENCES products (id) ON DELETE CASCADE
);
CREATE INDEX access_policies_team_idx ON access_policies (team_id);
CREATE INDEX access_policies_product_idx ON access_policies (product_id);
DROP INDEX IF EXISTS users_expires_idx;
ALTER TABLE users DROP COLUMN expires_at;
ALTER TABLE users ALTER COLUMN role SET DEFAULT 'observer';
UPDATE users SET role = 'observer' WHERE role IN ('member', 'guest');

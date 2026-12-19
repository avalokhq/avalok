-- +goose Up
-- Products: named containers of sources picked from anywhere. Membership is computed from
-- rules at query time, so a source can be in many products and new sources join on their own.
CREATE TABLE products (
    id           text PRIMARY KEY,
    name         text NOT NULL UNIQUE,
    display_name text NOT NULL DEFAULT '',
    description  text NOT NULL DEFAULT '',
    labels       jsonb NOT NULL DEFAULT '{}',
    owner_teams  text[] NOT NULL DEFAULT '{}',
    created_by   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX products_search_idx ON products USING gin ((lower(name) || ' ' || lower(display_name)) gin_trgm_ops);
CREATE INDEX products_owners_idx ON products USING gin (owner_teams);

-- A rule disappears with the thing it points at.
CREATE TABLE product_rules (
    id            text PRIMARY KEY,
    product_id    text NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    position      int NOT NULL DEFAULT 0,
    kind          text NOT NULL,
    connection_id text REFERENCES connections (id) ON DELETE CASCADE,
    agent_id      text REFERENCES agents (id) ON DELETE CASCADE,
    service_id    text REFERENCES services (id) ON DELETE CASCADE,
    source_id     text REFERENCES sources (id) ON DELETE CASCADE,
    namespace     text NOT NULL DEFAULT '',
    selector      jsonb,
    note          text NOT NULL DEFAULT ''
);
CREATE INDEX product_rules_product_idx ON product_rules (product_id, position);

-- A policy can grant a role on a product instead of a label selector. Deleting the product
-- deletes the policy (it never falls back to the empty selector, which would match everything).
ALTER TABLE access_policies ADD COLUMN product_id text REFERENCES products (id) ON DELETE CASCADE;
CREATE INDEX access_policies_product_idx ON access_policies (product_id);

-- Stable ID labels (and the namespace from config) on every source.
UPDATE sources s SET effective_labels = s.effective_labels || jsonb_strip_nulls(jsonb_build_object(
    'avalok.io/source-id', s.id,
    'avalok.io/connection-id', s.connection_id,
    'avalok.io/agent-id', s.agent_id,
    'avalok.io/service-id', s.service_id,
    'avalok.io/namespace', CASE WHEN s.kind = 'k8s-workload' THEN nullif(s.config ->> 'namespace', '') END));

-- +goose Down
DROP INDEX IF EXISTS access_policies_product_idx;
ALTER TABLE access_policies DROP COLUMN IF EXISTS product_id;
DROP TABLE product_rules;
DROP TABLE products;
UPDATE sources SET effective_labels = effective_labels - 'avalok.io/source-id' - 'avalok.io/connection-id' - 'avalok.io/agent-id' - 'avalok.io/service-id';

-- +goose Up
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE settings (
    key        text PRIMARY KEY,
    value      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id             text PRIMARY KEY,
    email          text NOT NULL,
    name           text NOT NULL DEFAULT '',
    provider       text NOT NULL,
    provider_kind  text NOT NULL,
    subject        text NOT NULL,
    groups         text[] NOT NULL DEFAULT '{}',
    is_admin       boolean NOT NULL DEFAULT false,
    -- admin_from_idp: admin was granted by admin_groups/admin_emails and is re-evaluated on login.
    admin_from_idp boolean NOT NULL DEFAULT false,
    disabled       boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_login_at  timestamptz,
    UNIQUE (provider, subject)
);
CREATE INDEX users_email_idx ON users (lower(email));
CREATE INDEX users_search_idx ON users USING gin ((lower(email) || ' ' || lower(name)) gin_trgm_ops);

CREATE TABLE local_credentials (
    user_id         text PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    username        text NOT NULL UNIQUE,
    password_hash   text NOT NULL,
    must_change     boolean NOT NULL DEFAULT false,
    failed_attempts int NOT NULL DEFAULT 0,
    locked_until    timestamptz,
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    id           text PRIMARY KEY,
    token_hash   text NOT NULL UNIQUE,
    user_id      text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    ip           text NOT NULL DEFAULT '',
    user_agent   text NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

CREATE TABLE api_tokens (
    id           text PRIMARY KEY,
    user_id      text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         text NOT NULL,
    prefix       text NOT NULL,
    hash         text NOT NULL UNIQUE,
    expires_at   timestamptz,
    last_used_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX api_tokens_user_idx ON api_tokens (user_id);

CREATE TABLE teams (
    id          text PRIMARY KEY,
    name        text NOT NULL UNIQUE,
    description text NOT NULL DEFAULT '',
    idp_groups  text[] NOT NULL DEFAULT '{}',
    members     text[] NOT NULL DEFAULT '{}',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX teams_groups_idx ON teams USING gin (idp_groups);
CREATE INDEX teams_members_idx ON teams USING gin (members);

CREATE TABLE access_policies (
    id          text PRIMARY KEY,
    team_id     text NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    position    int NOT NULL DEFAULT 0,
    role        text NOT NULL,
    selector    jsonb NOT NULL DEFAULT '{}',
    description text NOT NULL DEFAULT ''
);
CREATE INDEX access_policies_team_idx ON access_policies (team_id);

CREATE TABLE connections (
    id          text PRIMARY KEY,
    name        text NOT NULL UNIQUE,
    kind        text NOT NULL,
    description text NOT NULL DEFAULT '',
    config      jsonb NOT NULL DEFAULT '{}',
    secret      text NOT NULL DEFAULT '',
    secret_keys text[] NOT NULL DEFAULT '{}',
    labels      jsonb NOT NULL DEFAULT '{}',
    status      jsonb NOT NULL DEFAULT '{"health":"unknown"}',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE services (
    id           text PRIMARY KEY,
    name         text NOT NULL UNIQUE,
    display_name text NOT NULL DEFAULT '',
    description  text NOT NULL DEFAULT '',
    labels       jsonb NOT NULL DEFAULT '{}',
    origin       text NOT NULL DEFAULT 'manual',
    status       jsonb NOT NULL DEFAULT '{"health":"unknown"}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX services_search_idx ON services USING gin ((lower(name) || ' ' || lower(display_name)) gin_trgm_ops);
CREATE INDEX services_labels_idx ON services USING gin (labels jsonb_path_ops);
CREATE INDEX services_health_idx ON services ((status ->> 'health'));

CREATE TABLE agents (
    id           text PRIMARY KEY,
    name         text NOT NULL,
    mode         text NOT NULL DEFAULT 'vm',
    hostname     text NOT NULL DEFAULT '',
    os           text NOT NULL DEFAULT '',
    arch         text NOT NULL DEFAULT '',
    version      text NOT NULL DEFAULT '',
    labels       jsonb NOT NULL DEFAULT '{}',
    facts        jsonb NOT NULL DEFAULT '{}',
    allowed      text[] NOT NULL DEFAULT '{}',
    hub_id       text NOT NULL DEFAULT '',
    connected    boolean NOT NULL DEFAULT false,
    last_seen_at timestamptz,
    enrolled_at  timestamptz NOT NULL DEFAULT now(),
    revoked      boolean NOT NULL DEFAULT false,
    secret_hash  text NOT NULL,
    status       jsonb NOT NULL DEFAULT '{"health":"unknown"}'
);
CREATE INDEX agents_search_idx ON agents USING gin ((lower(name) || ' ' || lower(hostname)) gin_trgm_ops);

CREATE TABLE sources (
    id               text PRIMARY KEY,
    name             text NOT NULL,
    kind             text NOT NULL,
    service_id       text REFERENCES services (id) ON DELETE SET NULL,
    connection_id    text REFERENCES connections (id) ON DELETE RESTRICT,
    agent_id         text REFERENCES agents (id) ON DELETE CASCADE,
    config           jsonb NOT NULL DEFAULT '{}',
    labels           jsonb NOT NULL DEFAULT '{}',
    effective_labels jsonb NOT NULL DEFAULT '{}',
    origin           text NOT NULL DEFAULT 'manual',
    discovery_key    text,
    status           jsonb NOT NULL DEFAULT '{"health":"unknown"}',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((connection_id IS NULL) <> (agent_id IS NULL)),
    UNIQUE (connection_id, discovery_key),
    UNIQUE (agent_id, discovery_key)
);
CREATE INDEX sources_service_idx ON sources (service_id);
CREATE INDEX sources_connection_idx ON sources (connection_id);
CREATE INDEX sources_agent_idx ON sources (agent_id);
CREATE INDEX sources_labels_idx ON sources USING gin (effective_labels jsonb_path_ops);
CREATE INDEX sources_labels_keys_idx ON sources USING gin (effective_labels);
CREATE INDEX sources_search_idx ON sources USING gin (lower(name) gin_trgm_ops);

CREATE TABLE enrollment_tokens (
    id         text PRIMARY KEY,
    name       text NOT NULL,
    prefix     text NOT NULL,
    hash       text NOT NULL UNIQUE,
    labels     jsonb NOT NULL DEFAULT '{}',
    max_uses   int NOT NULL DEFAULT 0,
    uses       int NOT NULL DEFAULT 0,
    expires_at timestamptz,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE auth_providers (
    id           text PRIMARY KEY,
    kind         text NOT NULL,
    display_name text NOT NULL,
    enabled      boolean NOT NULL DEFAULT true,
    managed      boolean NOT NULL DEFAULT false,
    config       jsonb NOT NULL DEFAULT '{}',
    secret       text NOT NULL DEFAULT '',
    secret_keys  text[] NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Short-lived SSO login state, shared by all API replicas.
CREATE TABLE sso_states (
    state       text PRIMARY KEY,
    provider_id text NOT NULL,
    data        jsonb NOT NULL,
    expires_at  timestamptz NOT NULL
);

CREATE TABLE audit_events (
    id          bigserial PRIMARY KEY,
    at          timestamptz NOT NULL DEFAULT now(),
    actor_id    text NOT NULL DEFAULT '',
    actor_email text NOT NULL DEFAULT '',
    action      text NOT NULL,
    target_type text NOT NULL DEFAULT '',
    target_id   text NOT NULL DEFAULT '',
    target_name text NOT NULL DEFAULT '',
    ip          text NOT NULL DEFAULT '',
    outcome     text NOT NULL,
    details     jsonb
);
CREATE INDEX audit_at_idx ON audit_events (at DESC);
CREATE INDEX audit_actor_idx ON audit_events (actor_id, id DESC);
CREATE INDEX audit_action_idx ON audit_events (action text_pattern_ops, id DESC);
CREATE INDEX audit_target_idx ON audit_events (target_id, id DESC);

-- Live hubs. Ownership of upstream sources is rendezvous-hashed over fresh members.
CREATE TABLE hub_members (
    id           text PRIMARY KEY,
    addr         text NOT NULL,
    started_at   timestamptz NOT NULL DEFAULT now(),
    heartbeat_at timestamptz NOT NULL DEFAULT now(),
    stats        jsonb NOT NULL DEFAULT '{}'
);

-- +goose Down
DROP TABLE hub_members;
DROP TABLE audit_events;
DROP TABLE sso_states;
DROP TABLE auth_providers;
DROP TABLE enrollment_tokens;
DROP TABLE sources;
DROP TABLE agents;
DROP TABLE services;
DROP TABLE connections;
DROP TABLE access_policies;
DROP TABLE teams;
DROP TABLE api_tokens;
DROP TABLE sessions;
DROP TABLE local_credentials;
DROP TABLE users;
DROP TABLE settings;

-- +goose Up
-- Built-in global roles replace the admin flag: admin, auditor, product_owner, observer.
ALTER TABLE users ADD COLUMN role text NOT NULL DEFAULT 'observer';
-- role_from_idp: the role came from role_groups/admin_emails and is re-evaluated at each SSO login.
ALTER TABLE users ADD COLUMN role_from_idp boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN created_by text NOT NULL DEFAULT '';
UPDATE users SET role = 'admin', role_from_idp = admin_from_idp WHERE is_admin;
-- Observers are capped at viewer. Nobody should lose access on upgrade, so members (direct or
-- by IdP group) of a team that grants operator or editor, or that owns a product, become
-- Product Owners (capped at editor, and able to edit products their teams own).
UPDATE users u SET role = 'product_owner'
WHERE u.role = 'observer' AND EXISTS (
    SELECT 1 FROM teams t
    WHERE (u.id = ANY (t.members) OR t.idp_groups && u.groups)
      AND (EXISTS (SELECT 1 FROM access_policies ap WHERE ap.team_id = t.id AND ap.role IN ('operator', 'editor'))
        OR EXISTS (SELECT 1 FROM products p WHERE t.id = ANY (p.owner_teams))));

ALTER TABLE users DROP COLUMN is_admin;
ALTER TABLE users DROP COLUMN admin_from_idp;
CREATE INDEX users_role_idx ON users (role);

-- Sign-in identities. One user can sign in with a local password and with any number of SSO
-- providers; an SSO login whose email matches an existing user is linked to it.
CREATE TABLE user_identities (
    provider      text NOT NULL,
    subject       text NOT NULL,
    user_id       text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider_kind text NOT NULL,
    email         text NOT NULL DEFAULT '',
    linked_at     timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz,
    PRIMARY KEY (provider, subject)
);
CREATE INDEX user_identities_user_idx ON user_identities (user_id);
INSERT INTO user_identities (provider, subject, user_id, provider_kind, email, linked_at, last_login_at)
SELECT provider, subject, id, provider_kind, email, created_at, last_login_at FROM users WHERE provider_kind <> 'local';

-- Identity claims: an admin says "this user is <email> at <provider>". The next SSO sign-in
-- with that email links to the user (for when the IdP email differs from the Avalok one).
CREATE TABLE identity_claims (
    provider   text NOT NULL,
    email      text NOT NULL, -- lowercase
    user_id    text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, email)
);
CREATE INDEX identity_claims_user_idx ON identity_claims (user_id);

-- One-time tokens: invites, password resets and pending second-factor challenges.
CREATE TABLE user_tokens (
    id         text PRIMARY KEY,
    user_id    text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text NOT NULL,
    token_hash text NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_tokens_user_idx ON user_tokens (user_id, purpose);
CREATE INDEX user_tokens_expires_idx ON user_tokens (expires_at);

-- Authenticator-app (TOTP) second factor. secret is encrypted with the server key.
CREATE TABLE user_mfa (
    user_id    text PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret     text NOT NULL,
    enabled_at timestamptz,
    last_step  bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE user_recovery_codes (
    user_id   text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash text NOT NULL,
    used_at   timestamptz,
    PRIMARY KEY (user_id, code_hash)
);

-- Products can be assigned to people directly: owners (Product Owners) and viewers (Observers).
ALTER TABLE products ADD COLUMN owner_users text[] NOT NULL DEFAULT '{}';
ALTER TABLE products ADD COLUMN viewer_users text[] NOT NULL DEFAULT '{}';
CREATE INDEX products_owner_users_idx ON products USING gin (owner_users);
CREATE INDEX products_viewer_users_idx ON products USING gin (viewer_users);

-- +goose Down
DROP INDEX IF EXISTS products_viewer_users_idx;
DROP INDEX IF EXISTS products_owner_users_idx;
ALTER TABLE products DROP COLUMN viewer_users;
ALTER TABLE products DROP COLUMN owner_users;
DROP TABLE user_recovery_codes;
DROP TABLE user_mfa;
DROP TABLE user_tokens;
DROP TABLE identity_claims;
DROP TABLE user_identities;
ALTER TABLE users ADD COLUMN is_admin boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN admin_from_idp boolean NOT NULL DEFAULT false;
UPDATE users SET is_admin = (role = 'admin'), admin_from_idp = (role = 'admin' AND role_from_idp);
DROP INDEX IF EXISTS users_role_idx;
ALTER TABLE users DROP COLUMN created_by;
ALTER TABLE users DROP COLUMN role_from_idp;
ALTER TABLE users DROP COLUMN role;

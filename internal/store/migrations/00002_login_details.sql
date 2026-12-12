-- +goose Up
-- What the IdP sent at the last SSO sign-in (attributes/claims, groups, roles, warnings).
ALTER TABLE users ADD COLUMN last_login_details jsonb;

-- +goose Down
ALTER TABLE users DROP COLUMN last_login_details;

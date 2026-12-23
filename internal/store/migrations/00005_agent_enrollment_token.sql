-- +goose Up
-- The token each agent enrolled with, so a revoked agent can't enroll itself again with it.
ALTER TABLE agents ADD COLUMN enrollment_token_id text REFERENCES enrollment_tokens (id) ON DELETE SET NULL;
CREATE INDEX agents_enrollment_token_idx ON agents (enrollment_token_id) WHERE revoked;

-- +goose Down
DROP INDEX IF EXISTS agents_enrollment_token_idx;
ALTER TABLE agents DROP COLUMN enrollment_token_id;

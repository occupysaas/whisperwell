ALTER TABLE oidc_attempts ADD COLUMN started_at timestamptz NOT NULL DEFAULT clock_timestamp();

ALTER TABLE sessions ADD COLUMN subject text, ADD COLUMN sid text,
    ADD COLUMN started_at timestamptz;
ALTER TABLE api_tokens ADD COLUMN issuer text, ADD COLUMN subject text,
    ADD COLUMN sid text, ADD COLUMN started_at timestamptz;

CREATE INDEX sessions_provider ON sessions (issuer, subject) WHERE issuer IS NOT NULL;
CREATE INDEX api_tokens_provider ON api_tokens (issuer, subject) WHERE issuer IS NOT NULL;

-- Remember notes while a sign-in that began before one can still finish.
CREATE TABLE oidc_logouts (
    issuer text NOT NULL,
    note_hash bytea NOT NULL,
    subject text NOT NULL,
    sid text NOT NULL,
    cutoff timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (issuer, note_hash)
);
CREATE INDEX oidc_logouts_received ON oidc_logouts (received_at);

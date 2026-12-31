-- When the owner of a bot last heard that its webhook doesn't work.
CREATE TABLE bot_warnings (
    user_id   bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    warned_at timestamptz NOT NULL DEFAULT now()
);

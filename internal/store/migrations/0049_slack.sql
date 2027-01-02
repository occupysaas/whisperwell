-- Programs for Slack answer a message. If it's in general chat, its answers are in a topic of
-- their own: this one. It follows when the whole topic moves.
CREATE TABLE slack_threads (
    message_id bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    channel_id bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    topic      text NOT NULL CHECK (topic <> '' AND length(topic) <= 60)
);
CREATE UNIQUE INDEX slack_threads_topic ON slack_threads (channel_id, lower(topic));

-- A program for Slack asks for an address first, and sends the file there. The number of the
-- file is set aside for it. Each address works once, for an hour.
CREATE TABLE slack_uploads (
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    file_id    bigint NOT NULL UNIQUE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX slack_uploads_user ON slack_uploads (user_id);

-- The message that a scheduled one answers. Where that goes is settled when it is sent.
ALTER TABLE scheduled_messages ADD COLUMN answers bigint REFERENCES messages ON DELETE SET NULL;
CREATE INDEX scheduled_messages_answers ON scheduled_messages (answers) WHERE answers IS NOT NULL;

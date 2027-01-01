-- Programs for Slack answer a message. If it's in general chat, its answers are in a topic of
-- their own: this one. It follows when the whole topic moves.
CREATE TABLE slack_threads (
    message_id bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    channel_id bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    topic      text NOT NULL CHECK (topic <> '' AND length(topic) <= 60)
);
CREATE UNIQUE INDEX slack_threads_topic ON slack_threads (channel_id, lower(topic));

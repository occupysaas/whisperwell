-- The buttons and lists of a message from a program for Slack, and the texts between them, in
-- their order. Everything but the page of messages goes on reading the message's own text.
CREATE TABLE message_parts (
    message_id       bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    -- Not jsonb, which refuses some characters that programs can send.
    parts            json NOT NULL,
    blocks           json NOT NULL, -- as the program sent them: it gets them back with a click
    rendered_version integer NOT NULL
);

-- Questions to programs that have a connection, while someone waits for the answer. The
-- connection can be at another server than the one that asks.
CREATE TABLE slack_asks (
    ask_id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bot_id   bigint NOT NULL REFERENCES slack_apps ON DELETE CASCADE,
    body     json NOT NULL,
    made_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    taken    boolean NOT NULL DEFAULT false,
    answered boolean NOT NULL DEFAULT false,
    answer   json
);
CREATE INDEX slack_asks_waiting ON slack_asks (bot_id, ask_id) WHERE NOT taken;

-- Addresses where a program can answer a click, for a while and a few times.
CREATE TABLE slack_answers (
    answer_hash bytea PRIMARY KEY,
    bot_id      bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    message_id  bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    person      bigint NOT NULL REFERENCES users ON DELETE CASCADE, -- who clicked
    uses        integer NOT NULL DEFAULT 0,
    made_at     timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX slack_answers_old ON slack_answers (made_at);
CREATE INDEX slack_answers_message ON slack_answers (message_id);

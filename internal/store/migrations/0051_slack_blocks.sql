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

-- What a program gets with a click, to open one form with it.
CREATE TABLE slack_triggers (
    trigger_hash bytea PRIMARY KEY,
    bot_id       bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    person       bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    page         text NOT NULL, -- the window of the click
    view_id      bigint, -- if it was in a form
    made_at      timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX slack_triggers_old ON slack_triggers (made_at);

-- Forms that programs opened. Only the person who clicked sees them.
CREATE TABLE slack_views (
    view_id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bot_id           bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    person           bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    page             text NOT NULL,
    root_id          bigint, -- the first of a stack, and none for that one
    previous_id      bigint, -- the one below it
    external_id      text,
    hash             text NOT NULL, -- changes with each version
    view             json NOT NULL, -- as the program sent it
    parts            json NOT NULL,
    rendered_version integer NOT NULL,
    sent_at          timestamptz, -- while its program has it and hasn't answered
    made_at          timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX slack_views_old ON slack_views (made_at);
CREATE INDEX slack_views_root ON slack_views (root_id);
CREATE UNIQUE INDEX slack_views_external ON slack_views (bot_id, external_id);

-- Options that a program offered someone for a list, so that they can't choose others.
CREATE TABLE slack_offers (
    bot_id  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    person  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    source  text NOT NULL, -- the message or form with the list
    block   text NOT NULL,
    action  text NOT NULL,
    value   text NOT NULL,
    label   text NOT NULL,
    made_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (bot_id, person, source, block, action, value)
);
CREATE INDEX slack_offers_old ON slack_offers (made_at);

-- Messages for one person. They appear in the open windows and aren't kept.
CREATE TABLE slack_notes (
    note_id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bot_id          bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    person          bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id      bigint REFERENCES channels ON DELETE CASCADE,
    conversation_id bigint,
    topic           text,
    html            text NOT NULL,
    made_at         timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX slack_notes_old ON slack_notes (made_at);

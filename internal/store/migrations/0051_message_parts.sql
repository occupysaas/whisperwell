-- The buttons and lists of a message from a program for Slack, and the texts between them, in
-- their order. Everything but the page of messages goes on reading the message's own text.
CREATE TABLE message_parts (
    message_id       bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    -- Not jsonb, which refuses some characters that programs can send.
    parts            json NOT NULL,
    rendered_version integer NOT NULL
);

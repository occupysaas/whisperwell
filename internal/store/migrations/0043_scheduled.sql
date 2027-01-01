-- Messages that someone wants to send later. The row goes when the message is sent.
CREATE TABLE scheduled_messages (
    scheduled_id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id        bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id     bigint REFERENCES channels ON DELETE CASCADE,
    topic          text,
    people         bigint[], -- for a conversation: the others, or only the person themselves
    content        text NOT NULL,
    client         text NOT NULL,
    read_by_sender boolean NOT NULL,
    send_at        bigint NOT NULL, -- seconds, as programs give it
    failed         text, -- why it wasn't sent
    CHECK ((channel_id IS NULL) = (people IS NOT NULL) AND (channel_id IS NULL) = (topic IS NULL))
);
CREATE INDEX scheduled_messages_due ON scheduled_messages (send_at) WHERE failed IS NULL;
CREATE INDEX scheduled_messages_of ON scheduled_messages (user_id, send_at);
CREATE INDEX scheduled_messages_to ON scheduled_messages (channel_id);

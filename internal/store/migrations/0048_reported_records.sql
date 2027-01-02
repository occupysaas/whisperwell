-- Where a bot last wrote about something in another tool, such as an issue. The next message
-- goes to the topic where that one is now, also if people renamed it.
CREATE TABLE reported_records (
    bot_id     bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    record     text NOT NULL, -- SHA-256 of what the tool calls it
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    delivery   text NOT NULL, -- the tool's number for what it sent last, or empty
    PRIMARY KEY (bot_id, channel_id, record)
);
CREATE INDEX reported_records_message ON reported_records (message_id);
CREATE INDEX reported_records_channel ON reported_records (channel_id);

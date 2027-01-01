-- Messages that someone wants to be reminded of. The row goes when the reminder comes.
CREATE TABLE reminders (
    reminder_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    message_id  bigint NOT NULL, -- it comes all the same if the message is gone by then
    note        text NOT NULL,
    send_at     bigint NOT NULL -- seconds, as programs give it
);
CREATE INDEX reminders_due ON reminders (send_at);
CREATE INDEX reminders_of ON reminders (user_id, send_at);

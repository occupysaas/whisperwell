-- Adapted from Zulip: zerver/models/users.py and zerver/lib/email_mirror.py, commit
-- 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: only a hash of the token is kept, and it ends after 60 days.

-- Where an answer to an email goes. The message says which conversation, also after a move.
CREATE TABLE reply_addresses (
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    message_id bigint REFERENCES messages ON DELETE SET NULL,
    made       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reply_addresses_user ON reply_addresses (user_id);
CREATE INDEX reply_addresses_message ON reply_addresses (message_id);
CREATE INDEX reply_addresses_made ON reply_addresses (made);

-- Answers that are done, in case the mailbox shows one again.
CREATE TABLE answered_emails (
    email_hash bytea PRIMARY KEY,
    sent       boolean NOT NULL,
    done       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX answered_emails_done ON answered_emails (done);

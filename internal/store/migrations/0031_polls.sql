-- Adapted from Zulip: zerver/models/messages.py and zerver/actions/submessage.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: only polls, and only the last change of each thing in one.

-- A poll, and what people did with it. Programs replay the rows in their order.
CREATE TABLE submessages (
    submessage_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id    bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    sender_id     bigint NOT NULL REFERENCES users,
    kind          text NOT NULL CHECK (kind IN ('poll', 'question', 'new_option', 'vote')),
    -- The option that this adds, or that the vote is for. Empty for the others.
    key           text NOT NULL,
    content       text NOT NULL,
    UNIQUE (message_id, kind, key, sender_id)
);

-- Adapted from Zulip: zerver/models/attachments.py, zerver/lib/attachments.py and
-- zerver/actions/uploads.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: one function decides who may open a file. A missing file
-- and one the person may not open are the same answer, so nothing here says which.

-- The address of a file that was uploaded for messages. Files kept for something else
-- have none. It is unique so an address points at one file.
ALTER TABLE files ADD COLUMN path text;
CREATE UNIQUE INDEX files_path ON files (path) WHERE path IS NOT NULL;

-- Which messages carry which file. Deleting either side drops the link.
CREATE TABLE message_files (
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    file_id    bigint NOT NULL REFERENCES files ON DELETE CASCADE,
    PRIMARY KEY (message_id, file_id)
);
CREATE INDEX message_files_file ON message_files (file_id, message_id);

-- How many bytes all finished attachments have together. Adding them up each time
-- would be slow, and every upload with a quota needs the number.
CREATE TABLE file_space (used bigint NOT NULL, one boolean PRIMARY KEY DEFAULT true CHECK (one));
INSERT INTO file_space (used) VALUES (0);

CREATE FUNCTION count_file_space() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE file_space SET used = used - OLD.size;
    ELSE
        UPDATE file_space SET used = used + NEW.size;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER file_finished AFTER UPDATE OF created_at ON files FOR EACH ROW
    WHEN (NEW.path IS NOT NULL AND OLD.created_at IS NULL AND NEW.created_at IS NOT NULL) EXECUTE FUNCTION count_file_space();
CREATE TRIGGER file_deleted AFTER DELETE ON files FOR EACH ROW
    WHEN (OLD.path IS NOT NULL AND OLD.created_at IS NOT NULL) EXECUTE FUNCTION count_file_space();

-- A temporary address. Only the hash of the token is stored. GET does not delete it.
CREATE TABLE file_links (
    token_hash bytea NOT NULL PRIMARY KEY,
    file_id    bigint NOT NULL REFERENCES files ON DELETE CASCADE,
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE INDEX file_links_expires ON file_links (expires_at);

-- Whether this person may open this file right now: they uploaded it, or they may
-- read a message that has it. Every path that shows a file or ties one to a message
-- asks this, and no caller branches on why it said no.
CREATE FUNCTION may_open(person bigint, file bigint) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT FROM users u
        WHERE u.user_id = person AND u.active
          AND EXISTS (
            SELECT FROM files f
            WHERE f.id = file AND f.path IS NOT NULL AND f.created_at IS NOT NULL
              AND (
                f.uploaded_by = person
                OR EXISTS (
                    SELECT FROM message_files mine
                    WHERE mine.file_id = f.id
                      AND mine.message_id IN (
                          SELECT may_read(person, ARRAY(
                              SELECT linked.message_id FROM message_files linked WHERE linked.file_id = f.id
                          ))
                      )
                )
              )
          )
    )
$$;

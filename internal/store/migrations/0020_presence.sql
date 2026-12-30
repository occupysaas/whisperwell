-- Adapted from Zulip: zerver/actions/presence.py and zerver/models/presence.py, commit
-- 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: one organization, and no history after switching off.

CREATE TABLE presence_settings (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    disabled boolean NOT NULL DEFAULT false
);
INSERT INTO presence_settings DEFAULT VALUES;

CREATE SEQUENCE presence_numbers CACHE 1;
CREATE TABLE presence (
    user_id bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    last_active timestamptz,
    connected timestamptz NOT NULL,
    update_id bigint NOT NULL
);
CREATE INDEX presence_since ON presence (update_id);

CREATE FUNCTION forget_presence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'users' THEN
        DELETE FROM presence WHERE user_id = NEW.user_id;
    ELSE
        IF NEW.disabled THEN
            DELETE FROM presence;
        END IF;
        IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
            PERFORM append_audit('people', 'presence_settings', TG_OP,
                jsonb_build_object('id', 1, 'disabled', OLD.disabled),
                jsonb_build_object('id', 1, 'disabled', NEW.disabled), ARRAY[]::text[], NULL);
        END IF;
        PERFORM tell_everyone('realm', 'update', NULL, 'presence_disabled');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER forget_presence AFTER UPDATE OF active, settings, bot_type ON users
    FOR EACH ROW WHEN (NOT NEW.active OR NEW.bot_type IS NOT NULL OR NEW.settings->>'presence_enabled' = 'false')
    EXECUTE FUNCTION forget_presence();
CREATE TRIGGER change_presence AFTER UPDATE ON presence_settings
    FOR EACH ROW WHEN (OLD.disabled <> NEW.disabled) EXECUTE FUNCTION forget_presence();

-- True wakes the event service. NULL means the organization disabled presence.
CREATE FUNCTION report_presence(person bigint, busy boolean) RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE
    previous presence;
    stamp timestamptz := statement_timestamp();
    online boolean;
BEGIN
    -- Another window already reported. Even locking a user row writes to disk.
    IF EXISTS (SELECT FROM presence WHERE user_id = person
        AND connected >= stamp - interval '55 seconds'
        AND (NOT busy OR last_active >= stamp - interval '55 seconds')) THEN
        RETURN false;
    END IF;

    -- Reports can run together. Switching off waits for them and deletes their rows.
    LOCK TABLE presence_settings IN SHARE MODE;
    IF (SELECT disabled FROM presence_settings) THEN
        RETURN NULL;
    END IF;
    PERFORM FROM users WHERE user_id = person AND active AND bot_type IS NULL
        AND settings->>'presence_enabled' IS DISTINCT FROM 'false' FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RETURN false;
    END IF;

    SELECT * INTO previous FROM presence WHERE user_id = person;
    online := previous.user_id IS NULL OR (busy AND
        (previous.last_active IS NULL OR previous.last_active < stamp - interval '130 seconds'));
    IF busy AND (previous.last_active IS NULL OR previous.last_active < stamp - interval '55 seconds') THEN
        previous.last_active := stamp;
    ELSIF previous.connected >= stamp - interval '55 seconds' THEN
        RETURN false;
    END IF;

    IF online AND NOT EXISTS (SELECT FROM users WHERE active AND server_bot IS NULL OFFSET 100) THEN
        PERFORM tell_everyone('presence', 'update', person);
    ELSE
        online := false;
    END IF;

    -- A later number must never commit first. Keep this lock only for the write.
    PERFORM pg_advisory_xact_lock('presence_numbers'::regclass::bigint);
    INSERT INTO presence VALUES (person, previous.last_active, greatest(previous.connected, stamp), nextval('presence_numbers'))
        ON CONFLICT (user_id) DO UPDATE SET last_active = excluded.last_active,
            connected = excluded.connected, update_id = excluded.update_id;
    RETURN online;
END;
$$;

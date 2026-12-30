-- Adapted from Zulip: zerver/lib/message.py and zerver/actions/muted_users.py, commit
-- 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: sparse settings and reading ranges.

ALTER TABLE users ADD COLUMN settings jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN edited_settings text[] NOT NULL DEFAULT '{}';
CREATE TABLE user_defaults (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    settings jsonb NOT NULL DEFAULT '{}',
    email_visibility smallint NOT NULL DEFAULT 3 CHECK (email_visibility BETWEEN 1 AND 5)
);
INSERT INTO user_defaults DEFAULT VALUES;

CREATE FUNCTION copy_user_defaults() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT settings, email_visibility INTO NEW.settings, NEW.email_visibility FROM user_defaults;
    RETURN NEW;
END;
$$;
CREATE TRIGGER copy_user_defaults BEFORE INSERT ON users FOR EACH ROW
    WHEN (NEW.bot_type IS NULL) EXECUTE FUNCTION copy_user_defaults();

CREATE TABLE user_mutes (
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    muted bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    since timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id, muted),
    CHECK (user_id <> muted)
);
CREATE INDEX muted_sender ON user_mutes (muted, user_id);

-- A queue may read the message after an unmute. Keep its original flags.
ALTER TABLE messages ADD COLUMN muted_by bigint[];
CREATE FUNCTION muted_readers() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock_shared(hashtextextended('muting ' || NEW.sender_id, 0));
    SELECT array_agg(m.user_id ORDER BY m.user_id) INTO NEW.muted_by
    FROM user_mutes m JOIN users u ON u.user_id = m.user_id AND u.active WHERE m.muted = NEW.sender_id AND CASE WHEN NEW.channel_id IS NULL THEN
        EXISTS (SELECT FROM conversation_people p WHERE p.conversation_id = NEW.conversation_id AND p.user_id = m.user_id)
    ELSE EXISTS (SELECT FROM subscriptions s WHERE s.channel_id = NEW.channel_id AND s.user_id = m.user_id AND s.active) END;
    RETURN NEW;
END;
$$;
CREATE TRIGGER muted_readers BEFORE INSERT ON messages FOR EACH ROW EXECUTE FUNCTION muted_readers();

-- One message can be read for thousands of people at once. PostgreSQL has room for only
-- a few thousand advisory locks, so everyone has a row to lock here.
CREATE TABLE readers (user_id bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE);
INSERT INTO readers SELECT user_id FROM users;
CREATE FUNCTION add_reader() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO readers VALUES (NEW.user_id);
    RETURN NULL;
END;
$$;
CREATE TRIGGER add_reader AFTER INSERT ON users FOR EACH ROW EXECUTE FUNCTION add_reader();
CREATE OR REPLACE FUNCTION lock_reading(person bigint) RETURNS void LANGUAGE sql AS $$
    SELECT FROM readers WHERE user_id = person FOR UPDATE
$$;

-- Everyone who has a new message as read from the start. It's the newest of its place, so
-- it makes someone's last range longer, or begins one if there is something unread between.
DROP TRIGGER read_own_message ON messages;
CREATE OR REPLACE FUNCTION read_own_message() RETURNS trigger LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    people bigint[] := NEW.muted_by;
    at     bigint := coalesce(NEW.channel_id * 2, NEW.conversation_id * 2 + 1);
    before bigint;
BEGIN
    IF NEW.read_by_sender AND EXISTS (SELECT FROM places_of(NEW.sender_id) p WHERE p.place = at) THEN
        people := array_append(people, NEW.sender_id);
    END IF;
    -- In one order, also when two people mute each other.
    PERFORM FROM readers r WHERE r.user_id = ANY(people) ORDER BY r.user_id FOR UPDATE;
    IF NEW.channel_id IS NOT NULL THEN
        before := (SELECT max(m.message_id) FROM messages m WHERE m.channel_id = NEW.channel_id AND m.message_id < NEW.message_id);
    ELSE
        before := (SELECT max(m.message_id) FROM messages m WHERE m.conversation_id = NEW.conversation_id AND m.message_id < NEW.message_id);
    END IF;
    WITH ends AS MATERIALIZED (
        SELECT p.person, r.first, r.last, r.last >= coalesce(before, 0) IS TRUE AS longer
        FROM unnest(people) AS p(person) LEFT JOIN LATERAL (
            SELECT r.first, r.last FROM read_ranges r WHERE r.user_id = p.person AND r.place = at ORDER BY r.first DESC LIMIT 1) r ON true
        WHERE r.last IS NULL OR r.last < NEW.message_id
    ), extended AS (
        UPDATE read_ranges r SET last = NEW.message_id FROM ends e WHERE e.longer AND r.user_id = e.person AND r.place = at AND r.first = e.first
    )
    INSERT INTO read_ranges SELECT e.person, at, NEW.message_id, NEW.message_id FROM ends e WHERE NOT e.longer;
    RETURN NULL;
END;
$$;
CREATE TRIGGER read_own_message AFTER INSERT ON messages FOR EACH ROW
    WHEN (NEW.read_by_sender OR NEW.muted_by IS NOT NULL) EXECUTE FUNCTION read_own_message();

-- What someone hasn't read from a person whom they mute.
CREATE FUNCTION mark_sender_read(person bigint, sender bigint) RETURNS void LANGUAGE sql SET jit = off AS $$
    WITH gaps AS MATERIALIZED (SELECT * FROM unread_gaps(person))
    SELECT mark_read(person, ARRAY(
        SELECT m.message_id FROM gaps g JOIN messages m ON m.sender_id = sender AND m.channel_id = g.channel_id AND m.message_id > g.after AND m.message_id < g.before
        UNION ALL
        SELECT m.message_id FROM gaps g JOIN messages m ON m.sender_id = sender AND m.conversation_id = g.conversation_id AND m.message_id > g.after AND m.message_id < g.before
    ))
$$;

CREATE OR REPLACE FUNCTION follow_own_topic(message bigint) RETURNS smallint LANGUAGE plpgsql AS $$
DECLARE
    m       messages;
    current smallint;
    silent  boolean;
    new     smallint;
    follow  integer;
    unmute  integer;
BEGIN
    SELECT * INTO m FROM messages WHERE message_id = message;
    IF m.channel_id IS NULL OR EXISTS (SELECT FROM users u WHERE u.user_id = m.sender_id AND u.bot_type IS NOT NULL) THEN
        RETURN NULL;
    END IF;
    SELECT coalesce((settings->>'automatically_follow_topics_policy')::int, 3),
           coalesce((settings->>'automatically_unmute_topics_in_muted_streams_policy')::int, 2)
        INTO follow, unmute FROM users WHERE user_id = m.sender_id;
    current := (SELECT t.policy FROM user_topics t WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic));
    silent := EXISTS (SELECT FROM subscriptions s WHERE s.user_id = m.sender_id AND s.channel_id = m.channel_id AND s.active AND s.muted);
    IF current = 3 THEN
        RETURN NULL;
    END IF;
    -- Sending is also participation. Following wins over unmuting.
    IF follow IN (1, 2) THEN
        new := 3;
    ELSIF silent AND unmute IN (1, 2) AND current IS DISTINCT FROM 2 THEN
        new := 2;
    END IF;
    -- Older messages that the sender can't read don't count, because the answer would tell.
    IF current IS NULL AND (follow = 3 OR silent AND unmute = 3) AND NOT EXISTS (SELECT FROM messages o JOIN channels c USING (channel_id)
            WHERE o.channel_id = m.channel_id AND lower(o.topic) = lower(m.topic) AND o.message_id <> m.message_id
                AND (NOT c.private OR c.shared_history OR EXISTS (SELECT FROM channel_times t
                    WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND o.arrival > t.after AND o.arrival <= coalesce(t.until, 9223372036854775807)))) THEN
        IF follow = 3 THEN
            new := 3;
        ELSIF silent AND unmute = 3 AND new IS NULL THEN
            new := 2;
        END IF;
    END IF;
    IF new IS NOT NULL THEN
        -- What they set themselves at the same moment is what counts.
        PERFORM lock_topics(m.sender_id);
        IF current IS DISTINCT FROM (SELECT t.policy FROM user_topics t WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic)) THEN
            RETURN NULL;
        END IF;
        PERFORM set_topic(m.sender_id, m.channel_id, m.topic, new);
    END IF;
    RETURN new;
END;
$$;

-- People could already choose their language on the email page.
UPDATE users SET edited_settings = '{default_language}' WHERE language IS NOT NULL;
CREATE FUNCTION tell_language() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.actor', true), '') IS NULL AND NOT ('default_language' = ANY(NEW.edited_settings)) THEN
        NEW.edited_settings := array_append(NEW.edited_settings, 'default_language');
    END IF;
    IF coalesce(NEW.language, 'en') <> coalesce(OLD.language, 'en') THEN
        INSERT INTO events(kind, op, people, property, note)
        VALUES ('user_settings', 'update', ARRAY[NEW.user_id], 'default_language', to_json(coalesce(NEW.language, 'en'))::text);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER tell_language BEFORE UPDATE OF language ON users FOR EACH ROW
    WHEN (NEW.language IS DISTINCT FROM OLD.language) EXECUTE FUNCTION tell_language();

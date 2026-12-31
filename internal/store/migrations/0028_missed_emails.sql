-- Adapted from Zulip: zerver/lib/notification_data.py, zerver/worker/missedmessage_emails.py
-- and zerver/lib/email_notifications.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: the rules are one query, and they are asked when an email is
-- due, so that a setting, a permission or a message that changed meanwhile counts.

ALTER TABLE message_settings ADD COLUMN message_content_allowed_in_email_notifications boolean NOT NULL DEFAULT true;

-- Messages that nobody has looked at yet for emails. Sending only adds a number here.
CREATE TABLE new_messages (message_id bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE);
CREATE FUNCTION note_new_message() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO new_messages VALUES (NEW.message_id);
    RETURN NULL;
END;
$$;
CREATE TRIGGER note_new_message AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION note_new_message();

-- Who gets emails. The token turns them off without signing in.
CREATE TABLE email_people (
    user_id bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    token   text NOT NULL UNIQUE
);

-- What someone may have missed, until it's read or sent.
CREATE TABLE missed_messages (
    user_id    bigint NOT NULL REFERENCES email_people ON DELETE CASCADE,
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    since      timestamptz NOT NULL, -- when it was due first
    due        timestamptz NOT NULL,
    tries      smallint NOT NULL DEFAULT 0,
    taken      timestamptz, -- a server is sending it
    PRIMARY KEY (user_id, message_id)
);
CREATE INDEX missed_messages_due ON missed_messages (user_id, due) WHERE taken IS NULL;
CREATE INDEX missed_messages_taken ON missed_messages (taken) WHERE taken IS NOT NULL;
CREATE INDEX missed_messages_message ON missed_messages (message_id);

-- Notes pairs of a person and a message, for an email later.
CREATE FUNCTION note_missed_by(people bigint[], ids bigint[]) RETURNS void LANGUAGE plpgsql SET jit = off AS $$
BEGIN
    INSERT INTO email_people SELECT DISTINCT id, replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', '')
        FROM unnest(people) AS id ORDER BY 1 ON CONFLICT (user_id) DO NOTHING;
    -- What comes later goes with what waits already.
    INSERT INTO missed_messages (user_id, message_id, since, due)
        SELECT user_id, message_id, due, due FROM (SELECT f.user_id, f.message_id, coalesce((SELECT min(w.due) FROM missed_messages w WHERE w.user_id = f.user_id AND w.taken IS NULL AND w.tries = 0),
            now() + make_interval(secs => coalesce((u.settings->>'email_notifications_batching_period_seconds')::float, 120))) AS due
        FROM unnest(people, ids) AS f(user_id, message_id) JOIN users u USING (user_id)) w ORDER BY 1, 2
        ON CONFLICT DO NOTHING;
END;
$$;

-- Finds who a few new messages could concern, and says how many it looked at. What is
-- older than an hour comes from an import, or from a time without this job.
CREATE FUNCTION note_missed(most integer) RETURNS integer LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    looked bigint[];
    people bigint[];
    ids bigint[];
BEGIN
    -- The messages first, as when one is deleted, so that both can't wait for each other.
    ids := ARRAY(SELECT m.message_id FROM new_messages JOIN messages m USING (message_id) ORDER BY 1 LIMIT most FOR KEY SHARE OF m SKIP LOCKED);
    WITH next AS (SELECT message_id FROM new_messages WHERE message_id = ANY(ids) ORDER BY 1 FOR UPDATE SKIP LOCKED),
    gone AS (DELETE FROM new_messages n USING next WHERE n.message_id = next.message_id RETURNING n.message_id)
    SELECT coalesce(array_agg(message_id), '{}') INTO looked FROM gone;

    WITH m AS MATERIALIZED (
        SELECT * FROM messages WHERE message_id = ANY(looked) AND sent_at > now() - interval '1 hour'
    ), found AS (
        SELECT p.user_id, m.message_id FROM m JOIN conversation_people p USING (conversation_id)
        UNION
        SELECT f.user_id, f.message_id FROM m JOIN message_flags f USING (message_id)
            WHERE f.flags && '{mentioned,group_mentioned,stream_wildcard_mentioned,topic_wildcard_mentioned}'
        UNION
        SELECT t.user_id, m.message_id FROM m JOIN user_topics t ON t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic) WHERE t.policy = 3
        UNION
        SELECT s.user_id, m.message_id FROM m JOIN subscriptions s USING (channel_id) JOIN users u USING (user_id)
            WHERE s.active AND coalesce(s.email_notifications, u.settings->>'enable_stream_email_notifications' = 'true')
    )
    SELECT array_agg(f.user_id), array_agg(f.message_id) INTO people, ids
    FROM found f JOIN m USING (message_id) JOIN users u USING (user_id)
    WHERE u.active AND u.bot_type IS NULL AND u.server_bot IS NULL AND f.user_id <> m.sender_id;

    PERFORM note_missed_by(people, ids);
    RETURN cardinality(looked);
END;
$$;

-- Which of these messages someone wants an email about: unread, readable, and by their settings.
CREATE FUNCTION emails_wanted(person bigint, wanted bigint[]) RETURNS SETOF bigint LANGUAGE sql STABLE SET jit = off AS $$
    SELECT m.message_id
    FROM users u
    CROSS JOIN LATERAL (SELECT
        coalesce((u.settings->>'enable_offline_email_notifications')::boolean, true) AS direct,
        coalesce((u.settings->>'enable_followed_topic_email_notifications')::boolean, true) AS followed,
        coalesce((u.settings->>'enable_stream_email_notifications')::boolean, false) AS stream,
        coalesce((u.settings->>'wildcard_mentions_notify')::boolean, true) AS wildcards,
        coalesce((u.settings->>'enable_followed_topic_wildcard_mentions_notify')::boolean, true) AS followed_wildcards) s
    JOIN messages m ON m.message_id = ANY(wanted)
    LEFT JOIN subscriptions b ON b.user_id = u.user_id AND b.channel_id = m.channel_id AND b.active
    LEFT JOIN user_topics t ON t.user_id = u.user_id AND t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic)
    LEFT JOIN message_flags f ON f.user_id = u.user_id AND f.message_id = m.message_id
    CROSS JOIN LATERAL (SELECT
        coalesce(t.policy, 0) AS policy,
        coalesce(b.muted, false) AND t.policy IS NULL AS quiet,
        coalesce(f.flags && '{mentioned,group_mentioned}', false) AS named,
        coalesce(f.flags && '{stream_wildcard_mentioned,topic_wildcard_mentioned}', false) AS everyone) a
    WHERE u.user_id = person AND u.active AND u.bot_type IS NULL AND m.sender_id <> person AND NOT person = ANY(coalesce(m.muted_by, '{}'))
        AND CASE WHEN m.conversation_id IS NOT NULL THEN s.direct ELSE b.user_id IS NOT NULL AND (
            s.direct AND a.named
            OR a.policy = 3 AND (s.followed OR s.direct AND a.everyone AND s.followed_wildcards)
            OR a.policy <> 1 AND (
                s.direct AND a.everyone AND coalesce(b.wildcard_mentions_notify, NOT a.quiet AND s.wildcards)
                OR NOT a.quiet AND coalesce(b.email_notifications, s.stream))) END
        AND m.message_id IN (SELECT unread_among(person, wanted)) AND m.message_id IN (SELECT may_read(person, wanted))
$$;

-- Takes what is due for one person and that they still want. Someone who is there now isn't
-- disturbed, for an hour at most. NULL means that nobody has anything due.
CREATE FUNCTION take_missed(OUT person bigint, OUT ids bigint[]) LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    waiting bigint[];
BEGIN
    SELECT p.user_id INTO person FROM email_people p
        WHERE EXISTS (SELECT FROM missed_messages w WHERE w.user_id = p.user_id AND w.taken IS NULL AND w.due <= clock_timestamp())
        LIMIT 1 FOR NO KEY UPDATE SKIP LOCKED;
    IF person IS NULL THEN RETURN; END IF;
    -- Another server can add messages between these steps. They wait for the next time.
    waiting := ARRAY(SELECT message_id FROM missed_messages WHERE user_id = person AND taken IS NULL AND due <= clock_timestamp());
    IF EXISTS (SELECT FROM presence WHERE user_id = person AND last_active > clock_timestamp() - interval '140 seconds') THEN
        DELETE FROM missed_messages WHERE user_id = person AND message_id = ANY(waiting) AND since < clock_timestamp() - interval '1 hour';
        UPDATE missed_messages SET due = clock_timestamp() + interval '1 minute' WHERE user_id = person AND message_id = ANY(waiting);
        ids := '{}';
        RETURN;
    END IF;
    SELECT coalesce(array_agg(id ORDER BY id), '{}') INTO ids FROM emails_wanted(person, waiting) AS id;
    DELETE FROM missed_messages WHERE user_id = person AND message_id = ANY(waiting) AND NOT message_id = ANY(ids);
    UPDATE missed_messages SET taken = clock_timestamp() WHERE user_id = person AND message_id = ANY(ids);
END;
$$;

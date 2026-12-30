-- What a message says, and who may send one. 0008 decides who reads it.

ALTER TABLE messages
    ADD COLUMN topic   text CHECK (length(topic) <= 60),
    ADD COLUMN content text NOT NULL CHECK (length(content) <= 10000 AND content <> ''),
    ADD COLUMN client  text NOT NULL DEFAULT '' CHECK (length(client) <= 30), -- the program that sent it
    ADD CHECK ((topic IS NULL) = (channel_id IS NULL)),
    ALTER COLUMN sent_at DROP DEFAULT; -- number_message sets it

CREATE INDEX messages_topic ON messages (channel_id, lower(topic), message_id DESC) INCLUDE (arrival) WHERE channel_id IS NOT NULL;
CREATE INDEX messages_sender ON messages (sender_id, channel_id, message_id DESC) INCLUDE (arrival) WHERE channel_id IS NOT NULL;
CREATE INDEX messages_sender_direct ON messages (sender_id, conversation_id, message_id DESC) WHERE conversation_id IS NOT NULL;
-- Few messages are in these two. Without them, a list that finds little reads everything.
CREATE INDEX messages_resolved ON messages (channel_id, message_id DESC) INCLUDE (arrival) WHERE starts_with(topic, '✔ ');
CREATE INDEX messages_moved_topic ON messages (channel_id, lower(topic), message_id DESC) INCLUDE (arrival) WHERE arrival > message_id;
CREATE INDEX messages_sent ON messages (sent_at, message_id);

-- How many messages were sent to a channel on a day, in UTC.
CREATE TABLE channel_days (
    channel_id bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    day        date NOT NULL,
    messages   bigint NOT NULL,
    PRIMARY KEY (channel_id, day)
);

-- As before, and now messages of one channel or conversation are saved in the order of
-- their numbers: whoever has read up to one number has missed none before it. So
-- sending waits for sending in the same place, and only there. Whoever sends to several
-- places in one transaction goes through them in the order of their numbers, channels
-- first.
CREATE OR REPLACE FUNCTION number_message() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.message_id <> OLD.message_id OR NEW.conversation_id IS DISTINCT FROM OLD.conversation_id THEN
            RAISE 'a message keeps its number, and only moves between channels';
        ELSIF NEW.channel_id IS NOT DISTINCT FROM OLD.channel_id THEN
            NEW.arrival := OLD.arrival;
            RETURN NEW;
        END IF;
    END IF;
    PERFORM FROM channels WHERE channel_id IN (NEW.channel_id, CASE WHEN TG_OP = 'UPDATE' THEN OLD.channel_id END) ORDER BY channel_id FOR SHARE;
    PERFORM pg_advisory_xact_lock(hashtextextended(coalesce('messages of channel ' || NEW.channel_id, 'messages of conversation ' || NEW.conversation_id), 0));
    NEW.arrival := nextval('message_numbers');
    IF TG_OP = 'INSERT' THEN
        NEW.message_id := NEW.arrival;
        NEW.sent_at := coalesce(NEW.sent_at, clock_timestamp()); -- an import brings its own
        IF NEW.channel_id IS NOT NULL THEN
            INSERT INTO channel_days VALUES (NEW.channel_id, (NEW.sent_at AT TIME ZONE 'UTC')::date, 1)
            ON CONFLICT (channel_id, day) DO UPDATE SET messages = channel_days.messages + 1;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

-- What someone received, as readable: what came while they were in the channel, and
-- their conversations. It never has more than readable.
CREATE FUNCTION received(person bigint)
RETURNS TABLE (channel_id bigint, conversation_id bigint, after bigint, until bigint) LANGUAGE sql STABLE AS $$
    SELECT t.channel_id, NULL::bigint, t.after, t.until
    FROM channels_for(person) f JOIN channel_times t ON t.user_id = person AND t.channel_id = f.channel_id
    WHERE f.can_open
    UNION ALL
    SELECT NULL, p.conversation_id, 0, NULL FROM conversation_people p JOIN users u USING (user_id)
    WHERE p.user_id = person AND u.active
$$;

-- The newest message that someone received, if there is one.
CREATE FUNCTION newest_received(person bigint) RETURNS bigint LANGUAGE sql STABLE AS $$
    WITH mine AS MATERIALIZED (SELECT * FROM received(person))
    SELECT max(f.message_id) FROM mine r CROSS JOIN LATERAL (
        (SELECT m.message_id FROM messages m WHERE m.channel_id = r.channel_id AND m.message_id > r.after
            AND m.message_id <= coalesce(r.until, 9223372036854775807) AND m.arrival <= coalesce(r.until, 9223372036854775807) ORDER BY m.message_id DESC LIMIT 1)
        UNION ALL
        (SELECT m.message_id FROM messages m WHERE m.channel_id = r.channel_id AND m.arrival > m.message_id AND m.message_id <= r.after
            AND m.arrival > r.after AND m.arrival <= coalesce(r.until, 9223372036854775807) ORDER BY m.message_id DESC LIMIT 1)
        UNION ALL
        (SELECT m.message_id FROM messages m WHERE m.conversation_id = r.conversation_id ORDER BY m.message_id DESC LIMIT 1)
    ) f
$$;

-- The oldest message that someone may read in each of their channels.
CREATE FUNCTION first_messages(person bigint) RETURNS TABLE (channel_id bigint, message_id bigint) LANGUAGE sql STABLE AS $$
    WITH mine AS MATERIALIZED (SELECT * FROM readable(person) r WHERE r.channel_id IS NOT NULL)
    SELECT r.channel_id, min(f.message_id) FROM mine r CROSS JOIN LATERAL (
        (SELECT m.message_id FROM messages m WHERE m.channel_id = r.channel_id AND m.message_id > r.after
            AND m.message_id <= coalesce(r.until, 9223372036854775807) AND m.arrival <= coalesce(r.until, 9223372036854775807) ORDER BY m.message_id LIMIT 1)
        UNION ALL
        (SELECT m.message_id FROM messages m WHERE m.channel_id = r.channel_id AND m.arrival > m.message_id AND m.message_id <= r.after
            AND m.arrival > r.after AND m.arrival <= coalesce(r.until, 9223372036854775807) ORDER BY m.message_id LIMIT 1)
    ) f GROUP BY r.channel_id
$$;

-- Two more permissions. Guests can have them, as in Zulip.
ALTER TABLE permissions
    ADD COLUMN direct_message_permission_group bigint REFERENCES groups,
    ADD COLUMN direct_message_initiator_group  bigint REFERENCES groups;
UPDATE permissions SET direct_message_permission_group = system_group('role:everyone'), direct_message_initiator_group = system_group('role:everyone');
ALTER TABLE permissions
    ALTER COLUMN direct_message_permission_group SET NOT NULL,
    ALTER COLUMN direct_message_initiator_group SET NOT NULL;
CREATE OR REPLACE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted IN ('can_set_topics_policy_group', 'direct_message_permission_group', 'direct_message_initiator_group'))
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

-- Why someone may not send to a channel and topic, or null if they may. The caller
-- locks the channel for sharing first, in a statement of its own.
CREATE FUNCTION why_not_send(person bigint, place bigint, wanted text) RETURNS text LANGUAGE sql STABLE AS $$
    WITH me AS (
        SELECT u.user_id, u.role, o.user_id AS owner FROM users u
        LEFT JOIN users o ON o.user_id = u.bot_owner_id AND u.bot_type IS NOT NULL AND o.active
        WHERE u.user_id = person AND u.active
    ), at AS (
        SELECT c.*, me.*, f.channel_id IS NOT NULL AS known, coalesce(f.can_open, false) AS can_open,
            coalesce(f.subscribed, false) OR EXISTS (SELECT FROM subscriptions s WHERE s.channel_id = place AND s.user_id = me.owner AND s.active) AS inside
        FROM me CROSS JOIN channels c LEFT JOIN channels_for(person) f ON f.channel_id = c.channel_id
        WHERE c.channel_id = place
    )
    SELECT coalesce((SELECT CASE
        WHEN NOT known AND NOT inside THEN 'unknown'
        WHEN NOT (is_in_group(person, can_send_message_group) OR owner IS NOT NULL AND is_in_group(owner, can_send_message_group)) THEN 'post'
        WHEN archived THEN 'channel'
        WHEN NOT (inside OR role <> 600 AND (NOT private OR shared_history AND can_open)) THEN 'channel'
        WHEN NOT (is_in_group(person, can_create_topic_group) OR owner IS NOT NULL AND is_in_group(owner, can_create_topic_group))
            AND NOT EXISTS (SELECT FROM readable(person) r JOIN messages m ON m.channel_id = r.channel_id
                WHERE r.channel_id = place AND m.channel_id = place AND lower(m.topic) = lower(wanted) AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until)) THEN 'topic'
        WHEN topics_policy = 'disable_empty_topic' AND wanted = '' THEN 'no empty topic'
        WHEN topics_policy = 'empty_topic_only' AND wanted <> '' THEN 'only empty topic'
        ELSE '' END FROM at), 'unknown')
$$;

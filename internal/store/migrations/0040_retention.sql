-- For how many days messages are kept. NULL is forever for the organization, and what the
-- organization has for a channel, where -1 is forever.
ALTER TABLE message_settings ADD COLUMN message_retention_days integer CHECK (message_retention_days > 0);
ALTER TABLE channels ADD COLUMN message_retention_days integer CHECK (message_retention_days > 0 OR message_retention_days = -1);

CREATE INDEX messages_direct ON messages (message_id) WHERE conversation_id IS NOT NULL;

-- What counts in each channel, and without a channel for direct messages. Deleting can't be
-- undone, so a rule that deletes more than the one before starts a day later.
CREATE TABLE retention (
    channel_id bigint REFERENCES channels ON DELETE CASCADE,
    days       integer,              -- NULL is forever, here and in before
    before     integer,              -- what counts until it starts
    starts_at  timestamptz NOT NULL,
    UNIQUE NULLS NOT DISTINCT (channel_id)
);

-- settle_retention follows the settings. Until the transaction ends, nothing else changes
-- the rules or deletes by them. The time is that of the clock here and in delete_old, because
-- the transaction can have waited for that since it began.
CREATE FUNCTION settle_retention() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('retention', 0));
    INSERT INTO retention (channel_id, days, before, starts_at)
    SELECT channel_id, days, counts, clock_timestamp() + CASE WHEN days < coalesce(counts, 2147483647) THEN interval '24 hours' ELSE interval '0' END
    FROM (
        SELECT p.channel_id, p.days, r.days AS was, CASE WHEN r.starts_at <= clock_timestamp() THEN r.days ELSE r.before END AS counts
        FROM (
            SELECT NULL::bigint AS channel_id, message_retention_days AS days FROM message_settings
            UNION ALL
            SELECT c.channel_id, nullif(coalesce(c.message_retention_days, s.message_retention_days), -1) FROM channels c, message_settings s
        ) p LEFT JOIN retention r ON r.channel_id IS NOT DISTINCT FROM p.channel_id
    ) rules
    WHERE days IS DISTINCT FROM was
    ON CONFLICT (channel_id) DO UPDATE SET days = excluded.days, before = excluded.before, starts_at = excluded.starts_at;
END;
$$;

-- expired_before is up to when messages are too old for a rule, and NULL for one that keeps
-- them forever. There are no dates before that limit.
CREATE FUNCTION expired_before(days integer) RETURNS timestamptz LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN days IS NOT NULL THEN now() - make_interval(days => least(days, 2000000)) END
$$;

-- delete_old deletes the oldest messages in a channel, or the oldest direct ones, if they
-- are too old by a rule that is settled. It returns how many. Programs hear of it as if someone had deleted them.
CREATE FUNCTION delete_old(place bigint, most integer) RETURNS integer LANGUAGE plpgsql AS $$
DECLARE
    until timestamptz;
    newest bigint;
    gone bigint[];
    held bigint[];
    readers bigint[];
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('retention', 0));
    SELECT expired_before(CASE WHEN r.starts_at <= clock_timestamp() THEN r.days ELSE r.before END) INTO until
        FROM retention r WHERE r.channel_id IS NOT DISTINCT FROM place;
    -- Numbers follow the time, so this keeps the search below short.
    SELECT m.message_id INTO newest FROM messages m WHERE m.sent_at < until ORDER BY m.sent_at DESC, m.message_id DESC LIMIT 1;
    IF newest IS NULL THEN
        RETURN 0;
    END IF;
    -- One that is being changed waits for the next time.
    IF place IS NULL THEN
        gone := ARRAY(SELECT m.message_id FROM messages m WHERE m.conversation_id IS NOT NULL AND m.message_id <= newest AND m.sent_at < until
            ORDER BY m.message_id LIMIT most FOR UPDATE SKIP LOCKED);
    ELSE
        gone := ARRAY(SELECT m.message_id FROM messages m WHERE m.channel_id = place AND m.message_id <= newest AND m.sent_at < until
            ORDER BY m.message_id LIMIT most FOR UPDATE SKIP LOCKED);
    END IF;
    IF gone = '{}' THEN
        RETURN 0;
    END IF;

    -- Mostly, everyone who reads one of them reads all.
    WITH old AS MATERIALIZED (
        SELECT m.message_id, m.topic, m.conversation_id, CASE WHEN place IS NULL THEN m.conversation_id
            WHEN (SELECT NOT c.private OR c.shared_history FROM channels c WHERE c.channel_id = place) THEN 0 ELSE m.message_id END AS part
        FROM messages m WHERE m.message_id = ANY (gone)
    ), heard AS MATERIALIZED (
        SELECT p.part, ARRAY(SELECT a FROM audience(p.one) a ORDER BY a) AS people FROM (SELECT part, min(message_id) AS one FROM old GROUP BY part) p
    ), told AS (
        -- The place comes first in about, and then all numbers.
        INSERT INTO events (kind, op, object_id, about, note, people)
        SELECT 'delete_message', 'old', min(o.message_id), coalesce(place, 0) || array_agg(o.message_id ORDER BY o.message_id), o.topic, h.people
        FROM old o JOIN heard h USING (part) WHERE h.people <> '{}' GROUP BY o.conversation_id, o.topic, h.people
        RETURNING people
    )
    SELECT array_agg(DISTINCT p) INTO readers FROM told, unnest(told.people) p;
    IF place IS NOT NULL THEN
        INSERT INTO events (kind, op, object_id, property, people) SELECT 'stream', 'update', place, 'first_message_id', readers WHERE readers IS NOT NULL;
        -- They were counted where they were written.
        UPDATE channel_days d SET messages = d.messages - n.lost FROM (
            SELECT coalesce((SELECT h.channel_id FROM message_history h WHERE h.message_id = m.message_id AND h.new_channel IS NOT NULL ORDER BY h.revision LIMIT 1), place) AS channel_id,
                (m.sent_at AT TIME ZONE 'UTC')::date AS day, count(*) AS lost
            FROM messages m WHERE m.message_id = ANY (gone) GROUP BY 1, 2
        ) n WHERE d.channel_id = n.channel_id AND d.day = n.day;
    END IF;

    -- A file goes with the last message that it was in.
    held := ARRAY(SELECT f.id FROM files f WHERE f.id IN (SELECT t.file_id FROM message_files t WHERE t.message_id = ANY (gone)) ORDER BY f.id FOR UPDATE);
    DELETE FROM message_files t WHERE t.message_id = ANY (gone);
    INSERT INTO events (kind, op, object_id, people)
        SELECT 'attachment', CASE WHEN EXISTS (SELECT FROM message_files t WHERE t.file_id = f.id) THEN 'update' ELSE 'remove' END, f.id, ARRAY[f.uploaded_by]
        FROM files f WHERE f.id = ANY (held);
    DELETE FROM files f WHERE f.id = ANY (held) AND NOT EXISTS (SELECT FROM message_files t WHERE t.file_id = f.id);

    DELETE FROM messages m WHERE m.message_id = ANY (gone);
    RETURN cardinality(gone);
END;
$$;

-- As before, and message_retention_days.
CREATE OR REPLACE FUNCTION audit_channel(c channels) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('id', c.channel_id, 'name', c.name, 'description', nullif(c.description, ''), 'active', NOT c.archived,
        'private', c.private, 'shared_history', c.shared_history, 'is_default', c.is_default, 'default_push', c.default_push,
        'topics_policy', c.topics_policy, 'message_retention_days', c.message_retention_days, 'folder', (SELECT f.folder_id || ' ' || f.name FROM channel_folders f WHERE f.folder_id = c.folder_id),
        'can_add_subscribers_group', audit_setting(c.can_add_subscribers_group),
        'can_administer_channel_group', audit_setting(c.can_administer_channel_group),
        'can_create_topic_group', audit_setting(c.can_create_topic_group),
        'can_delete_any_message_group', audit_setting(c.can_delete_any_message_group),
        'can_delete_own_message_group', audit_setting(c.can_delete_own_message_group),
        'can_move_messages_out_of_channel_group', audit_setting(c.can_move_messages_out_of_channel_group),
        'can_move_messages_within_channel_group', audit_setting(c.can_move_messages_within_channel_group),
        'can_remove_subscribers_group', audit_setting(c.can_remove_subscribers_group),
        'can_resolve_topics_group', audit_setting(c.can_resolve_topics_group),
        'can_send_message_group', audit_setting(c.can_send_message_group),
        'can_subscribe_group', audit_setting(c.can_subscribe_group))
$$;

CREATE OR REPLACE FUNCTION tell_channels() RETURNS trigger LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    -- Ask about the people of each channel, or about the channels of each person?
    by_channel CONSTANT boolean := (SELECT count(DISTINCT channel) <= count(DISTINCT person) FROM watched_pairs);
BEGIN
    WITH known AS MATERIALIZED (
        SELECT k.* FROM (SELECT array_agg(person) AS persons, channel FROM watched_pairs WHERE by_channel GROUP BY channel) w, who_knows(w.persons, ARRAY[w.channel]) k
        UNION ALL
        SELECT k.* FROM (SELECT person, array_agg(channel) AS places FROM watched_pairs WHERE NOT by_channel GROUP BY person) w, who_knows(ARRAY[w.person], w.places) k
    ), changed_pairs AS MATERIALIZED (
        SELECT w.person, w.channel, w.knew, w.inside, k.person IS NOT NULL AS knows, coalesce(k.inside, false) AS inside_now
        FROM watched_pairs w LEFT JOIN known k
            ON k.person = w.person AND k.channel = w.channel
        WHERE (w.knew, w.inside) IS DISTINCT FROM (k.person IS NOT NULL, coalesce(k.inside, false))
    ), new AS (
        SELECT channel_id FROM watched_channels WHERE before IS NULL
    ), named AS (
        -- A setting that names people shows only those whose account is on.
        SELECT c.channel_id, s.key AS property FROM channels c CROSS JOIN LATERAL jsonb_each_text(to_jsonb(c)) s
        WHERE s.key LIKE 'can\_%\_group' AND s.value::bigint IN (SELECT m.group_id FROM watched_people p JOIN users u ON u.user_id = p.person
            JOIN group_members m ON m.user_id = p.person JOIN groups g ON g.group_id = m.group_id WHERE g.name IS NULL AND u.active <> p.active)
    ), touched AS (
        SELECT channel_id FROM watched_channels UNION SELECT channel FROM changed_pairs WHERE inside <> inside_now UNION SELECT channel_id FROM named
    ), gained AS (
        SELECT channel, array_agg(person ORDER BY person) AS people FROM changed_pairs
        WHERE knows AND NOT knew AND channel NOT IN (SELECT channel_id FROM new) GROUP BY channel
    ), audience AS (
        -- Everyone who knows it now. Whoever has only just got to know it hears the rest from its create.
        SELECT c.channel_id, NOT c.private AS public, CASE
            WHEN c.private THEN ARRAY(SELECT k.person FROM who_knows(ARRAY(SELECT user_id FROM users WHERE active), ARRAY[c.channel_id]) k ORDER BY 1)
            ELSE ARRAY(SELECT s.user_id FROM subscriptions s JOIN users u USING (user_id) WHERE s.channel_id = c.channel_id AND s.active AND u.active AND u.role = 600 ORDER BY 1)
        END AS people, coalesce(g.people, '{}') AS fresh
        FROM touched t JOIN channels c USING (channel_id) LEFT JOIN gained g ON g.channel = c.channel_id
    ), peers AS (
        SELECT channel, inside_now AS came, array_agg(person ORDER BY person) AS about FROM changed_pairs WHERE inside <> inside_now GROUP BY channel, inside_now
    ), differences AS (
        SELECT w.channel_id, d.* FROM watched_channels w JOIN channels c USING (channel_id) CROSS JOIN LATERAL (
            SELECT 1 AS n, 'name' AS property, w.before->>'name' AS note WHERE w.before->>'name' <> c.name
            UNION ALL SELECT 2, 'description', NULL WHERE w.before->>'description' <> c.description
            UNION ALL SELECT 3, 'invite_only', NULL WHERE ((w.before->>'private')::boolean, (w.before->>'shared_history')::boolean) <> (c.private, c.shared_history)
            UNION ALL SELECT 4, 'default_push_notifications', NULL WHERE (w.before->>'default_push')::boolean <> c.default_push
            UNION ALL SELECT 5, 'topics_policy', NULL WHERE w.before->>'topics_policy' <> c.topics_policy
            UNION ALL SELECT 6, 'folder_id', NULL WHERE (w.before->>'folder_id')::bigint IS DISTINCT FROM c.folder_id
            UNION ALL SELECT 6, 'message_retention_days', NULL WHERE (w.before->>'message_retention_days')::integer IS DISTINCT FROM c.message_retention_days
            UNION ALL SELECT 7, s.key, NULL FROM jsonb_each_text(to_jsonb(c)) s WHERE s.key LIKE 'can\_%\_group' AND s.value <> w.before->>s.key
            UNION ALL SELECT 7 + p.n, p.name, NULL FROM unnest(ARRAY['stream_post_policy', 'is_announcement_only']) WITH ORDINALITY p(name, n)
                WHERE post_policy((w.before->>'can_send_message_group')::bigint) <> post_policy(c.can_send_message_group)
            UNION ALL SELECT 0, 'is_archived', c.archived::text WHERE (w.before->>'archived')::boolean <> c.archived
        ) d WHERE w.before IS NOT NULL
        UNION SELECT channel_id, 7, property, NULL FROM named WHERE channel_id NOT IN (SELECT channel_id FROM new)
    ), found AS (
        SELECT 1 AS n, 0 AS m, 'stream' AS kind, 'create' AS op, a.channel_id, NULL AS property, 'new' AS note, NULL::bigint[] AS about, a.public, a.people, NULL::bigint[] AS skipped
        FROM audience a JOIN new USING (channel_id)
        UNION ALL SELECT 1, 0, 'stream', 'create', channel, NULL, NULL, NULL, false, people, NULL FROM gained
        UNION ALL SELECT 2, 0, 'subscription', 'add', channel, NULL, NULL, NULL, false, array_agg(person ORDER BY person), NULL FROM changed_pairs
            WHERE inside_now AND NOT inside GROUP BY channel
        -- Without a list of people: everyone who is in it when this is sent.
        UNION ALL SELECT 3, 0, 'subscription', 'peer_add', channel, NULL, NULL, NULL, false, array_agg(person ORDER BY person), NULL FROM changed_pairs
            WHERE knows AND NOT knew AND NOT inside_now AND channel NOT IN (SELECT channel_id FROM new) GROUP BY channel
        UNION ALL SELECT CASE WHEN p.came THEN 4 ELSE 6 END, 0, 'subscription', CASE WHEN p.came THEN 'peer_add' ELSE 'peer_remove' END, p.channel, NULL, NULL, p.about, a.public,
            ARRAY(SELECT unnest(a.people) EXCEPT SELECT unnest(a.fresh || p.about) ORDER BY 1), CASE WHEN a.public THEN a.fresh || p.about END
            FROM peers p JOIN audience a ON a.channel_id = p.channel
        -- Some programs forgot an archived channel, and hear of it again before the rest.
        UNION ALL SELECT CASE d.n WHEN 0 THEN 1 ELSE 5 END, d.n, 'stream', 'update', d.channel_id, d.property, d.note, NULL, a.public,
            ARRAY(SELECT unnest(a.people) EXCEPT SELECT unnest(a.fresh) ORDER BY 1), CASE WHEN a.public THEN a.fresh END
            FROM differences d JOIN audience a USING (channel_id)
        -- With the name that they knew.
        UNION ALL SELECT 7, 0, 'subscription', 'remove', p.channel, NULL, coalesce(w.before->>'name', c.name), NULL, false, array_agg(p.person ORDER BY p.person), NULL
            FROM changed_pairs p JOIN channels c ON c.channel_id = p.channel LEFT JOIN watched_channels w ON w.channel_id = p.channel
            WHERE p.inside AND NOT p.inside_now GROUP BY p.channel, w.before, c.name
        UNION ALL SELECT 8, 0, 'stream', 'delete', channel, NULL, NULL, NULL, false, array_agg(person ORDER BY person), NULL FROM changed_pairs WHERE knew AND NOT knows GROUP BY channel
        UNION ALL SELECT 9, 0, 'default_streams', NULL, NULL, NULL, NULL, NULL, true, NULL, NULL
            WHERE EXISTS (SELECT FROM watched_channels w JOIN channels c USING (channel_id) WHERE coalesce((w.before->>'is_default')::boolean, false) <> c.is_default)
        UNION ALL SELECT 9, 1, 'default_streams', NULL, NULL, NULL, NULL, NULL, false, array_agg(p.person ORDER BY p.person), NULL
            FROM watched_people p JOIN users u ON u.user_id = p.person WHERE p.guest <> (u.role = 600) HAVING count(*) > 0
    )
    INSERT INTO events (kind, op, object_id, property, note, about, public, people, skipped, archived)
    SELECT kind, op, channel_id, property, note, about, public, coalesce(people, '{}'), skipped, coalesce((SELECT archived FROM channels c WHERE c.channel_id = found.channel_id), false) FROM found
    WHERE public OR people <> '{}' ORDER BY n, channel_id, m, property;

    DELETE FROM watched_pairs;
    DELETE FROM watched_people;
    DELETE FROM watched_channels;
    DELETE FROM watch;
    RETURN NULL;
END;
$$;

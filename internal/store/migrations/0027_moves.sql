-- Adapted from Zulip: zerver/actions/message_edit.py and zerver/lib/message.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: history and sparse flags in PostgreSQL.

ALTER TABLE permissions
    ADD COLUMN can_move_messages_between_topics_group bigint NOT NULL DEFAULT system_group('role:everyone') REFERENCES groups,
    ADD COLUMN can_move_messages_between_channels_group bigint NOT NULL DEFAULT system_group('role:members') REFERENCES groups,
    ADD COLUMN can_resolve_topics_group bigint NOT NULL DEFAULT system_group('role:everyone') REFERENCES groups;

ALTER TABLE message_settings
    ADD COLUMN move_messages_within_stream_limit_seconds integer DEFAULT 604800 CHECK (move_messages_within_stream_limit_seconds > 0),
    ADD COLUMN move_messages_between_streams_limit_seconds integer DEFAULT 604800 CHECK (move_messages_between_streams_limit_seconds > 0);

ALTER TABLE message_history
    ADD COLUMN move_id bigint,
    ADD COLUMN new_channel bigint,
    ADD COLUMN new_topic text,
    ADD COLUMN changed_content boolean NOT NULL DEFAULT true;

CREATE OR REPLACE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted IN ('can_set_topics_policy_group', 'direct_message_permission_group', 'direct_message_initiator_group', 'can_mention_many_users_group',
            'can_move_messages_between_topics_group', 'can_move_messages_between_channels_group', 'can_resolve_topics_group',
            'can_delete_any_message_group', 'can_delete_own_message_group'))
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

ALTER TABLE messages ADD COLUMN resolution_notice boolean NOT NULL DEFAULT false;

-- Whoever has already read a message when it is written, such as a notice about their own
-- move, comes along in muted_by. That saves a change for each of them.
CREATE OR REPLACE FUNCTION muted_readers() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock_shared(hashtextextended('muting ' || NEW.sender_id, 0));
    SELECT array_agg(q.user_id ORDER BY q.user_id) INTO NEW.muted_by FROM (
        SELECT m.user_id FROM user_mutes m JOIN users u ON u.user_id = m.user_id AND u.active WHERE m.muted = NEW.sender_id AND CASE WHEN NEW.channel_id IS NULL THEN
            EXISTS (SELECT FROM conversation_people p WHERE p.conversation_id = NEW.conversation_id AND p.user_id = m.user_id)
        ELSE EXISTS (SELECT FROM subscriptions s WHERE s.channel_id = NEW.channel_id AND s.user_id = m.user_id AND s.active) END
        UNION SELECT unnest(NEW.muted_by)
    ) q;
    RETURN NEW;
END;
$$;

-- Which messages of a channel many people may read, by when these arrived. The same as
-- readable(), which looks at one person.
CREATE FUNCTION windows(channel bigint, people bigint[]) RETURNS TABLE (user_id bigint, arrivals int8multirange) LANGUAGE sql STABLE SET jit = off AS $$
    SELECT q.user_id, range_agg(int8range(q.after + 1, q.until + 1)) FROM (
        SELECT s.user_id, coalesce(t.after, 0) AS after, t.until
        FROM subscriptions s JOIN users u ON u.user_id = s.user_id AND u.active JOIN channels c ON c.channel_id = s.channel_id
        LEFT JOIN channel_times t ON c.private AND NOT c.shared_history AND t.user_id = s.user_id AND t.channel_id = c.channel_id
        WHERE s.channel_id = channel AND s.active AND s.user_id = ANY(people) AND (NOT c.private OR c.shared_history OR t.user_id IS NOT NULL)
        UNION ALL
        SELECT p, r.after, r.until FROM unnest(people) p CROSS JOIN LATERAL readable(p) r
        WHERE r.channel_id = channel AND NOT EXISTS (SELECT FROM subscriptions s WHERE s.channel_id = channel AND s.user_id = p AND s.active)
    ) q GROUP BY q.user_id
$$;

-- An account that comes back missed what was sent, or moved, meanwhile. What was unread
-- before still is.
CREATE OR REPLACE FUNCTION keep_times_of_people() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    people bigint[];
BEGIN
    SELECT array_agg(n.user_id) INTO people FROM now_so n JOIN so_before b USING (user_id) WHERE n.active <> b.active;
    IF people IS NOT NULL THEN
        PERFORM keep_times(people, ARRAY(SELECT DISTINCT channel_id FROM subscriptions WHERE user_id = ANY(people) AND active));
        INSERT INTO accounts_off SELECT user_id, newest_number() FROM now_so WHERE user_id = ANY(people) AND NOT active
        ON CONFLICT (user_id) DO UPDATE SET newest = excluded.newest;
        WITH missed AS MATERIALIZED (
            SELECT t.user_id, t.channel_id * 2 AS place, t.after AS until,
                greatest(0, (SELECT o.newest FROM accounts_off o WHERE o.user_id = t.user_id),
                    (SELECT max(r.last) FROM read_ranges r WHERE r.user_id = t.user_id AND r.place = t.channel_id * 2)) AS since
            FROM channel_times t JOIN now_so n USING (user_id) WHERE t.user_id = ANY(people) AND n.active AND t.until IS NULL
        ), longer AS ( -- if nothing unread is between them, it's one range
            UPDATE read_ranges r SET last = m.until FROM missed m
            WHERE m.until > m.since AND r.user_id = m.user_id AND r.place = m.place
                AND r.first = (SELECT max(b.first) FROM read_ranges b WHERE b.user_id = m.user_id AND b.place = m.place) AND NOT any_between(m.place, r.last, m.since + 1)
            RETURNING r.user_id, r.place
        )
        INSERT INTO read_ranges SELECT m.user_id, m.place, m.since + 1, m.until FROM missed m
        WHERE m.until > m.since AND any_between(m.place, m.since, m.until + 1) AND NOT EXISTS (SELECT FROM longer l WHERE l.user_id = m.user_id AND l.place = m.place);
        -- Older messages that were moved there meanwhile were missed too.
        PERFORM add_to_ranges(q.user_id, q.ids) FROM (
            SELECT o.user_id, array_agg(m.message_id) AS ids FROM accounts_off o JOIN now_so n ON n.user_id = o.user_id AND n.active
            JOIN subscriptions s ON s.user_id = o.user_id AND s.active
            JOIN messages m ON m.channel_id = s.channel_id AND m.arrival > m.message_id AND m.arrival > o.newest AND m.message_id <= o.newest
            WHERE o.user_id = ANY(people) AND NOT in_a_range(o.user_id, m.channel_id * 2, m.message_id) GROUP BY o.user_id
        ) q;
        DELETE FROM accounts_off o USING now_so n WHERE o.user_id = n.user_id AND n.user_id = ANY(people) AND n.active;
    END IF;
    RETURN NULL;
END;
$$;

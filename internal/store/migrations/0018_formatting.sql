-- Adapted from Zulip: zerver/actions/message_send.py and zerver/lib/message.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: sparse flags and topic policies.

ALTER TABLE messages ADD COLUMN rendered_content text, ADD COLUMN rendered_content_version integer;
ALTER TABLE permissions ADD COLUMN can_mention_many_users_group bigint NOT NULL
    DEFAULT system_group('role:administrators') REFERENCES groups;
CREATE INDEX message_flags_mentions ON message_flags (user_id, message_id)
    WHERE flags && '{mentioned,group_mentioned,stream_wildcard_mentioned,topic_wildcard_mentioned}';

-- Finds who wrote in a topic without reading all of its messages.
CREATE INDEX messages_authors ON messages (channel_id, lower(topic), sender_id, arrival) WHERE channel_id IS NOT NULL;

-- Those whose messages in the topic the sender of m can read. A count of the others would
-- tell about hidden messages.
CREATE FUNCTION topic_authors(m messages) RETURNS bigint[] LANGUAGE plpgsql STABLE AS $$
DECLARE
    author bigint := 0;
    found_authors bigint[] := ARRAY[m.sender_id];
    open boolean := (SELECT NOT private OR shared_history FROM channels WHERE channel_id = m.channel_id);
BEGIN
    LOOP
        SELECT o.sender_id INTO author FROM messages o
            WHERE o.channel_id = m.channel_id AND lower(o.topic) = lower(m.topic) AND o.sender_id > author
            ORDER BY o.sender_id LIMIT 1;
        EXIT WHEN NOT FOUND;
        IF author <> m.sender_id AND (open OR EXISTS (SELECT FROM channel_times t JOIN messages o
                ON o.channel_id = t.channel_id AND o.arrival > t.after AND o.arrival <= coalesce(t.until, 9223372036854775807)
                WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND o.sender_id = author AND lower(o.topic) = lower(m.topic))) THEN
            found_authors := found_authors || author;
        END IF;
    END LOOP;
    RETURN found_authors;
END;
$$;

-- The insert already holds the place lock, so this sender counts as a participant.
CREATE FUNCTION save_mentions(mid bigint, named bigint[], teams bigint[], everyone boolean, participants boolean)
RETURNS text LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    m messages;
    authors bigint[];
    denied text;
BEGIN
    SELECT * INTO STRICT m FROM messages WHERE message_id = mid;
    IF participants AND m.channel_id IS NOT NULL THEN
        authors := topic_authors(m);
    END IF;
    IF m.channel_id IS NOT NULL AND (everyone OR participants) AND NOT has_permission(m.sender_id, 'can_mention_many_users_group') THEN
        IF everyone AND (SELECT count(*) FROM subscriptions s JOIN users u USING (user_id)
                WHERE s.channel_id = m.channel_id AND s.active AND u.active) > 15 THEN
            RETURN 'channel';
        END IF;
        IF cardinality(authors) > 15 THEN
            RETURN 'topic';
        END IF;
    END IF;
    SELECT name INTO denied FROM groups WHERE group_id = ANY(teams)
        AND NOT is_in_group(m.sender_id, can_mention_group) ORDER BY group_id LIMIT 1;
    IF FOUND THEN RETURN 'group:' || denied; END IF;

    WITH RECURSIVE members_of(id) AS (
        SELECT unnest(teams)
        UNION SELECT gg.inside FROM members_of a JOIN group_groups gg ON gg.group_id = a.id
            JOIN groups g ON g.group_id = gg.inside WHERE NOT g.deactivated
    ), recipients AS (
        SELECT user_id FROM subscriptions WHERE channel_id = m.channel_id AND active
        UNION ALL SELECT user_id FROM conversation_people WHERE conversation_id = m.conversation_id
    ), marked AS (
        SELECT user_id, array_remove(ARRAY[
            CASE WHEN user_id = ANY(named) OR user_id IN (SELECT user_id FROM group_people WHERE group_id IN (SELECT id FROM members_of)) THEN 'mentioned' END,
            CASE WHEN everyone THEN 'stream_wildcard_mentioned' END,
            CASE WHEN user_id = ANY(authors) THEN 'topic_wildcard_mentioned' END
        ], NULL) AS flags FROM recipients JOIN users USING (user_id) WHERE active
    )
    INSERT INTO message_flags (user_id, message_id, flags)
        SELECT user_id, mid, flags FROM marked WHERE flags <> '{}' ORDER BY user_id;
    RETURN '';
END;
$$;

CREATE FUNCTION follow_mentions(mid bigint) RETURNS smallint LANGUAGE plpgsql AS $$
DECLARE
    m messages;
    mine smallint;
    people bigint[];
    person bigint;
BEGIN
    SELECT * INTO STRICT m FROM messages WHERE message_id = mid;
    people := ARRAY(SELECT user_id FROM message_flags JOIN users USING (user_id)
        WHERE message_id = mid AND 'mentioned' = ANY(flags) AND bot_type IS NULL
            AND coalesce((settings->>'automatically_follow_topics_where_mentioned')::boolean, true));
    -- One after the other in order, so that two messages can't wait for each other.
    FOR person IN SELECT id FROM (SELECT unnest(people) AS id UNION SELECT m.sender_id) p ORDER BY id LOOP
        PERFORM lock_topics(person);
    END LOOP;
    mine := follow_own_topic(mid);
    FOREACH person IN ARRAY people LOOP
        IF NOT EXISTS (SELECT FROM user_topics t WHERE t.user_id = person AND t.channel_id = m.channel_id
                AND lower(t.topic) = lower(m.topic) AND policy IN (1,3)) THEN
            IF set_topic(person, m.channel_id, m.topic, 3::smallint) AND person = m.sender_id THEN mine := 3; END IF;
        END IF;
    END LOOP;
    RETURN mine;
END;
$$;

CREATE OR REPLACE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted IN ('can_set_topics_policy_group', 'direct_message_permission_group', 'direct_message_initiator_group', 'can_mention_many_users_group'))
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

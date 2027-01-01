-- Deletes these messages, which the caller has locked, and tells everyone who could read them.
-- They are all in the channel place, or all in conversations if that is null.
CREATE FUNCTION delete_messages(place bigint, gone bigint[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    held bigint[];
    readers bigint[];
BEGIN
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
END;
$$;

-- As before, but what it does to the messages is in delete_messages.
CREATE OR REPLACE FUNCTION delete_old(place bigint, most integer) RETURNS integer LANGUAGE plpgsql AS $$
DECLARE
    until timestamptz;
    newest bigint;
    gone bigint[];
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
    PERFORM delete_messages(place, gone);
    RETURN cardinality(gone);
END;
$$;

-- Bots that hear of events as programs for Slack do. We sign with the secret, so it's here as it is.
CREATE TABLE slack_apps (
    user_id  bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    address  text, -- where events go. Without one, the program opens a connection
    events   text[] NOT NULL DEFAULT '{}',
    secret   text NOT NULL,
    key_hash bytea NOT NULL UNIQUE -- of the key that opens connections
);

-- Addresses for a connection. Each works once, for a minute.
CREATE TABLE slack_tickets (
    ticket_hash bytea PRIMARY KEY,
    bot_id      bigint NOT NULL REFERENCES slack_apps ON DELETE CASCADE,
    key_hash    bytea NOT NULL, -- of the key that asked for it: a new key ends it
    made_at     timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- How far the log of events was read for them.
CREATE TABLE slack_log (
    one   boolean PRIMARY KEY DEFAULT true CHECK (one),
    place bigint NOT NULL DEFAULT 0
);
INSERT INTO slack_log DEFAULT VALUES;

-- What programs are still to hear. It has only numbers: the rest is read when it's sent, with the
-- rights of that moment.
CREATE TABLE slack_events (
    event_id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bot_id          bigint NOT NULL REFERENCES slack_apps ON DELETE CASCADE,
    kind            text NOT NULL,
    channel_id      bigint,
    conversation_id bigint,
    message_id      bigint,
    person          bigint,
    detail          jsonb,
    happened_at     timestamptz NOT NULL,
    next_at         timestamptz NOT NULL DEFAULT clock_timestamp(),
    taken_at        timestamptz,
    tries           integer NOT NULL DEFAULT 0,
    reason          text -- why the last try failed
);
CREATE INDEX slack_events_next ON slack_events (bot_id, next_at, event_id);
CREATE INDEX slack_events_taken ON slack_events (taken_at, bot_id) WHERE taken_at IS NOT NULL;
CREATE INDEX slack_events_old ON slack_events (happened_at);

-- Programs know a message by its time, so that is kept for an hour after it's deleted. Nothing
-- is noted while no program wants to know.
CREATE TABLE slack_deleted (
    message_id      bigint PRIMARY KEY,
    channel_id      bigint,
    conversation_id bigint,
    sent_at         timestamptz NOT NULL,
    told            bigint NOT NULL UNIQUE, -- the event about it: moving a message makes some that look the same
    deleted_at      timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX slack_deleted_old ON slack_deleted (deleted_at);

CREATE FUNCTION note_slack_deleted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM slack_apps WHERE events && '{message.channels,message.groups,message.im,message.mpim}') THEN
        -- The event was saved just before, and has no place yet.
        INSERT INTO slack_deleted (message_id, channel_id, conversation_id, sent_at, told)
        SELECT g.message_id, g.channel_id, g.conversation_id, g.sent_at, max(e.row_id)
        FROM gone g JOIN events e ON e.place IS NULL AND e.kind = 'delete_message' AND e.op IS NULL AND e.object_id = g.message_id
            AND e.about[1] IS NOT DISTINCT FROM g.channel_id -- a move names the channel that it left
        GROUP BY g.message_id, g.channel_id, g.conversation_id, g.sent_at ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER note_slack_deleted AFTER DELETE ON messages REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION note_slack_deleted();

-- The first one begins at the end of the log. This runs before each row, so it's also right if
-- several are added at once.
CREATE FUNCTION start_slack_log() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM slack_apps) THEN
        UPDATE slack_log SET place = (SELECT last FROM event_log);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER start_slack_log BEFORE INSERT ON slack_apps FOR EACH ROW EXECUTE FUNCTION start_slack_log();

-- Changes are in the audit log, without the secret. The start of the hash shows that keys are new.
CREATE FUNCTION tell_slack_app() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    one slack_apps := CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
    who jsonb := (SELECT jsonb_build_object('id', user_id, 'name', display_name) FROM users WHERE user_id = one.user_id);
BEGIN
    IF who IS NOT NULL AND nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'users', 'UPDATE',
            CASE WHEN TG_OP = 'INSERT' THEN who ELSE who || jsonb_build_object('slack_address', OLD.address, 'slack_events', to_jsonb(OLD.events), 'slack_keys', left(encode(OLD.key_hash, 'hex'), 8)) END,
            CASE WHEN TG_OP = 'DELETE' THEN who ELSE who || jsonb_build_object('slack_address', NEW.address, 'slack_events', to_jsonb(NEW.events), 'slack_keys', left(encode(NEW.key_hash, 'hex'), 8)) END, NULL, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_slack_app AFTER INSERT OR UPDATE OR DELETE ON slack_apps FOR EACH ROW EXECUTE FUNCTION tell_slack_app();

-- Reads on in the log and notes what each program is to hear. Returns how much that was, or
-- -1 if there was nothing new in the log.
CREATE FUNCTION spread_slack_events(most integer DEFAULT 1000) RETURNS integer LANGUAGE plpgsql AS $$
DECLARE
    since bigint;
    upto bigint;
    noted integer;
BEGIN
    IF NOT EXISTS (SELECT FROM slack_apps) OR NOT pg_try_advisory_xact_lock(hashtextextended('slack events', 0)) THEN
        RETURN -1; -- or another server does it
    END IF;
    SELECT place INTO since FROM slack_log FOR UPDATE;
    SELECT max(place) INTO upto FROM (SELECT place FROM events WHERE place > since ORDER BY place LIMIT most) e;
    IF upto IS NULL THEN
        RETURN -1;
    END IF;

    WITH fresh AS MATERIALIZED (
        SELECT * FROM events WHERE place > since AND place <= upto
            AND kind IN ('message', 'update_message', 'delete_message', 'reaction', 'subscription', 'stream', 'realm_user')
    ), apps AS MATERIALIZED (
        SELECT a.user_id AS bot, a.events, u.role FROM slack_apps a JOIN users u USING (user_id) WHERE u.active AND a.events <> '{}'
    ), inside AS MATERIALIZED (
        SELECT a.bot, a.events, s.channel_id FROM apps a JOIN subscriptions s ON s.user_id = a.bot AND s.active
    ), said AS (
        -- New and changed messages.
        SELECT e.place, e.saved_at, CASE e.kind WHEN 'message' THEN 'message' ELSE 'message_changed' END AS kind, m.message_id, m.channel_id, m.conversation_id, NULL::bigint[] AS people
        FROM fresh e JOIN messages m ON m.message_id = CASE e.kind WHEN 'message' THEN e.message_id ELSE e.object_id END
        WHERE e.kind = 'message' OR e.kind = 'update_message' AND e.op IS NULL
            AND EXISTS (SELECT FROM message_history h WHERE h.message_id = e.object_id AND h.revision = e.about[1] AND h.changed_content)
        UNION ALL
        -- Only for those who could read it.
        SELECT e.place, e.saved_at, 'message_deleted', d.message_id, d.channel_id, d.conversation_id, coalesce(e.people, '{}')
        FROM fresh e JOIN slack_deleted d ON d.told = e.row_id WHERE e.kind = 'delete_message' AND e.op IS NULL
    ), heard AS (
        SELECT s.place, 0 AS n, s.saved_at, i.bot, s.kind, s.channel_id, s.conversation_id, s.message_id, NULL::bigint AS person, NULL::jsonb AS detail
        FROM said s JOIN channels c USING (channel_id) JOIN inside i USING (channel_id)
        WHERE CASE WHEN c.private THEN 'message.groups' ELSE 'message.channels' END = ANY (i.events) AND (s.people IS NULL OR i.bot = ANY (s.people))
        UNION ALL
        SELECT s.place, 0, s.saved_at, a.bot, s.kind, NULL, s.conversation_id, s.message_id, NULL, NULL
        FROM said s JOIN conversations o USING (conversation_id) JOIN apps a ON a.bot = ANY (o.people)
        WHERE CASE WHEN cardinality(o.people) > 2 THEN 'message.mpim' ELSE 'message.im' END = ANY (a.events) AND (s.people IS NULL OR a.bot = ANY (s.people))
        UNION ALL
        SELECT s.place, 1, s.saved_at, i.bot, 'app_mention', s.channel_id, NULL, s.message_id, NULL, NULL
        FROM said s JOIN inside i USING (channel_id) JOIN message_flags f ON f.message_id = s.message_id AND f.user_id = i.bot
        WHERE s.kind = 'message' AND 'mentioned' = ANY (f.flags) AND 'app_mention' = ANY (i.events)
        UNION ALL
        SELECT e.place, 0, e.saved_at, a.bot, CASE e.op WHEN 'add' THEN 'reaction_added' ELSE 'reaction_removed' END, m.channel_id, m.conversation_id, m.message_id, NULL, e.note::jsonb
        FROM fresh e JOIN messages m ON m.message_id = e.object_id JOIN apps a ON a.bot = ANY (e.people)
        WHERE e.kind = 'reaction' AND CASE e.op WHEN 'add' THEN 'reaction_added' ELSE 'reaction_removed' END = ANY (a.events)
        UNION ALL
        -- Others who come and go, and the bot itself when it comes.
        SELECT e.place, 0, e.saved_at, i.bot, CASE e.op WHEN 'peer_remove' THEN 'member_left_channel' ELSE 'member_joined_channel' END, e.object_id, NULL, NULL, p, NULL
        FROM fresh e JOIN inside i ON i.channel_id = e.object_id CROSS JOIN LATERAL unnest(CASE e.op WHEN 'add' THEN ARRAY[i.bot] ELSE e.about END) p
        WHERE e.kind = 'subscription' AND (e.op IN ('peer_add', 'peer_remove') AND p <> i.bot AND (e.public OR i.bot = ANY (e.people)) AND i.bot <> ALL (coalesce(e.skipped, '{}')) OR e.op = 'add' AND i.bot = ANY (e.people))
            AND CASE e.op WHEN 'peer_remove' THEN 'member_left_channel' ELSE 'member_joined_channel' END = ANY (i.events)
        UNION ALL
        SELECT e.place, 0, e.saved_at, a.bot, w.kind, e.object_id, NULL, NULL, NULL, NULL
        FROM fresh e JOIN channels c ON c.channel_id = e.object_id CROSS JOIN LATERAL (SELECT CASE
            WHEN e.op = 'create' AND e.note = 'new' AND NOT c.private THEN 'channel_created'
            WHEN e.op = 'update' AND e.property = 'name' THEN CASE WHEN c.private THEN 'group_rename' ELSE 'channel_rename' END
            WHEN e.op = 'update' AND e.property = 'is_archived' THEN CASE WHEN c.private THEN 'group_' ELSE 'channel_' END || CASE e.note WHEN 'true' THEN 'archive' ELSE 'unarchive' END
            END AS kind) w JOIN apps a ON w.kind = ANY (a.events)
        WHERE e.kind = 'stream' AND (NOT c.private AND a.role <> 600 OR EXISTS (SELECT FROM inside i WHERE i.bot = a.bot AND i.channel_id = c.channel_id))
        UNION ALL
        -- Who changes several things at once is told once, as they are then.
        SELECT * FROM (SELECT DISTINCT ON (e.object_id, a.bot, e.op) e.place, 0, e.saved_at, a.bot, CASE e.op WHEN 'add' THEN 'team_join' ELSE 'user_change' END, NULL::bigint, NULL::bigint, NULL::bigint, e.object_id, NULL::jsonb
        FROM fresh e JOIN users u ON u.user_id = e.object_id AND u.server_bot IS NULL JOIN apps a ON CASE e.op WHEN 'add' THEN 'team_join' ELSE 'user_change' END = ANY (a.events)
        WHERE e.kind = 'realm_user' AND (e.op = 'add' OR e.op = 'update' AND e.property IN ('full_name', 'role', 'is_active', 'timezone', 'avatar_url', 'avatar_source', 'custom_profile_field'))
        ORDER BY e.object_id, a.bot, e.op, e.place DESC) changed
    )
    INSERT INTO slack_events (bot_id, kind, channel_id, conversation_id, message_id, person, detail, happened_at)
    SELECT bot, kind, channel_id, conversation_id, message_id, person, detail, saved_at FROM heard ORDER BY place, n, bot, person;
    GET DIAGNOSTICS noted = ROW_COUNT;

    UPDATE slack_log SET place = upto;
    RETURN noted;
END;
$$;

-- As before, and what programs for Slack haven't heard yet stays too.
CREATE OR REPLACE FUNCTION clean_events(most_kept bigint DEFAULT 5000000) RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE
    needed bigint;
    newest bigint;
    looked bigint;
    upto bigint;
BEGIN
    IF NOT pg_try_advisory_xact_lock(hashtextextended('clean events', 0)) THEN
        RETURN false; -- another server does it
    END IF;
    -- Servers write once a minute which queues are used.
    WITH idle AS (
        SELECT name FROM event_queues WHERE seen_at + lifetime + interval '2 minutes' < now() ORDER BY name FOR UPDATE SKIP LOCKED
    )
    DELETE FROM event_queues q USING idle WHERE q.name = idle.name;
    SELECT last INTO newest FROM event_log;
    SELECT coalesce(min(place), newest) INTO needed FROM (SELECT place FROM event_queues UNION ALL SELECT place FROM slack_log WHERE EXISTS (SELECT FROM slack_apps)) q;
    WITH oldest AS (
        SELECT place, saved_at < now() - interval '7 days' OR place <= newest - most_kept
            OR saved_at < now() - interval '15 minutes' AND place <= needed AS goes
        FROM events WHERE place IS NOT NULL ORDER BY place LIMIT 10000
    )
    SELECT count(*), coalesce(min(place) FILTER (WHERE NOT goes) - 1, max(place)) INTO looked, upto FROM oldest;
    DELETE FROM events WHERE place <= upto;
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    UPDATE event_log SET removed = upto;
    -- One that is in use right now has ended too, and goes the next time. Waiting for it
    -- could block whoever saves which queues are used.
    WITH behind AS (SELECT name FROM event_queues WHERE place < upto FOR UPDATE SKIP LOCKED)
    DELETE FROM event_queues q USING behind WHERE q.name = behind.name;
    RETURN looked = 10000;
END;
$$;

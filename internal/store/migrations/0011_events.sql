-- What programs that wait are told. An event is saved together with its change, and
-- gets its place in the log afterwards. A place is only given to what everyone can see,
-- so whoever has read up to one has missed none before it.

CREATE TABLE events (
    row_id     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    place      bigint UNIQUE,
    kind       text NOT NULL,
    saved_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- An event names what it is about. Whoever sends it reads the rest at that moment,
    -- with the rights of that moment.
    message_id bigint,
    public     boolean NOT NULL DEFAULT false, -- the message came to a channel that was public
    people     bigint[],                       -- whom it concerns, if that isn't clear from the rest
    -- The queue of the program that sent the message, and its own name for it.
    queue      text,
    local_id   text
);
CREATE INDEX events_new ON events (row_id) WHERE place IS NULL;

-- The last place that was given, and the last one whose event was removed.
CREATE TABLE event_log (
    one     boolean PRIMARY KEY DEFAULT true CHECK (one),
    last    bigint NOT NULL DEFAULT 0,
    removed bigint NOT NULL DEFAULT 0,
    CHECK (removed <= last)
);
INSERT INTO event_log DEFAULT VALUES;

-- A program that waits for events: a place in the log.
CREATE TABLE event_queues (
    name     text PRIMARY KEY,
    user_id  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    options  jsonb NOT NULL,    -- what it wants, and how
    started  bigint NOT NULL,   -- where it began
    place    bigint NOT NULL,   -- how far it has confirmed
    -- Events that had no place yet when the program read the state. It has them.
    known    bigint[] NOT NULL,
    lifetime interval NOT NULL, -- without a request
    seen_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX event_queues_user ON event_queues (user_id);

-- Gives places to events that have none. Any server may call it at any time. It returns
-- true if there may be more.
CREATE FUNCTION number_events() RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE
    most CONSTANT bigint := 1000;
    before bigint;
    given bigint;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE 'events only get places in a transaction that is read committed'; -- others see an old state here
    END IF;
    IF NOT EXISTS (SELECT FROM events WHERE place IS NULL) THEN
        RETURN false;
    END IF;
    SELECT last INTO before FROM event_log FOR UPDATE;
    -- Only now, and not in the statement that waited.
    UPDATE events e SET place = before + n.number
    FROM (SELECT row_id, row_number() OVER (ORDER BY row_id) AS number
          FROM (SELECT row_id FROM events WHERE place IS NULL ORDER BY row_id LIMIT most) f) n
    WHERE e.row_id = n.row_id;
    GET DIAGNOSTICS given = ROW_COUNT;
    IF given = 0 THEN
        RETURN false;
    END IF;
    UPDATE event_log SET last = before + given;
    PERFORM pg_notify('whisperwell_events', '');
    RETURN given = most;
END;
$$;

-- Ends queues that nobody uses, and removes up to 10,000 events that no queue needs. It
-- returns true if there may be more. Events stay for 15 minutes at least, so that a
-- queue that is just being made finds them, and for 7 days or 5 million at most.
CREATE FUNCTION clean_events(most_kept bigint DEFAULT 5000000) RETURNS boolean LANGUAGE plpgsql AS $$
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
    SELECT coalesce(min(place), newest) INTO needed FROM event_queues;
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

-- Nobody can send a message and forget its event.
CREATE FUNCTION tell_message() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO events (kind, message_id, public)
    VALUES ('message', NEW.message_id, EXISTS (SELECT FROM channels WHERE channel_id = NEW.channel_id AND NOT private));
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION tell_message();

-- Servers look again at the requests of these people, and at what they remember about
-- who gets an event. Programs aren't told.
CREATE FUNCTION tell_access() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    concerned bigint[];
BEGIN
    IF TG_OP = 'DELETE' THEN
        SELECT array_agg(DISTINCT user_id) INTO concerned FROM gone;
    ELSIF TG_TABLE_NAME = 'channel_times' THEN
        SELECT array_agg(DISTINCT user_id) INTO concerned FROM now_so;
    ELSE
        SELECT array_agg(n.user_id) INTO concerned FROM now_so n JOIN so_before b USING (user_id)
        WHERE n.role <> b.role OR n.active <> b.active;
    END IF;
    IF concerned IS NOT NULL THEN
        INSERT INTO events (kind, people) VALUES ('access', concerned);
        -- For whoever forgets to tell their server after the commit. All transactions
        -- that do this commit one after the other, so messages must not.
        PERFORM pg_notify('whisperwell_saved', '');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_access AFTER DELETE ON sessions REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION tell_access();
CREATE TRIGGER tell_access AFTER DELETE ON api_tokens REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION tell_access();
CREATE TRIGGER tell_access AFTER DELETE ON event_queues REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION tell_access();
CREATE TRIGGER tell_access AFTER UPDATE ON users REFERENCING OLD TABLE AS so_before NEW TABLE AS now_so FOR EACH STATEMENT EXECUTE FUNCTION tell_access();
CREATE TRIGGER tell_access_joined AFTER INSERT ON channel_times REFERENCING NEW TABLE AS now_so FOR EACH STATEMENT EXECUTE FUNCTION tell_access();
CREATE TRIGGER tell_access_left AFTER UPDATE ON channel_times REFERENCING NEW TABLE AS now_so FOR EACH STATEMENT EXECUTE FUNCTION tell_access();
CREATE TRIGGER tell_access_never AFTER DELETE ON channel_times REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION tell_access();

-- The same for everyone who gets messages of public channels that they aren't in.
CREATE FUNCTION tell_public() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO events (kind, public) VALUES ('access', true);
    PERFORM pg_notify('whisperwell_saved', '');
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_public AFTER UPDATE ON channels FOR EACH ROW WHEN (NEW.private <> OLD.private OR NEW.archived <> OLD.archived) EXECUTE FUNCTION tell_public();

-- Who gets the event of a message: its audience, without those who came to the channel
-- after it. They may read it, but it isn't news.
CREATE FUNCTION told(message bigint) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    SELECT a.person FROM messages m CROSS JOIN LATERAL audience(m.message_id) AS a(person)
    WHERE m.message_id = message AND (m.conversation_id IS NOT NULL OR EXISTS (SELECT FROM channel_times t
        WHERE t.user_id = a.person AND t.channel_id = m.channel_id AND m.arrival > t.after AND (t.until IS NULL OR m.arrival <= t.until)))
$$;

-- The same for one person and up to most events after a place. wide adds messages of
-- public channels that they aren't in.
CREATE FUNCTION told_since(person bigint, since bigint, most bigint, wide boolean)
RETURNS TABLE (place bigint, row_id bigint, message_id bigint, queue text, local_id text) LANGUAGE sql STABLE AS $$
    WITH open AS MATERIALIZED (
        SELECT f.channel_id FROM channels_for(person) f JOIN channels c ON c.channel_id = f.channel_id
        WHERE wide AND f.can_open AND NOT c.private AND EXISTS (SELECT FROM users u WHERE u.user_id = person AND u.role <> 600)
    )
    SELECT e.place, e.row_id, e.message_id, e.queue, e.local_id
    FROM (SELECT * FROM events l WHERE l.place > since ORDER BY l.place LIMIT most) e JOIN messages m USING (message_id)
    WHERE e.kind = 'message' AND EXISTS (SELECT FROM users u WHERE u.user_id = person AND u.active) AND (
        EXISTS (SELECT FROM subscriptions s WHERE s.user_id = person AND s.channel_id = m.channel_id AND s.active)
            AND EXISTS (SELECT FROM channel_times t WHERE t.user_id = person AND t.channel_id = m.channel_id AND m.arrival > t.after AND (t.until IS NULL OR m.arrival <= t.until))
        OR EXISTS (SELECT FROM conversation_people p WHERE p.user_id = person AND p.conversation_id = m.conversation_id)
        OR e.public AND m.channel_id IN (SELECT o.channel_id FROM open o))
    ORDER BY e.place
$$;

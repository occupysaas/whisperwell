-- Adapted from Zulip: zerver/actions/message_flags.py, zerver/lib/message.py and
-- zerver/models/messages.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: what someone has read is saved as ranges, and not as a flag
-- for each person and message.

-- Someone has read all messages of a channel or conversation from one number to another.
-- Two ranges have an unread message between them, or they would be one. That works
-- because the messages of one place are saved in the order of their numbers. Nothing is
-- unread in a channel that someone isn't in, and there are no ranges for it.
CREATE TABLE read_ranges (
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    place   bigint NOT NULL, -- twice the number of a channel, or that of a conversation and 1
    first   bigint NOT NULL,
    last    bigint NOT NULL,
    PRIMARY KEY (user_id, place, first),
    CHECK (first <= last)
);
CREATE INDEX read_ranges_last ON read_ranges (user_id, last);

-- What else someone noted about a message, or the server for them, with Zulip's names.
CREATE TABLE message_flags (
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    flags      text[] NOT NULL CHECK (flags <> '{}' AND flags <@ '{starred,collapsed,mentioned,stream_wildcard_mentioned,topic_wildcard_mentioned,group_mentioned}'),
    PRIMARY KEY (user_id, message_id)
);
CREATE INDEX message_flags_message ON message_flags (message_id);
CREATE INDEX message_flags_starred ON message_flags (user_id, message_id) WHERE 'starred' = ANY(flags);

-- Programs in which people write mark what they send as read.
ALTER TABLE messages ADD COLUMN read_by_sender boolean NOT NULL DEFAULT false;

CREATE FUNCTION newest_number() RETURNS bigint LANGUAGE sql VOLATILE AS $$
    SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM message_numbers
$$;

-- So far, everything counts as read.
LOCK TABLE users, subscriptions, messages IN SHARE ROW EXCLUSIVE MODE;
INSERT INTO read_ranges SELECT user_id, channel_id * 2, 0, newest_number() FROM subscriptions WHERE active;
INSERT INTO read_ranges SELECT user_id, conversation_id * 2 + 1, 0, newest_number() FROM conversation_people;

-- The newest message when an account was turned off. What came later was missed, and what
-- was unread before still is.
CREATE TABLE accounts_off (
    user_id bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    newest  bigint NOT NULL
);
INSERT INTO accounts_off SELECT user_id, newest_number() FROM users WHERE NOT active;

-- Where someone can have unread messages: the channels they are in, and conversations.
CREATE FUNCTION places_of(person bigint) RETURNS TABLE (place bigint, channel_id bigint, conversation_id bigint) LANGUAGE sql STABLE AS $$
    SELECT s.channel_id * 2, s.channel_id, NULL::bigint FROM subscriptions s JOIN channels_for(person) f ON f.channel_id = s.channel_id
    WHERE s.user_id = person AND s.active AND f.can_open
    UNION ALL
    SELECT p.conversation_id * 2 + 1, NULL, p.conversation_id FROM conversation_people p JOIN users u USING (user_id)
    WHERE p.user_id = person AND u.active
$$;

CREATE FUNCTION any_between(place bigint, after bigint, before bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN place % 2 = 0
        THEN EXISTS (SELECT FROM messages m WHERE m.channel_id = place / 2 AND m.message_id > after AND m.message_id < before)
        ELSE EXISTS (SELECT FROM messages m WHERE m.conversation_id = place / 2 AND m.message_id > after AND m.message_id < before) END
$$;

-- What is between the ranges, for messages from a number on.
CREATE FUNCTION unread_gaps(person bigint, since bigint DEFAULT 0)
RETURNS TABLE (channel_id bigint, conversation_id bigint, after bigint, before bigint) LANGUAGE sql STABLE AS $$
    WITH mine AS MATERIALIZED (SELECT * FROM places_of(person)),
    late AS MATERIALIZED (SELECT r.place, r.first, r.last FROM read_ranges r WHERE r.user_id = person AND r.last >= since),
    gaps AS (
        SELECT l.place, l.last AS after, lead(l.first) OVER (PARTITION BY l.place ORDER BY l.first) AS before FROM late l
        UNION ALL
        SELECT p.place, since - 1, b.first FROM mine p LEFT JOIN (SELECT l.place, min(l.first) AS first FROM late l GROUP BY l.place) b USING (place)
    )
    SELECT p.channel_id, p.conversation_id, g.after, coalesce(g.before, 9223372036854775807) FROM gaps g JOIN mine p USING (place)
    WHERE g.before IS NULL OR g.before > g.after + 1
$$;

-- The newest unread messages, from a number on. An administrator can close older
-- messages of a channel, so readable is asked too.
CREATE FUNCTION unread_messages(person bigint, since bigint, most bigint)
RETURNS TABLE (message_id bigint, channel_id bigint, conversation_id bigint, topic text) LANGUAGE sql STABLE SET jit = off SET enable_hashjoin = off SET enable_mergejoin = off AS $$
    WITH gaps AS MATERIALIZED (SELECT * FROM unread_gaps(person, since)), mine AS MATERIALIZED (SELECT * FROM readable(person))
    SELECT * FROM (
        SELECT m.message_id, g.channel_id, NULL::bigint, m.topic FROM gaps g JOIN mine r ON r.channel_id = g.channel_id CROSS JOIN LATERAL (
            SELECT m.message_id, m.topic FROM messages m WHERE m.channel_id = g.channel_id AND m.message_id > g.after AND m.message_id < g.before
                AND m.arrival > r.after AND m.arrival <= coalesce(r.until, 9223372036854775807) ORDER BY m.message_id DESC LIMIT most) m
        UNION ALL
        SELECT m.message_id, NULL, g.conversation_id, NULL FROM gaps g CROSS JOIN LATERAL (
            SELECT m.message_id FROM messages m WHERE m.conversation_id = g.conversation_id AND m.message_id > g.after AND m.message_id < g.before
            ORDER BY m.message_id DESC LIMIT most) m
    ) found ORDER BY 1 DESC LIMIT most
$$;

-- Whether someone has read the message with this number, if it's in one of their places.
CREATE FUNCTION in_a_range(person bigint, at bigint, message bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT coalesce((SELECT r.last FROM read_ranges r WHERE r.user_id = person AND r.place = at AND r.first <= message ORDER BY r.first DESC LIMIT 1) >= message, false)
$$;

-- Which of these messages are unread. The caller makes sure that they may be read.
CREATE FUNCTION unread_among(person bigint, wanted bigint[]) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    WITH mine AS MATERIALIZED (SELECT * FROM places_of(person))
    SELECT m.message_id FROM messages m JOIN mine p ON p.place = coalesce(m.channel_id * 2, m.conversation_id * 2 + 1)
    WHERE m.message_id = ANY(wanted) AND NOT in_a_range(person, p.place, m.message_id)
$$;

-- Programs hear of at most 5,000 messages at once.
CREATE FUNCTION tell_flags(person bigint, operation text, flag text, messages bigint[]) RETURNS void LANGUAGE sql AS $$
    INSERT INTO events (kind, op, property, about, people)
    SELECT 'update_message_flags', operation, flag, array_agg(id ORDER BY id), ARRAY[person]
    FROM (SELECT id, (row_number() OVER (ORDER BY id) - 1) / 5000 AS part FROM unnest(messages) AS id) p GROUP BY part ORDER BY part
$$;

-- Changes to what one person has read come one after the other. Whoever needs to lock
-- subscriptions does that before, because someone who leaves a channel has them locked
-- while they wait for whoever is sending there.
CREATE FUNCTION lock_reading(person bigint) RETURNS void LANGUAGE sql AS $$
    SELECT pg_advisory_xact_lock(hashtextextended('what someone has read ' || person, 0))
$$;

-- Nobody leaves these channels until the transaction ends. NULL is all.
CREATE FUNCTION stay_in(person bigint, channels bigint[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM FROM subscriptions s WHERE s.user_id = person AND s.active AND (channels IS NULL OR s.channel_id = ANY(channels)) ORDER BY s.channel_id FOR SHARE;
    PERFORM lock_reading(person);
END;
$$;

-- Adds messages that were unread to the ranges. The caller holds the locks.
CREATE FUNCTION add_to_ranges(person bigint, wanted bigint[]) RETURNS void LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    places bigint[]; firsts bigint[]; lasts bigint[];
    old_places bigint[]; old_firsts bigint[];
BEGIN
    WITH added AS (
        SELECT coalesce(m.channel_id * 2, m.conversation_id * 2 + 1) AS place, m.message_id FROM messages m WHERE m.message_id = ANY(wanted)
    ), near AS (
        SELECT DISTINCT r.place, r.first, r.last FROM added a CROSS JOIN LATERAL (
            (SELECT * FROM read_ranges r WHERE r.user_id = person AND r.place = a.place AND r.first < a.message_id ORDER BY r.first DESC LIMIT 1)
            UNION ALL
            (SELECT * FROM read_ranges r WHERE r.user_id = person AND r.place = a.place AND r.first > a.message_id ORDER BY r.first LIMIT 1)
        ) r
    ), pieces AS (
        SELECT place, message_id AS first, message_id AS last FROM added UNION ALL SELECT * FROM near
    ), beside AS (
        SELECT *, lag(p.last) OVER (PARTITION BY p.place ORDER BY p.first) AS before FROM pieces p
    ), parts AS (
        SELECT *, sum(CASE WHEN before IS NULL OR any_between(place, before, first) THEN 1 ELSE 0 END) OVER (PARTITION BY place ORDER BY first) AS part FROM beside
    ), joined AS (
        SELECT place, min(first) AS first, max(last) AS last FROM parts GROUP BY place, part
    )
    SELECT (SELECT array_agg(j.place ORDER BY j.place, j.first) FROM joined j), (SELECT array_agg(j.first ORDER BY j.place, j.first) FROM joined j),
        (SELECT array_agg(j.last ORDER BY j.place, j.first) FROM joined j),
        (SELECT array_agg(n.place ORDER BY n.place, n.first) FROM near n), (SELECT array_agg(n.first ORDER BY n.place, n.first) FROM near n)
    INTO places, firsts, lasts, old_places, old_firsts;
    DELETE FROM read_ranges r USING unnest(old_places, old_firsts) AS o(place, first) WHERE r.user_id = person AND r.place = o.place AND r.first = o.first;
    INSERT INTO read_ranges SELECT person, n.* FROM unnest(places, firsts, lasts) AS n;
END;
$$;

-- Marks messages as read, and returns those that weren't.
CREATE FUNCTION mark_read(person bigint, wanted bigint[]) RETURNS bigint[] LANGUAGE plpgsql AS $$
DECLARE
    changed bigint[];
BEGIN
    PERFORM stay_in(person, ARRAY(SELECT DISTINCT m.channel_id FROM messages m WHERE m.message_id = ANY(wanted) AND m.channel_id IS NOT NULL));
    changed := ARRAY(SELECT id FROM unread_among(person, ARRAY(SELECT may_read(person, wanted))) AS id ORDER BY id);
    IF changed <> '{}' THEN
        PERFORM add_to_ranges(person, changed);
        PERFORM tell_flags(person, 'add', 'read', changed);
    END IF;
    RETURN changed;
END;
$$;

-- Everything in these places is read, up to the newest messages that were unread. A
-- newer one can have come since, so the numbers are of messages that the caller saw.
CREATE FUNCTION fill_ranges(person bigint, places bigint[], newest bigint[]) RETURNS void LANGUAGE sql AS $$
    WITH ends AS (
        SELECT n.place, greatest(n.last, (SELECT max(r.last) FROM read_ranges r WHERE r.user_id = person AND r.place = n.place)) AS last FROM unnest(places, newest) AS n(place, last)
    ), others AS (
        DELETE FROM read_ranges r USING ends e WHERE r.user_id = person AND r.place = e.place AND r.first > 0
    )
    INSERT INTO read_ranges SELECT person, e.place, 0, e.last FROM ends e ON CONFLICT (user_id, place, first) DO UPDATE SET last = excluded.last
$$;

-- The same for all of a channel, or one topic of it.
CREATE FUNCTION mark_channel_read(person bigint, channel bigint, wanted text DEFAULT NULL) RETURNS void LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    changed bigint[];
BEGIN
    PERFORM stay_in(person, ARRAY[channel]);
    changed := ARRAY(SELECT m.message_id FROM unread_gaps(person) g JOIN messages m ON m.channel_id = channel AND m.message_id > g.after AND m.message_id < g.before
        WHERE g.channel_id = channel AND (wanted IS NULL OR lower(m.topic) = lower(wanted)) ORDER BY 1);
    IF changed = '{}' THEN
        RETURN;
    ELSIF wanted IS NULL THEN
        PERFORM fill_ranges(person, ARRAY[channel * 2], ARRAY[changed[cardinality(changed)]]);
    ELSE
        PERFORM add_to_ranges(person, changed);
    END IF;
    PERFORM tell_flags(person, 'add', 'read', ARRAY(SELECT may_read(person, changed)));
END;
$$;

-- Programs hear the numbers, and not that it's everything: a message can be saved at the
-- same moment that this didn't see.
CREATE FUNCTION mark_all_read(person bigint) RETURNS void LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    changed bigint[]; places bigint[]; newest bigint[];
BEGIN
    PERFORM stay_in(person, NULL);
    WITH unread AS MATERIALIZED (
        SELECT m.message_id, g.channel_id * 2 AS place FROM unread_gaps(person) g JOIN messages m ON m.channel_id = g.channel_id AND m.message_id > g.after AND m.message_id < g.before
        UNION ALL
        SELECT m.message_id, g.conversation_id * 2 + 1 FROM unread_gaps(person) g JOIN messages m ON m.conversation_id = g.conversation_id AND m.message_id > g.after AND m.message_id < g.before
    ), ends AS (
        SELECT u.place, max(u.message_id) AS last FROM unread u GROUP BY u.place
    )
    SELECT ARRAY(SELECT u.message_id FROM unread u), ARRAY(SELECT e.place FROM ends e ORDER BY e.place), ARRAY(SELECT e.last FROM ends e ORDER BY e.place) INTO changed, places, newest;
    PERFORM fill_ranges(person, places, newest);
    PERFORM tell_flags(person, 'add', 'read', ARRAY(SELECT may_read(person, changed)));
END;
$$;

-- Marks messages as unread where that is possible, and returns those that were read.
-- The caller makes sure that they may be read.
CREATE FUNCTION mark_unread(person bigint, wanted bigint[]) RETURNS bigint[] LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    changed bigint[];
    places bigint[]; firsts bigint[]; lasts bigint[];
    old_places bigint[]; old_firsts bigint[];
    channels bigint[] := ARRAY(SELECT DISTINCT m.channel_id FROM messages m WHERE m.message_id = ANY(wanted) AND m.channel_id IS NOT NULL);
BEGIN
    -- The channels too, so that none closes its history meanwhile. After the subscriptions,
    -- as for someone who leaves.
    PERFORM FROM subscriptions s WHERE s.user_id = person AND s.active AND s.channel_id = ANY(channels) ORDER BY s.channel_id FOR SHARE;
    PERFORM FROM channels c WHERE c.channel_id = ANY(channels) ORDER BY c.channel_id FOR SHARE;
    PERFORM lock_reading(person);
    WITH mine AS MATERIALIZED (SELECT * FROM places_of(person)), cuts AS (
        SELECT r.place, r.first, r.last, m.message_id FROM messages m JOIN mine p ON p.place = coalesce(m.channel_id * 2, m.conversation_id * 2 + 1)
            CROSS JOIN LATERAL (SELECT * FROM read_ranges r WHERE r.user_id = person AND r.place = p.place AND r.first <= m.message_id ORDER BY r.first DESC LIMIT 1) r
        WHERE m.message_id IN (SELECT may_read(person, wanted)) AND r.last >= m.message_id
    ), pieces AS (
        SELECT c.place, coalesce(lag(c.message_id) OVER w + 1, c.first) AS first, c.message_id - 1 AS last FROM cuts c WINDOW w AS (PARTITION BY c.place, c.first ORDER BY c.message_id)
        UNION ALL
        SELECT c.place, max(c.message_id) + 1, c.last FROM cuts c GROUP BY c.place, c.first, c.last
    ), left_over AS (
        SELECT * FROM pieces p WHERE p.first <= p.last AND any_between(p.place, p.first - 1, p.last + 1)
    ), old AS (
        SELECT DISTINCT c.place, c.first FROM cuts c
    )
    SELECT ARRAY(SELECT c.message_id FROM cuts c ORDER BY 1),
        (SELECT array_agg(l.place ORDER BY l.place, l.first) FROM left_over l), (SELECT array_agg(l.first ORDER BY l.place, l.first) FROM left_over l),
        (SELECT array_agg(l.last ORDER BY l.place, l.first) FROM left_over l),
        (SELECT array_agg(o.place ORDER BY o.place, o.first) FROM old o), (SELECT array_agg(o.first ORDER BY o.place, o.first) FROM old o)
    INTO changed, places, firsts, lasts, old_places, old_firsts;
    IF changed <> '{}' THEN
        DELETE FROM read_ranges r USING unnest(old_places, old_firsts) AS o(place, first) WHERE r.user_id = person AND r.place = o.place AND r.first = o.first;
        INSERT INTO read_ranges SELECT person, n.* FROM unnest(places, firsts, lasts) AS n;
        PERFORM tell_flags(person, 'remove', 'read', changed);
    END IF;
    RETURN changed;
END;
$$;

-- Adds or removes one of the other flags, and returns the messages where that changed
-- something. The caller makes sure that they may be read.
CREATE FUNCTION set_flag(person bigint, flag text, wanted boolean, messages bigint[]) RETURNS bigint[] LANGUAGE plpgsql AS $$
DECLARE
    changed bigint[];
BEGIN
    PERFORM lock_reading(person);
    changed := ARRAY(SELECT DISTINCT id FROM unnest(messages) AS id
        WHERE wanted <> EXISTS (SELECT FROM message_flags f WHERE f.user_id = person AND f.message_id = id AND flag = ANY(f.flags)) ORDER BY id);
    IF changed = '{}' THEN
        RETURN changed;
    ELSIF wanted THEN
        INSERT INTO message_flags AS f SELECT person, id, ARRAY[flag] FROM unnest(changed) AS id
        ON CONFLICT (user_id, message_id) DO UPDATE SET flags = array_append(f.flags, flag);
    ELSE
        DELETE FROM message_flags f WHERE f.user_id = person AND f.message_id = ANY(changed) AND f.flags = ARRAY[flag];
        UPDATE message_flags f SET flags = array_remove(f.flags, flag) WHERE f.user_id = person AND f.message_id = ANY(changed);
    END IF;
    PERFORM tell_flags(person, CASE WHEN wanted THEN 'add' ELSE 'remove' END, flag, changed);
    RETURN changed;
END;
$$;

-- The message's own event has this flag, so programs need no other.
CREATE FUNCTION read_own_message() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM lock_reading(NEW.sender_id);
    PERFORM add_to_ranges(NEW.sender_id, ARRAY(SELECT unread_among(NEW.sender_id, ARRAY[NEW.message_id])));
    RETURN NULL;
END;
$$;
CREATE TRIGGER read_own_message AFTER INSERT ON messages FOR EACH ROW WHEN (NEW.read_by_sender) EXECUTE FUNCTION read_own_message();

-- What someone hadn't read in a channel, whether they are still in it or not.
-- Only what they could read: what came while they were there, or a history that is open.
CREATE FUNCTION unread_in(person bigint, channel bigint) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    WITH ranges AS (SELECT r.first, r.last FROM read_ranges r WHERE r.user_id = person AND r.place = channel * 2), gaps AS (
        SELECT last AS after, lead(first) OVER (ORDER BY first) AS before FROM ranges UNION ALL SELECT -1, (SELECT min(first) FROM ranges)
    )
    SELECT m.message_id FROM gaps g JOIN messages m ON m.channel_id = channel AND m.message_id > g.after AND m.message_id < coalesce(g.before, 9223372036854775807)
    WHERE EXISTS (SELECT FROM channels c WHERE c.channel_id = channel AND (NOT c.private OR c.shared_history))
        OR EXISTS (SELECT FROM channel_times t WHERE t.user_id = person AND t.channel_id = channel AND m.arrival > t.after AND m.arrival <= coalesce(t.until, 9223372036854775807))
    ORDER BY 1
$$;

-- As in 0008. Whoever joins a channel begins with everything read, and whoever leaves
-- has nothing unread there. keep_times has locked the channel, so nothing is on its way.
CREATE OR REPLACE FUNCTION keep_times_of_subscriptions() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    people bigint[];
    places bigint[];
    there  boolean[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT array_agg(user_id), array_agg(channel_id), array_agg(true) INTO people, places, there FROM now_there WHERE active;
    ELSIF TG_OP = 'DELETE' THEN
        SELECT array_agg(user_id), array_agg(channel_id), array_agg(false) INTO people, places, there FROM there_before WHERE active;
    ELSE
        IF EXISTS (SELECT FROM now_there n WHERE NOT EXISTS (SELECT FROM there_before b WHERE b.user_id = n.user_id AND b.channel_id = n.channel_id)) THEN
            RAISE 'a subscription stays with its person and channel';
        END IF;
        SELECT array_agg(n.user_id), array_agg(n.channel_id), array_agg(n.active) INTO people, places, there
        FROM now_there n JOIN there_before b USING (user_id, channel_id) WHERE n.active <> b.active;
    END IF;
    IF people IS NOT NULL THEN
        PERFORM keep_times(ARRAY(SELECT DISTINCT unnest(people)), ARRAY(SELECT DISTINCT unnest(places)));
        PERFORM tell_flags(c.person, 'add', 'read', ARRAY(SELECT unread_in(c.person, c.channel))) FROM unnest(people, places, there) AS c(person, channel, inside) WHERE NOT c.inside;
        DELETE FROM read_ranges r USING unnest(people, places) AS c(person, channel) WHERE r.user_id = c.person AND r.place = c.channel * 2;
        INSERT INTO read_ranges SELECT c.person, c.channel * 2, 0, newest_number() FROM unnest(people, places, there) AS c(person, channel, inside)
        WHERE c.inside AND newest_number() > 0;
    END IF;
    RETURN NULL;
END;
$$;

-- Nothing is unread that its person can't read. So when a channel closes its history, what
-- they had marked from before they came, or from between two times, becomes read. The
-- update has locked the channel, so nobody comes, leaves or marks more as unread.
CREATE FUNCTION close_history() RETURNS trigger LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    one     record;
    changed bigint[];
BEGIN
    FOR one IN
        WITH times AS (
            SELECT t.user_id, coalesce(lag(t.until) OVER (PARTITION BY t.user_id ORDER BY t.after), 0) AS low, t.after AS high
            FROM channel_times t JOIN subscriptions s USING (user_id, channel_id) WHERE t.channel_id = NEW.channel_id AND s.active
            UNION ALL -- while an account is off, also what came before
            SELECT s.user_id, coalesce((SELECT max(t.until) FROM channel_times t WHERE t.user_id = s.user_id AND t.channel_id = s.channel_id), 0), o.newest
            FROM subscriptions s JOIN accounts_off o USING (user_id) WHERE s.channel_id = NEW.channel_id AND s.active
        ), ranges AS MATERIALIZED (
            SELECT r.user_id, r.first, r.last FROM read_ranges r JOIN subscriptions s ON s.user_id = r.user_id AND s.channel_id = NEW.channel_id AND s.active
            WHERE r.place = NEW.channel_id * 2
        ), gaps AS (
            SELECT user_id, last AS after, lead(first) OVER (PARTITION BY user_id ORDER BY first) AS before FROM ranges
            UNION ALL
            SELECT s.user_id, -1, min(r.first) FROM subscriptions s LEFT JOIN ranges r USING (user_id) WHERE s.channel_id = NEW.channel_id AND s.active GROUP BY s.user_id
        )
        SELECT t.user_id, array_agg(m.message_id) AS messages FROM times t
            JOIN gaps g ON g.user_id = t.user_id AND g.after < t.high AND coalesce(g.before, 9223372036854775807) > t.low
            JOIN messages m ON m.channel_id = NEW.channel_id AND m.message_id > g.after AND m.message_id < coalesce(g.before, 9223372036854775807)
                AND m.message_id <= t.high AND m.arrival > t.low AND m.arrival <= t.high
        WHERE t.high > t.low GROUP BY t.user_id ORDER BY t.user_id
    LOOP
        PERFORM lock_reading(one.user_id);
        changed := ARRAY(SELECT id FROM unnest(one.messages) AS id WHERE NOT in_a_range(one.user_id, NEW.channel_id * 2, id) ORDER BY id);
        IF changed <> '{}' THEN
            PERFORM add_to_ranges(one.user_id, changed);
            PERFORM tell_flags(one.user_id, 'add', 'read', changed);
        END IF;
    END LOOP;
    RETURN NULL;
END;
$$;
CREATE TRIGGER close_history AFTER UPDATE ON channels FOR EACH ROW
    WHEN (NEW.private AND NOT NEW.shared_history AND (NOT OLD.private OR OLD.shared_history)) EXECUTE FUNCTION close_history();

-- An account that comes back missed what was sent meanwhile. What was unread before
-- still is.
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
        DELETE FROM accounts_off o USING now_so n WHERE o.user_id = n.user_id AND n.user_id = ANY(people) AND n.active;
    END IF;
    RETURN NULL;
END;
$$;

-- Adapted from Zulip: zerver/actions/streams.py and zerver/actions/channel_folders.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: written for PostgreSQL. One comparison at the end of a
-- transaction makes all events about channels, whatever changed them.

ALTER TABLE events
    ADD COLUMN op        text,
    ADD COLUMN object_id bigint,   -- the channel or folder
    ADD COLUMN property  text,     -- what changed
    ADD COLUMN note      text,     -- what nobody can read later, such as an old name
    ADD COLUMN about     bigint[], -- who came or went, or the folders in their new order
    ADD COLUMN archived  boolean NOT NULL DEFAULT false, -- the channel was, then
    ADD COLUMN skipped   bigint[]; -- who doesn't get it, although public says so
COMMENT ON COLUMN events.public IS 'For a message: it came to a channel that was public. For others: everyone gets it who isn''t in skipped, which has the guests of that moment who don''t.';

-- Who was a guest when it happened. Later nobody knows that any more.
CREATE FUNCTION skip_guests() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.skipped := ARRAY(SELECT unnest(NEW.skipped) UNION SELECT user_id FROM users WHERE role = 600 AND user_id <> ALL(coalesce(NEW.people, '{}')) ORDER BY 1);
    RETURN NEW;
END;
$$;
CREATE TRIGGER skip_guests BEFORE INSERT ON events FOR EACH ROW WHEN (NEW.public AND NEW.kind NOT IN ('message', 'access')) EXECUTE FUNCTION skip_guests();

-- Which of these people know which of these channels, and are in them. It agrees with
-- channels_for, which asks for one person.
CREATE FUNCTION who_knows(persons bigint[], places bigint[])
RETURNS TABLE (person bigint, channel bigint, inside boolean) LANGUAGE sql STABLE AS $$
    -- From the groups of a channel down to their people, because they can be thousands.
    WITH RECURSIVE within(channel, id) AS (
        SELECT c.channel_id, g.group_id FROM channels c JOIN groups g ON g.group_id IN (c.can_add_subscribers_group, c.can_subscribe_group, c.can_administer_channel_group)
        WHERE c.channel_id = ANY(places) AND c.private AND NOT g.deactivated
        UNION SELECT w.channel, g.group_id FROM within w JOIN group_groups i ON i.group_id = w.id JOIN groups g ON g.group_id = i.inside WHERE NOT g.deactivated
    ), granted AS MATERIALIZED (
        SELECT DISTINCT w.channel, p.user_id FROM within w JOIN group_people p ON p.group_id = w.id WHERE p.user_id = ANY(persons)
    )
    SELECT u.user_id, c.channel_id, s.user_id IS NOT NULL
    FROM users u CROSS JOIN channels c
    LEFT JOIN subscriptions s ON s.channel_id = c.channel_id AND s.user_id = u.user_id AND s.active
    LEFT JOIN granted g ON g.channel = c.channel_id AND g.user_id = u.user_id
    WHERE u.user_id = ANY(persons) AND u.active AND c.channel_id = ANY(places)
        AND (s.user_id IS NOT NULL OR u.role <= 200 OR u.role <> 600 AND (NOT c.private OR g.user_id IS NOT NULL))
$$;

-- How things were before this transaction. Only one at a time gets here, and it leaves
-- the tables empty.
CREATE UNLOGGED TABLE watch (one boolean PRIMARY KEY CHECK (one));
CREATE UNLOGGED TABLE watched_channels (channel_id bigint PRIMARY KEY, before jsonb); -- null for a new one
CREATE UNLOGGED TABLE watched_people (person bigint PRIMARY KEY, guest boolean NOT NULL, active boolean NOT NULL);
CREATE UNLOGGED TABLE watched_pairs (
    person  bigint,
    channel bigint,
    knew    boolean NOT NULL,
    inside  boolean NOT NULL,
    PRIMARY KEY (person, channel)
);

-- Begins to watch. Most callers hold the lock already.
CREATE FUNCTION start_watch() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE 'who knows a channel only changes in a transaction that is read committed'; -- others see an old state here
    END IF;
    PERFORM pg_advisory_xact_lock(hashtext('account administration'));
    INSERT INTO watch VALUES (true) ON CONFLICT DO NOTHING;
END;
$$;

-- Notes who knows what right now. Only the first note about a person and a channel
-- counts. A trigger for a row runs before that row changes, and what an earlier row
-- of the same statement changed has been noted then. So the first note is always how
-- it was before.
CREATE FUNCTION note_pairs(persons bigint[], places bigint[]) RETURNS void LANGUAGE sql SET jit = off AS $$
    INSERT INTO watched_pairs
    SELECT p.person, c.channel, k.person IS NOT NULL, coalesce(k.inside, false)
    FROM (SELECT DISTINCT unnest(persons)) p(person) CROSS JOIN (SELECT DISTINCT unnest(places)) c(channel)
    LEFT JOIN who_knows(persons, places) k ON k.person = p.person AND k.channel = c.channel
    WHERE NOT EXISTS (SELECT FROM watched_pairs w WHERE w.person = p.person AND w.channel = c.channel)
    ON CONFLICT DO NOTHING
$$;

-- For whoever changes many at once. Without it the triggers do the same row by row.
CREATE FUNCTION watch_pairs(persons bigint[], places bigint[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM start_watch();
    PERFORM note_pairs(persons, places);
END;
$$;
CREATE OR REPLACE FUNCTION join_channels(people bigint[], channels bigint[], colors text[])
RETURNS TABLE (person bigint, channel bigint) LANGUAGE sql AS $$
    SELECT watch_pairs(people, channels);
    SELECT FROM channels c WHERE c.channel_id = ANY(channels) ORDER BY c.channel_id FOR NO KEY UPDATE;
    SELECT * FROM add_subscriptions(people, channels, colors);
$$;

-- The private channels that people know because of a group.
CREATE FUNCTION opened_by(wanted bigint) RETURNS bigint[] LANGUAGE sql STABLE AS $$
    WITH RECURSIVE around(id) AS (
        SELECT wanted UNION SELECT g.group_id FROM around a JOIN group_groups g ON g.inside = a.id
    )
    SELECT coalesce(array_agg(channel_id), '{}') FROM channels WHERE private AND (can_add_subscribers_group IN (SELECT id FROM around)
        OR can_subscribe_group IN (SELECT id FROM around) OR can_administer_channel_group IN (SELECT id FROM around))
$$;

-- The lock comes before those on the rows, and before anyone looks at what is
-- concerned. Otherwise two changes could wait for each other, or miss each other.
CREATE FUNCTION lock_changes() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('account administration'));
    RETURN NULL;
END;
$$;
CREATE TRIGGER a_lock BEFORE INSERT OR UPDATE ON channels FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock BEFORE INSERT OR DELETE OR UPDATE OF active ON subscriptions FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock BEFORE UPDATE OF role, active ON users FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock BEFORE UPDATE OF deactivated ON groups FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock BEFORE INSERT OR DELETE ON group_members FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock BEFORE INSERT OR DELETE ON group_groups FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();

CREATE FUNCTION watch_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM start_watch();
    IF TG_OP = 'INSERT' THEN
        INSERT INTO watched_channels VALUES (NEW.channel_id, NULL);
        RETURN NEW;
    END IF;
    INSERT INTO watched_channels VALUES (OLD.channel_id, to_jsonb(OLD)) ON CONFLICT DO NOTHING;
    IF (OLD.private, OLD.can_add_subscribers_group, OLD.can_subscribe_group, OLD.can_administer_channel_group)
        IS DISTINCT FROM (NEW.private, NEW.can_add_subscribers_group, NEW.can_subscribe_group, NEW.can_administer_channel_group)
        AND NOT EXISTS (SELECT FROM watched_channels WHERE channel_id = OLD.channel_id AND before IS NULL) THEN
        PERFORM note_pairs(ARRAY(SELECT user_id FROM users WHERE active), ARRAY[OLD.channel_id]);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER watch BEFORE INSERT OR UPDATE ON channels FOR EACH ROW EXECUTE FUNCTION watch_channel();

CREATE FUNCTION watch_subscription() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM watched_pairs WHERE person = coalesce(NEW.user_id, OLD.user_id) AND channel = coalesce(NEW.channel_id, OLD.channel_id)) THEN
        PERFORM watch_pairs(ARRAY[coalesce(NEW.user_id, OLD.user_id)], ARRAY[coalesce(NEW.channel_id, OLD.channel_id)]);
    END IF;
    RETURN coalesce(NEW, OLD);
END;
$$;
CREATE TRIGGER watch BEFORE INSERT OR DELETE ON subscriptions FOR EACH ROW EXECUTE FUNCTION watch_subscription();
CREATE TRIGGER watch_change BEFORE UPDATE ON subscriptions FOR EACH ROW WHEN (NEW.active <> OLD.active) EXECUTE FUNCTION watch_subscription();

CREATE FUNCTION watch_person() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM start_watch();
    INSERT INTO watched_people VALUES (OLD.user_id, OLD.role = 600, OLD.active) ON CONFLICT DO NOTHING;
    PERFORM note_pairs(ARRAY[OLD.user_id], ARRAY(SELECT channel_id FROM channels));
    IF NOT NEW.active THEN
        -- If they come back, their programs begin again. They may not hear what was in between.
        WITH theirs AS (SELECT name FROM event_queues WHERE user_id = OLD.user_id ORDER BY name FOR UPDATE)
        DELETE FROM event_queues q USING theirs WHERE q.name = theirs.name;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER watch BEFORE UPDATE ON users FOR EACH ROW WHEN (NEW.role <> OLD.role OR NEW.active <> OLD.active) EXECUTE FUNCTION watch_person();

-- A group: who is in it, what is inside it, or whether it's in use.
CREATE FUNCTION watch_group() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    places bigint[];
    persons bigint[];
BEGIN
    places := opened_by(CASE TG_OP WHEN 'DELETE' THEN OLD.group_id ELSE NEW.group_id END);
    IF places <> '{}' THEN
        IF TG_TABLE_NAME = 'group_members' THEN
            persons := ARRAY[CASE TG_OP WHEN 'DELETE' THEN OLD.user_id ELSE NEW.user_id END];
        ELSIF TG_TABLE_NAME = 'group_groups' THEN
            persons := ARRAY(SELECT user_id FROM group_people WHERE group_id IN (SELECT groups_within(CASE TG_OP WHEN 'DELETE' THEN OLD.inside ELSE NEW.inside END)));
        ELSE
            persons := ARRAY(SELECT user_id FROM group_people WHERE group_id IN (SELECT groups_within(NEW.group_id)));
        END IF;
        PERFORM start_watch();
        PERFORM note_pairs(persons, places);
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER watch BEFORE INSERT OR DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION watch_group();
CREATE TRIGGER watch BEFORE INSERT OR DELETE ON group_groups FOR EACH ROW EXECUTE FUNCTION watch_group();
CREATE TRIGGER watch BEFORE UPDATE ON groups FOR EACH ROW WHEN (NEW.deactivated <> OLD.deactivated) EXECUTE FUNCTION watch_group();

-- What older programs know instead of can_send_message_group.
CREATE FUNCTION post_policy(who bigint) RETURNS integer LANGUAGE sql STABLE AS $$
    SELECT coalesce((SELECT CASE name WHEN 'role:administrators' THEN 2 WHEN 'role:fullmembers' THEN 3 WHEN 'role:moderators' THEN 4 END
        FROM groups WHERE group_id = who AND system), 1)
$$;

-- At the end of the transaction: what is different now, in an order in which programs
-- always know a channel before they hear of anything in it.
-- Compiling this statement takes seconds, and running it milliseconds.
CREATE FUNCTION tell_channels() RETURNS trigger LANGUAGE plpgsql SET jit = off AS $$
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
CREATE CONSTRAINT TRIGGER tell AFTER INSERT ON watch DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION tell_channels();

-- What someone sets for themselves doesn't wait for other changes.
CREATE FUNCTION tell_own_settings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO events (kind, op, object_id, property, people)
    SELECT 'subscription', 'update', NEW.channel_id, p.name, ARRAY[NEW.user_id]
    FROM (VALUES (1, 'in_home_view', 'muted'), (2, 'is_muted', 'muted'), (3, 'pin_to_top', 'pinned'), (4, 'color', 'color'),
        (5, 'desktop_notifications', 'desktop_notifications'), (6, 'audible_notifications', 'audible_notifications'), (7, 'push_notifications', 'push_notifications'),
        (8, 'email_notifications', 'email_notifications'), (9, 'wildcard_mentions_notify', 'wildcard_mentions_notify')) p(n, name, field)
    WHERE to_jsonb(NEW)->p.field <> to_jsonb(OLD)->p.field ORDER BY p.n;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_own_settings AFTER UPDATE ON subscriptions FOR EACH ROW WHEN (NEW.active AND OLD.active AND NEW IS DISTINCT FROM OLD) EXECUTE FUNCTION tell_own_settings();

-- Everyone sees all folders, guests too.
CREATE FUNCTION tell_folder() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    everyone CONSTANT bigint[] := ARRAY(SELECT user_id FROM users WHERE active AND role = 600);
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO events (kind, op, object_id, public, people) VALUES ('channel_folder', 'add', NEW.folder_id, true, everyone);
        RETURN NULL;
    END IF;
    INSERT INTO events (kind, op, object_id, property, public, people)
    SELECT 'channel_folder', 'update', NEW.folder_id, p.name, true, everyone
    FROM (VALUES (1, 'name', NEW.name <> OLD.name), (2, 'description', NEW.description <> OLD.description), (3, 'is_archived', NEW.archived <> OLD.archived)) p(n, name, changed)
    WHERE p.changed ORDER BY p.n;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell AFTER INSERT OR UPDATE ON channel_folders FOR EACH ROW EXECUTE FUNCTION tell_folder();
CREATE FUNCTION tell_folder_order() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM now_so n JOIN so_before b USING (folder_id) WHERE n.place <> b.place) THEN
        -- As it is now: a later one may have folders that programs don't know yet.
        INSERT INTO events (kind, op, about, public, people) VALUES ('channel_folder', 'reorder', ARRAY(SELECT folder_id FROM channel_folders ORDER BY place, folder_id), true,
            ARRAY(SELECT user_id FROM users WHERE active AND role = 600));
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_order AFTER UPDATE ON channel_folders REFERENCING OLD TABLE AS so_before NEW TABLE AS now_so FOR EACH STATEMENT EXECUTE FUNCTION tell_folder_order();

-- Who gets an event that isn't a message, as things are now: these people, and if
-- members is true, also everyone who wasn't skipped. hidden means that the
-- channel is archived, or was when it happened.
CREATE FUNCTION told_about(e events) RETURNS TABLE (people bigint[], members boolean, hidden boolean) LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN e.kind NOT IN ('stream', 'subscription') OR e.op IN ('delete', 'remove') THEN e.people
        -- It was public then.
        WHEN e.public AND c.private THEN ARRAY(SELECT k.person FROM who_knows(ARRAY(SELECT user_id FROM users WHERE active), ARRAY[e.object_id]) k
            WHERE k.person <> ALL(coalesce(e.skipped, '{}')))
        ELSE ARRAY(SELECT k.person FROM who_knows(e.people, ARRAY[e.object_id]) k)
        END, e.public AND NOT coalesce(c.private, false), e.archived OR coalesce(c.archived, false)
    FROM (SELECT) one LEFT JOIN channels c ON c.channel_id = e.object_id AND e.kind IN ('stream', 'subscription')
$$;

-- The same for one person and up to most events after a place.
CREATE FUNCTION told_about_since(person bigint, since bigint, most bigint)
RETURNS TABLE (place bigint, row_id bigint, kind text, op text, object_id bigint, property text, note text, about bigint[], public boolean, hidden boolean) LANGUAGE sql STABLE AS $$
    WITH known AS MATERIALIZED (SELECT f.channel_id, c.archived FROM channels_for(person) f JOIN channels c USING (channel_id))
    SELECT e.place, e.row_id, e.kind, e.op, e.object_id, e.property, e.note, e.about, e.public, e.archived OR coalesce(k.archived, false)
    FROM (SELECT * FROM events l WHERE l.place > since ORDER BY l.place LIMIT most) e
    JOIN users u ON u.user_id = person AND u.active
    LEFT JOIN known k ON k.channel_id = e.object_id AND e.kind IN ('stream', 'subscription')
    WHERE e.kind NOT IN ('message', 'access')
        AND (person = ANY(e.people) OR e.public AND (e.kind <> 'default_streams' OR u.role <> 600)) AND person <> ALL(coalesce(e.skipped, '{}'))
        AND (e.kind NOT IN ('stream', 'subscription') OR e.op IN ('delete', 'remove') OR k.channel_id IS NOT NULL)
    ORDER BY e.place
$$;

-- Adapted from Zulip: zerver/models/streams.py, zerver/models/channel_folders.py,
-- zerver/lib/streams.py and zerver/lib/stream_color.py, commit
-- 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: written for PostgreSQL alone, with one query for who sees
-- a channel.

-- Channels, who is in them, and folders to sort them.
CREATE TABLE channel_folders (
    folder_id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    description text NOT NULL DEFAULT '' CHECK (length(description) <= 1024),
    place       integer NOT NULL DEFAULT 0,
    creator_id  bigint REFERENCES users ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    archived    boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX channel_folders_name ON channel_folders (lower(name)) WHERE NOT archived;

CREATE TABLE channels (
    channel_id     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    description    text NOT NULL DEFAULT '' CHECK (length(description) <= 1024),
    creator_id     bigint REFERENCES users ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    archived       boolean NOT NULL DEFAULT false,
    private        boolean NOT NULL DEFAULT false,
    -- Whether someone in it reads what was written before they joined.
    shared_history boolean NOT NULL DEFAULT true,
    -- Whether new accounts start in it.
    is_default     boolean NOT NULL DEFAULT false,
    default_push   boolean NOT NULL DEFAULT false,
    topics_policy  text NOT NULL DEFAULT 'inherit' CHECK (topics_policy IN ('inherit', 'allow_empty_topic', 'disable_empty_topic', 'empty_topic_only')),
    folder_id      bigint REFERENCES channel_folders,
    -- Who may do what: a group, with or without a name.
    can_add_subscribers_group              bigint NOT NULL REFERENCES groups,
    can_administer_channel_group           bigint NOT NULL REFERENCES groups,
    can_create_topic_group                 bigint NOT NULL REFERENCES groups,
    can_delete_any_message_group           bigint NOT NULL REFERENCES groups,
    can_delete_own_message_group           bigint NOT NULL REFERENCES groups,
    can_move_messages_out_of_channel_group bigint NOT NULL REFERENCES groups,
    can_move_messages_within_channel_group bigint NOT NULL REFERENCES groups,
    can_remove_subscribers_group           bigint NOT NULL REFERENCES groups,
    can_resolve_topics_group               bigint NOT NULL REFERENCES groups,
    can_send_message_group                 bigint NOT NULL REFERENCES groups,
    can_subscribe_group                    bigint NOT NULL REFERENCES groups,
    CHECK (private OR shared_history),
    CHECK (NOT is_default OR NOT private AND NOT archived)
);
CREATE UNIQUE INDEX channels_name ON channels (lower(name));
CREATE INDEX channels_folder ON channels (folder_id);

-- Leaving a channel keeps the row, for the color and settings of someone who
-- comes back. Someone whose account is turned off stays in theirs.
CREATE TABLE subscriptions (
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    active     boolean NOT NULL DEFAULT true,
    color      text NOT NULL,
    muted      boolean NOT NULL DEFAULT false,
    pinned     boolean NOT NULL DEFAULT false,
    -- Without a value, the person's own setting for all channels counts.
    desktop_notifications    boolean,
    audible_notifications    boolean,
    push_notifications       boolean,
    email_notifications      boolean,
    wildcard_mentions_notify boolean,
    PRIMARY KEY (user_id, channel_id)
);
CREATE INDEX subscriptions_channel ON subscriptions (channel_id) WHERE active;

-- Every group that someone is in, directly or through others. is_in_group asks the
-- same, so there is one answer.
CREATE FUNCTION groups_around(person bigint) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    WITH RECURSIVE around(id) AS (
        SELECT group_id FROM group_people JOIN groups USING (group_id) WHERE user_id = person AND NOT deactivated
        UNION SELECT g.group_id FROM around a JOIN group_groups g ON g.inside = a.id JOIN groups USING (group_id) WHERE NOT deactivated
    ) SELECT id FROM around
$$;
CREATE OR REPLACE FUNCTION is_in_group(person bigint, top bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM groups_around(person) AS id WHERE id = top)
$$;

-- The one answer to "which channels does this person know of": the name, the
-- settings and who is in it. can_open says whether they may also join it and read
-- it as far as its history allows. Nothing else should decide that. Archived ones
-- are there too.
CREATE FUNCTION channels_for(person bigint)
RETURNS TABLE (channel_id bigint, subscribed boolean, can_open boolean, administers boolean) LANGUAGE sql STABLE AS $$
    WITH me AS MATERIALIZED (
        SELECT role, ARRAY(SELECT groups_around(person)) AS groups FROM users WHERE user_id = person AND active
    ), seen AS (
        SELECT c.channel_id, s.user_id IS NOT NULL AS subscribed,
            s.user_id IS NOT NULL OR me.role <> 600 AND (NOT c.private OR c.can_add_subscribers_group = ANY(me.groups) OR c.can_subscribe_group = ANY(me.groups)) AS can_open,
            me.role <= 200 OR me.role <> 600 AND c.can_administer_channel_group = ANY(me.groups) AS administers
        FROM me CROSS JOIN channels c
        LEFT JOIN subscriptions s ON s.channel_id = c.channel_id AND s.user_id = person AND s.active
    )
    SELECT * FROM seen WHERE can_open OR administers
$$;

-- Whether someone may add others to a channel. Members may add people to every
-- channel that they can open, until W4 has the setting.
CREATE FUNCTION can_add_to_channel(person bigint, wanted bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM channels_for(person) f JOIN channels c USING (channel_id) JOIN users u ON u.user_id = person
        WHERE f.channel_id = wanted AND f.can_open AND u.role <> 600
            AND (f.administers OR is_in_group(person, system_group('role:members')) OR is_in_group(person, c.can_add_subscribers_group)))
$$;

-- Whether someone may take others out of a channel.
CREATE FUNCTION can_remove_from_channel(person bigint, wanted bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM channels_for(person) f JOIN channels c USING (channel_id) JOIN users u ON u.user_id = person
        WHERE f.channel_id = wanted AND u.role <> 600 AND (f.administers OR is_in_group(person, c.can_remove_subscribers_group)))
$$;

-- Puts each of the people in each of the channels, and returns who wasn't in which.
-- colors belong to the channels, and are for those who weren't in one before. The
-- others get the first ones that they don't use yet.
CREATE FUNCTION join_channels(people bigint[], channels bigint[], colors text[])
RETURNS TABLE (person bigint, channel bigint) LANGUAGE sql AS $$
    WITH wanted AS (
        SELECT channel_id, min(color) AS color FROM unnest(channels, colors) AS w(channel_id, color) GROUP BY channel_id
    ), returned AS (
        UPDATE subscriptions s SET active = true FROM wanted w
        WHERE s.user_id = ANY(people) AND s.channel_id = w.channel_id AND NOT s.active
        RETURNING s.user_id, s.channel_id
    ), palette AS (
        SELECT color, n FROM unnest(ARRAY[
        '#76ce90', '#fae589', '#a6c7e5', '#e79ab5', '#bfd56f', '#f4ae55', '#b0a5fd', '#addfe5',
        '#f5ce6e', '#c2726a', '#94c849', '#bd86e5', '#ee7e4a', '#a6dcbf', '#95a5fd', '#53a063',
        '#9987e1', '#e4523d', '#c2c2c2', '#4f8de4', '#c6a8ad', '#e7cc4d', '#c8bebf', '#a47462']) WITH ORDINALITY AS p(color, n)
    ), persons AS (
        SELECT DISTINCT user_id FROM unnest(people) AS user_id
    ), missing AS (
        SELECT p.user_id, w.channel_id, w.color, row_number() OVER (PARTITION BY p.user_id, w.color IS NULL ORDER BY w.channel_id) AS place
        FROM persons p CROSS JOIN wanted w
        WHERE NOT EXISTS (SELECT FROM subscriptions s WHERE s.user_id = p.user_id AND s.channel_id = w.channel_id)
    ), free AS (
        SELECT p.user_id, c.color, row_number() OVER (PARTITION BY p.user_id ORDER BY c.n) AS place
        FROM persons p CROSS JOIN palette c
        WHERE NOT EXISTS (SELECT FROM subscriptions s WHERE s.user_id = p.user_id AND lower(s.color) = c.color)
            AND NOT EXISTS (SELECT FROM missing m WHERE m.user_id = p.user_id AND lower(m.color) = c.color)
    ), added AS (
        INSERT INTO subscriptions (user_id, channel_id, color, push_notifications)
        SELECT m.user_id, m.channel_id, coalesce(m.color, f.color, (SELECT color FROM palette WHERE n = m.channel_id % 24 + 1)), CASE WHEN c.default_push THEN true END
        FROM missing m JOIN channels c USING (channel_id) LEFT JOIN free f ON f.user_id = m.user_id AND f.place = m.place
        ON CONFLICT DO NOTHING RETURNING user_id, channel_id
    ) SELECT * FROM returned UNION ALL SELECT * FROM added
$$;

-- Every new account goes through this.
CREATE FUNCTION join_default_channels(people bigint[]) RETURNS void LANGUAGE sql AS $$
    SELECT join_channels(people, (SELECT array_agg(channel_id) FROM channels WHERE is_default), NULL)
$$;

-- The first channel, with everyone who has an account. Someone whose account is
-- turned off is in it when they come back, as if it had always been there.
INSERT INTO channels (name, description, is_default,
    can_add_subscribers_group, can_administer_channel_group, can_create_topic_group, can_delete_any_message_group, can_delete_own_message_group, can_move_messages_out_of_channel_group, can_move_messages_within_channel_group, can_remove_subscribers_group, can_resolve_topics_group, can_send_message_group, can_subscribe_group)
SELECT 'general', 'For everyone', true,
    system_group('role:nobody'), system_group('role:nobody'), system_group('role:everyone'), system_group('role:nobody'), system_group('role:nobody'), system_group('role:nobody'), system_group('role:nobody'), system_group('role:administrators'), system_group('role:nobody'), system_group('role:everyone'), system_group('role:nobody');
SELECT join_default_channels(ARRAY(SELECT user_id FROM users WHERE bot_type IS NULL));

CREATE OR REPLACE FUNCTION append_audit(section text, kind text, operation text, previous jsonb, current_values jsonb, hidden text[], joined text)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    item jsonb := coalesce(current_values, previous);
    object_key text := item->>'id';
    label text := audit_label(item->>'name');
    verb text := CASE WHEN operation = 'UPDATE' THEN 'changed'
        WHEN joined IS NULL THEN CASE operation WHEN 'INSERT' THEN 'created' ELSE 'deleted' END
        WHEN operation = 'INSERT' THEN 'added' ELSE 'removed' END;
    delta jsonb;
BEGIN
    IF joined = 'group_id' THEN
        label := audit_label((SELECT name FROM groups WHERE group_id = object_key::bigint));
    ELSIF joined = 'user_id' THEN
        label := audit_label((SELECT display_name FROM users WHERE user_id = object_key::bigint));
    ELSIF joined = 'channel_id' THEN
        label := audit_label((SELECT name FROM channels WHERE channel_id = object_key::bigint));
    END IF;
    IF operation = 'UPDATE' THEN
        IF previous->'active' IS DISTINCT FROM item->'active' THEN
            verb := CASE WHEN (item->>'active')::boolean THEN 'enabled' ELSE 'disabled' END;
        ELSIF previous->'role' IS DISTINCT FROM item->'role' THEN
            -- A smaller number may do more.
            verb := CASE WHEN (item->>'role')::integer < (previous->>'role')::integer THEN 'promoted' ELSE 'demoted' END;
        ELSIF 'password' = ANY(hidden) THEN
            verb := 'passwordSet';
        END IF;
    END IF;
    SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object('fieldName', field,
        'changedFrom', audit_label(before_value), 'changedTo', audit_label(after_value))) ORDER BY field) INTO delta
    FROM (
        SELECT key AS field, previous->>key AS before_value, current_values->>key AS after_value
        FROM jsonb_object_keys(item) AS key
        WHERE key <> 'id' AND previous->>key IS DISTINCT FROM current_values->>key
        UNION ALL
        SELECT field, NULL, NULL FROM unnest(hidden) AS field WHERE field IS NOT NULL
    ) AS differences;
    IF delta IS NULL AND operation = 'UPDATE' THEN RETURN; END IF;
    INSERT INTO audit_entries (actor, actor_name, origin, category, action, object_type, object_id, object_name, changes)
    VALUES (current_setting('whisperwell.actor'), audit_label(current_setting('whisperwell.actor_name')),
        current_setting('whisperwell.origin'), section, verb, kind, object_key, coalesce(label, ''), coalesce(delta, '[]'));
END;
$$;

CREATE FUNCTION audit_channel(c channels) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('id', c.channel_id, 'name', c.name, 'description', nullif(c.description, ''), 'active', NOT c.archived,
        'private', c.private, 'shared_history', c.shared_history, 'is_default', c.is_default, 'default_push', c.default_push,
        'topics_policy', c.topics_policy, 'folder', (SELECT f.folder_id || ' ' || f.name FROM channel_folders f WHERE f.folder_id = c.folder_id),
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

CREATE FUNCTION audit_channels() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('channels', 'channels', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN audit_channel(OLD) END,
            CASE WHEN TG_OP <> 'DELETE' THEN audit_channel(NEW) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON channels
    FOR EACH ROW EXECUTE FUNCTION audit_channels();

-- Who is in a channel. A person's own color and settings aren't recorded.
CREATE FUNCTION audit_subscriptions() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        IF NEW.active AND (TG_OP = 'INSERT' OR NOT OLD.active) THEN
            PERFORM append_audit('channels', 'subscriptions', 'INSERT', NULL,
                jsonb_build_object('id', NEW.channel_id, 'user_id', NEW.user_id), NULL, 'channel_id');
        ELSIF TG_OP = 'UPDATE' AND OLD.active AND NOT NEW.active THEN
            PERFORM append_audit('channels', 'subscriptions', 'DELETE',
                jsonb_build_object('id', NEW.channel_id, 'user_id', NEW.user_id), NULL, NULL, 'channel_id');
        END IF;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR UPDATE OF active ON subscriptions
    FOR EACH ROW EXECUTE FUNCTION audit_subscriptions();

CREATE FUNCTION audit_channel_folders() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('channels', 'channel_folders', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.folder_id, 'name', OLD.name, 'description', nullif(OLD.description, ''), 'place', OLD.place, 'active', NOT OLD.archived) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.folder_id, 'name', NEW.name, 'description', nullif(NEW.description, ''), 'place', NEW.place, 'active', NOT NEW.archived) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON channel_folders
    FOR EACH ROW EXECUTE FUNCTION audit_channel_folders();

-- Adapted from Zulip: zerver/actions/users.py, zerver/actions/create_user.py,
-- zerver/actions/user_settings.py, zerver/actions/user_groups.py,
-- zerver/actions/realm_settings.py and zerver/lib/invites.py, commit
-- 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: written for PostgreSQL, as triggers. Programs also hear when
-- a role changes whose address someone may see.

-- Which version of the server the programs know, and since when it runs.
ALTER TABLE event_log
    ADD COLUMN version text,
    ADD COLUMN since   timestamptz NOT NULL DEFAULT now();

-- Everyone gets it, guests too.
CREATE FUNCTION tell_everyone(kind text, op text, object_id bigint, property text DEFAULT NULL, note text DEFAULT NULL) RETURNS void LANGUAGE sql AS $$
    INSERT INTO events (kind, op, object_id, property, note, public, people)
    VALUES (kind, op, object_id, property, note, true, ARRAY(SELECT user_id FROM users WHERE active AND role = 600))
$$;

-- Whether someone with this role sees an address with this visibility: everyone (1),
-- members (2), administrators (3), nobody (4) and moderators (5).
CREATE FUNCTION sees_address(role integer, visibility integer) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce(visibility = ANY(CASE WHEN role <= 200 THEN '{1,2,3,5}'::int[] WHEN role = 300 THEN '{1,2,5}' WHEN role = 400 THEN '{1,2}' ELSE '{1}' END), false)
$$;

-- People. What is written about one person has their row locked, so its order is right.
CREATE FUNCTION tell_person() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    concerned bigint[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM tell_everyone('realm_user', 'add', NEW.user_id);
        RETURN NULL;
    END IF;
    IF NEW.display_name <> OLD.display_name THEN
        PERFORM tell_everyone('realm_user', 'update', NEW.user_id, 'full_name');
    END IF;
    IF (NEW.email::text, NEW.email_visibility) IS DISTINCT FROM (OLD.email::text, OLD.email_visibility) THEN
        -- Whoever sees it, and whoever doesn't any more.
        concerned := ARRAY(SELECT u.user_id FROM users u WHERE u.active AND CASE WHEN u.user_id = NEW.user_id THEN NEW.email::text <> OLD.email::text
            WHEN NEW.email::text <> OLD.email::text THEN sees_address(u.role, NEW.email_visibility) OR sees_address(u.role, OLD.email_visibility)
            ELSE sees_address(u.role, NEW.email_visibility) <> sees_address(u.role, OLD.email_visibility) END ORDER BY 1);
        IF concerned <> '{}' THEN
            INSERT INTO events (kind, op, property, about, people) VALUES ('realm_user', 'update', 'delivery_email', ARRAY[NEW.user_id], concerned);
        END IF;
        IF 1 IN (NEW.email_visibility, OLD.email_visibility) THEN
            PERFORM tell_everyone('realm_user', 'update', NEW.user_id, 'new_email');
        END IF;
    END IF;
    IF NEW.time_zone <> OLD.time_zone THEN
        PERFORM tell_everyone('realm_user', 'update', NEW.user_id, 'timezone');
    END IF;
    IF NEW.bot_owner_id IS DISTINCT FROM OLD.bot_owner_id THEN
        PERFORM tell_everyone('realm_user', 'update', NEW.user_id, 'bot_owner_id');
    END IF;
    IF NEW.role <> OLD.role THEN
        PERFORM tell_everyone('realm_user', 'update', NEW.user_id, 'role');
        -- They see other addresses now, or fewer. An event is about 200 of them at most.
        INSERT INTO events (kind, op, property, about, people)
        SELECT 'realm_user', 'update', 'delivery_email', array_agg(user_id ORDER BY user_id), ARRAY[NEW.user_id]
        FROM (SELECT user_id, (row_number() OVER (ORDER BY user_id) - 1) / 200 AS part FROM users
            WHERE server_bot IS NULL AND user_id <> NEW.user_id AND sees_address(NEW.role, email_visibility) <> sees_address(OLD.role, email_visibility)) p
        GROUP BY part ORDER BY part;
    END IF;
    RETURN NULL; -- tell_groups tells whether the account is on
END;
$$;
CREATE TRIGGER tell_new AFTER INSERT ON users FOR EACH ROW WHEN (NEW.server_bot IS NULL) EXECUTE FUNCTION tell_person();
CREATE TRIGGER tell AFTER UPDATE OF display_name, email, email_visibility, time_zone, bot_owner_id, role ON users
    FOR EACH ROW WHEN (NEW.server_bot IS NULL) EXECUTE FUNCTION tell_person();

-- Groups are compared at the end of the transaction, as channels are, with notes of how
-- it was before. Only the first note counts.
CREATE UNLOGGED TABLE watched_groups (group_id bigint PRIMARY KEY, before jsonb); -- NULL if it's new
CREATE UNLOGGED TABLE watched_members (person bigint, group_id bigint, was boolean NOT NULL, PRIMARY KEY (person, group_id));
CREATE UNLOGGED TABLE watched_inside (group_id bigint, inside bigint, was boolean NOT NULL, PRIMARY KEY (group_id, inside));
CREATE UNLOGGED TABLE watched_inviters (person bigint PRIMARY KEY);

CREATE TRIGGER a_lock_new BEFORE INSERT ON users FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
-- Who sees an address depends on two rows: who may see it, and the role of the reader.
CREATE TRIGGER a_lock_address BEFORE UPDATE OF email, email_visibility ON users FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock_all BEFORE INSERT OR UPDATE ON groups FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();
CREATE TRIGGER a_lock BEFORE INSERT OR UPDATE OF status ON invitations FOR EACH STATEMENT EXECUTE FUNCTION lock_changes();

-- Somebody new, or with another role or account: all groups that this can change.
CREATE FUNCTION watch_groups_of() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM start_watch();
    INSERT INTO watched_members
    SELECT NEW.user_id, g.group_id, TG_OP = 'UPDATE' AND EXISTS (SELECT FROM group_people p WHERE p.group_id = g.group_id AND p.user_id = NEW.user_id)
    FROM groups g WHERE g.system OR g.group_id IN (SELECT m.group_id FROM group_members m WHERE m.user_id = NEW.user_id)
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$;
CREATE TRIGGER watch_groups_new AFTER INSERT ON users FOR EACH ROW WHEN (NEW.server_bot IS NULL) EXECUTE FUNCTION watch_groups_of();
CREATE TRIGGER watch_groups BEFORE UPDATE ON users FOR EACH ROW WHEN (NEW.role <> OLD.role OR NEW.active <> OLD.active) EXECUTE FUNCTION watch_groups_of();

CREATE FUNCTION watch_member() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    changed group_members := CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
BEGIN
    PERFORM start_watch();
    INSERT INTO watched_members VALUES (changed.user_id, changed.group_id,
        EXISTS (SELECT FROM group_people p WHERE p.group_id = changed.group_id AND p.user_id = changed.user_id)) ON CONFLICT DO NOTHING;
    RETURN changed;
END;
$$;
CREATE TRIGGER watch_member BEFORE INSERT OR DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION watch_member();

CREATE FUNCTION watch_inside() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    changed group_groups := CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
BEGIN
    PERFORM start_watch();
    INSERT INTO watched_inside VALUES (changed.group_id, changed.inside,
        EXISTS (SELECT FROM group_groups g WHERE g.group_id = changed.group_id AND g.inside = changed.inside)) ON CONFLICT DO NOTHING;
    RETURN changed;
END;
$$;
CREATE TRIGGER watch_inside BEFORE INSERT OR DELETE ON group_groups FOR EACH ROW EXECUTE FUNCTION watch_inside();

CREATE FUNCTION watch_named_group() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM start_watch();
    INSERT INTO watched_groups VALUES (NEW.group_id, CASE WHEN TG_OP = 'UPDATE' THEN to_jsonb(OLD) END) ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$;
CREATE TRIGGER watch_new AFTER INSERT ON groups FOR EACH ROW WHEN (NEW.name IS NOT NULL) EXECUTE FUNCTION watch_named_group();
CREATE TRIGGER watch_named BEFORE UPDATE ON groups FOR EACH ROW WHEN (NEW.name IS NOT NULL AND NEW IS DISTINCT FROM OLD) EXECUTE FUNCTION watch_named_group();

CREATE FUNCTION watch_invitation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM start_watch();
    INSERT INTO watched_inviters VALUES (NEW.invited_by) ON CONFLICT DO NOTHING;
    RETURN NULL;
END;
$$;
CREATE TRIGGER watch_new AFTER INSERT ON invitations FOR EACH ROW EXECUTE FUNCTION watch_invitation();
CREATE TRIGGER watch AFTER UPDATE ON invitations FOR EACH ROW WHEN (NEW.status <> OLD.status) EXECUTE FUNCTION watch_invitation();

-- Who is in a group that begins or comes back. It's saved, because programs that hear of
-- it later also hear what changed since. For one that comes back, it's how it was before
-- this transaction: the changes follow as events of their own.
CREATE FUNCTION who_is_inside(wanted bigint, is_new boolean) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object(
        'members', ARRAY(
            SELECT user_id FROM group_people p WHERE group_id = wanted
                AND (is_new OR NOT EXISTS (SELECT FROM watched_members w WHERE w.group_id = wanted AND w.person = p.user_id AND NOT w.was))
            UNION SELECT w.person FROM watched_members w JOIN users u ON u.user_id = w.person
                WHERE NOT is_new AND w.group_id = wanted AND w.was AND u.active ORDER BY 1),
        'direct_subgroup_ids', ARRAY(
            SELECT inside FROM group_groups i WHERE group_id = wanted
                AND (is_new OR NOT EXISTS (SELECT FROM watched_inside w WHERE w.group_id = wanted AND w.inside = i.inside AND NOT w.was))
            UNION SELECT w.inside FROM watched_inside w WHERE NOT is_new AND w.group_id = wanted AND w.was ORDER BY 1))::text
$$;

-- At the end of the transaction, before tell_channels: a channel can name a new group.
CREATE FUNCTION tell_groups() RETURNS trigger LANGUAGE plpgsql SET jit = off AS $$
DECLARE
    everyone CONSTANT bigint[] := ARRAY(SELECT user_id FROM users WHERE active AND role = 600);
BEGIN
    -- Before the groups, because programs take someone out of them if the account ends.
    INSERT INTO events (kind, op, object_id, property, note, public, people)
    SELECT 'realm_user', 'update', u.user_id, 'is_active', u.active::text, true, everyone
    FROM watched_people p JOIN users u ON u.user_id = p.person WHERE u.active <> p.active AND u.server_bot IS NULL ORDER BY u.user_id;

    WITH new AS (
        SELECT group_id FROM watched_groups WHERE before IS NULL
    ), back AS (
        -- A setting that names people shows only those whose account is on. If one is
        -- turned off, programs take the person out of everything by themselves.
        SELECT m.group_id FROM watched_people p JOIN users u ON u.user_id = p.person JOIN group_members m ON m.user_id = p.person
            JOIN groups g ON g.group_id = m.group_id WHERE u.active AND NOT p.active AND g.name IS NULL
    ), members AS (
        SELECT w.group_id, n.now, array_agg(w.person ORDER BY w.person) AS about
        FROM watched_members w JOIN groups g ON g.group_id = w.group_id AND g.name IS NOT NULL JOIN users u ON u.user_id = w.person
            CROSS JOIN LATERAL (SELECT EXISTS (SELECT FROM group_people p WHERE p.group_id = w.group_id AND p.user_id = w.person) AS now) n
        WHERE w.was <> n.now AND u.active AND w.group_id NOT IN (SELECT group_id FROM new) GROUP BY w.group_id, n.now
    ), inside AS (
        SELECT w.group_id, n.now, array_agg(w.inside ORDER BY w.inside) AS about
        FROM watched_inside w JOIN groups g ON g.group_id = w.group_id AND g.name IS NOT NULL
            CROSS JOIN LATERAL (SELECT EXISTS (SELECT FROM group_groups i WHERE i.group_id = w.group_id AND i.inside = w.inside) AS now) n
        WHERE w.was <> n.now AND w.group_id NOT IN (SELECT group_id FROM new) GROUP BY w.group_id, n.now
    ), changed AS (
        SELECT g.group_id, s.key AS property, 2 AS n FROM watched_groups w JOIN groups g USING (group_id) CROSS JOIN LATERAL jsonb_each_text(to_jsonb(g)) s
        WHERE w.before IS NOT NULL AND s.value IS DISTINCT FROM w.before->>s.key AND (s.key IN ('name', 'description', 'deactivated') OR s.key LIKE 'can\_%\_group')
        UNION SELECT g.group_id, s.key, 6 FROM groups g CROSS JOIN LATERAL jsonb_each_text(to_jsonb(g)) s
        WHERE g.name IS NOT NULL AND s.key LIKE 'can\_%\_group' AND s.value::bigint IN (SELECT group_id FROM back) AND g.group_id NOT IN (SELECT group_id FROM new)
    ), found AS (
        -- In the order in which Zulip sends them.
        SELECT 1 AS n, 0 AS m, 'user_group' AS kind, 'add' AS op, group_id, NULL AS property, who_is_inside(group_id, true) AS note, NULL::bigint[] AS about FROM new
        -- Some programs forgot a group that was turned off, and hear of it again before the rest.
        UNION ALL SELECT CASE WHEN c.property <> 'deactivated' THEN c.n WHEN g.deactivated THEN 7 ELSE 1 END, CASE c.property WHEN 'name' THEN 0 WHEN 'description' THEN 1 ELSE 2 END, 'user_group', 'update', c.group_id, c.property,
            CASE WHEN c.property = 'deactivated' AND NOT g.deactivated THEN who_is_inside(group_id, false) WHEN g.deactivated THEN 'deactivated' END, NULL FROM changed c JOIN groups g USING (group_id)
        UNION ALL SELECT 3, CASE WHEN now THEN 0 ELSE 1 END, 'user_group', CASE WHEN now THEN 'add_subgroups' ELSE 'remove_subgroups' END, group_id, NULL, NULL, about FROM inside
        UNION ALL SELECT CASE WHEN g.name = 'role:fullmembers' THEN 5 ELSE 4 END, CASE WHEN g.system = m.now THEN 1 ELSE 0 END, 'user_group', CASE WHEN m.now THEN 'add_members' ELSE 'remove_members' END, m.group_id, NULL, NULL, m.about
            FROM members m JOIN groups g USING (group_id)
        UNION ALL SELECT 8, 0, 'realm', 'update_dict', NULL, s.key, NULL, NULL FROM permissions p CROSS JOIN LATERAL jsonb_each_text(to_jsonb(p)) s
            WHERE s.key <> 'id' AND s.value::bigint IN (SELECT group_id FROM back)
    )
    INSERT INTO events (kind, op, object_id, property, note, about, public, people)
    SELECT kind, op, group_id, property, note, about, true, everyone FROM found ORDER BY n, m, group_id, property;

    INSERT INTO events (kind, people)
    SELECT 'invites_changed', array_agg(user_id ORDER BY user_id) FROM users
    WHERE active AND server_bot IS NULL AND (role <= 200 OR user_id IN (SELECT person FROM watched_inviters)) AND EXISTS (SELECT FROM watched_inviters)
    HAVING count(*) > 0;

    DELETE FROM watched_groups;
    DELETE FROM watched_members;
    DELETE FROM watched_inside;
    DELETE FROM watched_inviters;
    RETURN NULL;
END;
$$;
-- Triggers for the same row run in the order of their names.
CREATE CONSTRAINT TRIGGER a_tell_groups AFTER INSERT ON watch DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION tell_groups();

CREATE FUNCTION tell_permissions() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM tell_everyone('realm', 'update_dict', NULL, s.key) FROM jsonb_each_text(to_jsonb(NEW)) s WHERE s.value <> to_jsonb(OLD)->>s.key ORDER BY s.key;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell AFTER UPDATE ON permissions FOR EACH ROW EXECUTE FUNCTION tell_permissions();

-- How people sign in, and whether they need an invitation.
CREATE FUNCTION tell_sign_in() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'sign_in_settings' THEN
        PERFORM tell_everyone('realm', 'update_dict', NULL, 'authentication_methods');
    ELSIF EXISTS (SELECT FROM changed) THEN
        PERFORM tell_everyone('realm', 'update', NULL, 'invite_required');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell AFTER UPDATE ON sign_in_settings FOR EACH ROW WHEN (NEW.passwords <> OLD.passwords) EXECUTE FUNCTION tell_sign_in();
CREATE TRIGGER tell_new AFTER INSERT ON account_domains REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION tell_sign_in();
CREATE TRIGGER tell_gone AFTER DELETE ON account_domains REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION tell_sign_in();

-- A server says at its start which version it is. If programs know another, they are told.
CREATE FUNCTION tell_version(now_running text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    before text;
BEGIN
    SELECT version INTO before FROM event_log FOR UPDATE;
    IF before IS DISTINCT FROM now_running THEN
        UPDATE event_log SET version = now_running, since = clock_timestamp();
        IF before IS NOT NULL THEN
            PERFORM tell_everyone('restart', NULL, NULL);
        END IF;
    END IF;
END;
$$;

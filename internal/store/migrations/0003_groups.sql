-- Groups as in Zulip: eight that follow from the roles, groups inside groups, and
-- settings that point to a group.

DROP VIEW group_people;
DROP INDEX groups_name;
DELETE FROM groups WHERE built_in IS NOT NULL;
ALTER TABLE groups
    DROP COLUMN built_in,
    DROP CONSTRAINT groups_name_check,
    -- A group without a name is the value of one setting. Nothing changes it: a new value is a new group.
    ALTER COLUMN name DROP NOT NULL,
    ADD COLUMN description text NOT NULL DEFAULT '',
    -- Follows from the roles. Nobody changes it.
    ADD COLUMN system boolean NOT NULL DEFAULT false,
    ADD COLUMN created_at timestamptz,
    ADD COLUMN creator_id bigint REFERENCES users,
    ADD COLUMN deactivated boolean NOT NULL DEFAULT false,
    ADD COLUMN can_add_members_group bigint REFERENCES groups,
    ADD COLUMN can_join_group bigint REFERENCES groups,
    ADD COLUMN can_leave_group bigint REFERENCES groups,
    ADD COLUMN can_manage_group bigint REFERENCES groups,
    ADD COLUMN can_mention_group bigint REFERENCES groups,
    ADD COLUMN can_remove_members_group bigint REFERENCES groups;

-- Names that aren't allowed any more get the nearest one that is.
DO $$
DECLARE
    one record;
    base text;
    wanted text;
    n integer;
BEGIN
    FOR one IN SELECT group_id, name FROM groups ORDER BY group_id LOOP
        base := one.name;
        WHILE base ~ '^\s*(@|role:|user:|stream:|channel:)' LOOP
            base := regexp_replace(base, '^\s*(@|role:|user:|stream:|channel:)', '');
        END LOOP;
        base := btrim(base);
        IF base = one.name AND length(base) <= 100 THEN CONTINUE; END IF;
        base := btrim(left(base, 90));
        IF base = '' THEN base := 'group'; END IF;
        wanted := base;
        n := 1;
        WHILE EXISTS (SELECT FROM groups WHERE name = wanted AND group_id <> one.group_id) LOOP
            n := n + 1;
            wanted := base || ' ' || n;
        END LOOP;
        UPDATE groups SET name = wanted WHERE group_id = one.group_id;
    END LOOP;
END;
$$;

INSERT INTO groups (name, description, system) VALUES
    ('role:nobody', 'Nobody', true),
    ('role:owners', 'Owners of this organization', true),
    ('role:administrators', 'Administrators of this organization, including owners', true),
    ('role:moderators', 'Moderators of this organization, including administrators', true),
    ('role:fullmembers', 'Members of this organization, not including new accounts and guests', true),
    ('role:members', 'Members of this organization, not including guests', true),
    ('role:everyone', 'Everyone in this organization, including guests', true),
    ('role:internet', 'Everyone on the Internet', true);
CREATE UNIQUE INDEX groups_name ON groups (name);

CREATE FUNCTION system_group(wanted text) RETURNS bigint LANGUAGE sql STABLE
    RETURN (SELECT group_id FROM groups WHERE name = wanted AND system);

UPDATE groups SET can_add_members_group = system_group('role:nobody'), can_join_group = system_group('role:nobody'),
    can_leave_group = system_group(CASE WHEN system THEN 'role:nobody' ELSE 'role:everyone' END),
    -- Nobody knows who made the groups from before.
    can_manage_group = system_group(CASE WHEN system THEN 'role:nobody' ELSE 'role:administrators' END),
    can_mention_group = system_group(CASE WHEN system THEN 'role:nobody' ELSE 'role:everyone' END),
    can_remove_members_group = system_group('role:nobody');
ALTER TABLE groups
    ADD CHECK (length(name) BETWEEN 1 AND 100),
    ADD CHECK (NOT system OR name LIKE 'role:%' AND NOT deactivated),
    -- Every group with a name has all settings, and one without a name has none.
    ADD CHECK (num_nulls(can_add_members_group, can_join_group, can_leave_group, can_manage_group, can_mention_group, can_remove_members_group)
        = CASE WHEN name IS NULL THEN 6 ELSE 0 END);

-- inside is a group whose people are also in group_id.
CREATE TABLE group_groups (
    group_id bigint NOT NULL REFERENCES groups ON DELETE CASCADE,
    inside   bigint NOT NULL REFERENCES groups,
    PRIMARY KEY (group_id, inside),
    CHECK (group_id <> inside)
);
CREATE INDEX group_groups_inside ON group_groups (inside);
INSERT INTO group_groups (group_id, inside) SELECT system_group(outer_name), system_group(inner_name) FROM (VALUES
    ('role:administrators', 'role:owners'), ('role:moderators', 'role:administrators'), ('role:fullmembers', 'role:moderators'),
    ('role:members', 'role:fullmembers'), ('role:everyone', 'role:members'), ('role:internet', 'role:everyone')) AS chain(outer_name, inner_name);

-- The active people who are directly in each group. W4 brings the time that a
-- member waits to be a full one.
CREATE VIEW group_people AS
    SELECT m.group_id, m.user_id FROM group_members m JOIN users u USING (user_id) WHERE u.active
    UNION ALL
    SELECT g.group_id, u.user_id FROM users u JOIN groups g ON g.system AND g.name = ANY(CASE u.role
        WHEN 100 THEN '{role:owners}'::text[] WHEN 200 THEN '{role:administrators}' WHEN 300 THEN '{role:moderators}'
        WHEN 400 THEN '{role:members,role:fullmembers}' ELSE '{role:everyone}' END)
    WHERE u.active;

-- The group itself and every one inside it, at any depth, deactivated ones too.
CREATE FUNCTION groups_within(top bigint) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    WITH RECURSIVE within(id) AS (
        SELECT top UNION SELECT g.inside FROM within w JOIN group_groups g ON g.group_id = w.id
    ) SELECT id FROM within
$$;

-- The one answer to "is this person in this group": active, and in it or in a
-- group inside it. A deactivated group gives nobody anything. It can still be
-- inside another that was deactivated before and came back. Nothing else should
-- read the tables for that.
CREATE FUNCTION is_in_group(person bigint, top bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    WITH RECURSIVE around(id) AS (
        SELECT group_id FROM group_people JOIN groups USING (group_id) WHERE user_id = person AND NOT deactivated
        UNION SELECT g.group_id FROM around a JOIN group_groups g ON g.inside = a.id JOIN groups USING (group_id) WHERE NOT deactivated
    ) SELECT EXISTS (SELECT FROM around WHERE id = top)
$$;

-- Whether someone manages all groups, which are the owners until W4 has the
-- setting, or this one.
CREATE FUNCTION manages_group(person bigint, managed bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM groups g JOIN users u ON u.user_id = person
        WHERE g.group_id = managed AND g.name IS NOT NULL AND NOT g.system AND u.role <> 600
            AND (is_in_group(person, system_group('role:owners')) OR is_in_group(person, g.can_manage_group)))
$$;

-- What a setting says, for the history: which group, or who is in one without a
-- name. The first word keeps a group's name from looking like a list of people.
CREATE FUNCTION audit_setting(setting bigint) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT coalesce('group ' || group_id || ' ' || name, 'people ' || coalesce((SELECT string_agg(user_id::text, ' ' ORDER BY user_id) FROM group_members WHERE group_id = setting), '-')
        || ', groups ' || coalesce((SELECT string_agg(inside::text, ' ' ORDER BY inside) FROM group_groups WHERE group_id = setting), '-'))
    FROM groups WHERE group_id = setting
$$;

CREATE FUNCTION audit_group(g groups) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('id', g.group_id, 'name', g.name, 'description', nullif(g.description, ''), 'active', NOT g.deactivated,
        'can_add_members_group', audit_setting(g.can_add_members_group), 'can_join_group', audit_setting(g.can_join_group),
        'can_leave_group', audit_setting(g.can_leave_group), 'can_manage_group', audit_setting(g.can_manage_group),
        'can_mention_group', audit_setting(g.can_mention_group), 'can_remove_members_group', audit_setting(g.can_remove_members_group))
$$;

CREATE OR REPLACE FUNCTION audit_groups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL AND coalesce(NEW.name, OLD.name) IS NOT NULL THEN
        PERFORM append_audit('people', 'groups', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN audit_group(OLD) END,
            CASE WHEN TG_OP <> 'DELETE' THEN audit_group(NEW) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;

-- The history of a group without a name is in that of the setting.
CREATE OR REPLACE FUNCTION audit_group_members() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL
        AND EXISTS (SELECT FROM groups WHERE group_id = coalesce(NEW.group_id, OLD.group_id) AND name IS NOT NULL) THEN
        PERFORM append_audit('people', 'group_members', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.group_id, 'user_id', OLD.user_id) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.group_id, 'user_id', NEW.user_id) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, 'group_id');
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION audit_group_groups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL
        AND EXISTS (SELECT FROM groups WHERE group_id = coalesce(NEW.group_id, OLD.group_id) AND name IS NOT NULL) THEN
        PERFORM append_audit('people', 'group_groups', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.group_id, 'inside', OLD.inside) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.group_id, 'inside', NEW.inside) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, 'group_id');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON group_groups
    FOR EACH ROW EXECUTE FUNCTION audit_group_groups();

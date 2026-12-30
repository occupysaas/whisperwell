-- Roles, and what the server can allow someone to do. The numbers are Zulip's.

ALTER TABLE users
    ADD COLUMN role smallint NOT NULL DEFAULT 400 CHECK (role IN (100, 200, 300, 400, 600)),
    -- The role before a provider's group made the person an administrator.
    ADD COLUMN kept_role smallint CHECK (kept_role IN (300, 400, 600)),
    -- Who sees the address: 1 everyone, 2 members, 3 administrators, 4 nobody, 5 moderators. U3 lets people choose.
    ADD COLUMN email_visibility smallint NOT NULL DEFAULT 3 CHECK (email_visibility BETWEEN 1 AND 5),
    -- Null for a person. B1 makes bots.
    ADD COLUMN bot_type smallint CHECK (bot_type BETWEEN 1 AND 4),
    ADD COLUMN bot_owner_id bigint REFERENCES users,
    -- Only someone at the server gives these, and they only work for administrators.
    ADD COLUMN can_create_users boolean NOT NULL DEFAULT false,
    ADD COLUMN can_change_emails boolean NOT NULL DEFAULT false,
    ADD CHECK (kept_role IS NULL OR role = 200),
    ADD CHECK (bot_owner_id IS NULL OR bot_type IS NOT NULL);
CREATE INDEX users_bot_owner ON users (bot_owner_id) WHERE bot_owner_id IS NOT NULL;

-- The server makes one of them the owner when it starts. It knows who can sign in.
UPDATE users SET role = 200 WHERE administrator;

DROP VIEW group_people;
ALTER TABLE users DROP COLUMN administrator;
-- The database works it out, so that it can't disagree with the role.
ALTER TABLE users ADD COLUMN administrator boolean NOT NULL GENERATED ALWAYS AS (role <= 200) STORED;
CREATE VIEW group_people AS
    SELECT m.group_id, m.user_id FROM group_members m JOIN users u USING (user_id) WHERE u.active
    UNION ALL
    SELECT g.group_id, u.user_id FROM groups g CROSS JOIN users u
    WHERE u.active AND (g.built_in = 'everyone' OR g.built_in = 'administrators' AND u.administrator);

-- As in Zulip, empty until someone chooses one. Nobody could before.
ALTER TABLE users ALTER COLUMN time_zone SET DEFAULT '';
UPDATE users SET time_zone = '';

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

CREATE OR REPLACE FUNCTION audit_users() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'users', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.user_id, 'name', OLD.display_name, 'active', OLD.active, 'role', OLD.role,
                'can_create_users', nullif(OLD.can_create_users, false), 'can_change_emails', nullif(OLD.can_change_emails, false), 'bot_owner_id', OLD.bot_owner_id) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.user_id, 'name', NEW.display_name, 'active', NEW.active, 'role', NEW.role,
                'can_create_users', nullif(NEW.can_create_users, false), 'can_change_emails', nullif(NEW.can_change_emails, false), 'bot_owner_id', NEW.bot_owner_id) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[CASE WHEN OLD.email IS DISTINCT FROM NEW.email THEN 'email' END, CASE WHEN OLD.password_hash IS DISTINCT FROM NEW.password_hash THEN 'password' END, CASE WHEN OLD.reset_hash IS DISTINCT FROM NEW.reset_hash THEN 'passwordLink' END]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;

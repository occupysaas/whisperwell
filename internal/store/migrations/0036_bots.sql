-- Adapted from Zulip: zerver/actions/bots.py, zerver/actions/create_user.py and
-- zerver/models/users.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: written for PostgreSQL, as triggers. A bot never has a higher
-- role than its owner.

ALTER TABLE permissions
    ADD COLUMN can_create_bots_group            bigint REFERENCES groups,
    ADD COLUMN can_create_write_only_bots_group bigint REFERENCES groups;
UPDATE permissions SET can_create_bots_group = system_group('role:members'), can_create_write_only_bots_group = system_group('role:members');
ALTER TABLE permissions
    ALTER COLUMN can_create_bots_group SET NOT NULL,
    ALTER COLUMN can_create_write_only_bots_group SET NOT NULL;

-- Where a bot sends if it doesn't say where, and what its programs would like to hear of.
ALTER TABLE users
    ADD COLUMN sends_to      bigint REFERENCES channels ON DELETE SET NULL,
    ADD COLUMN listens_to    bigint REFERENCES channels ON DELETE SET NULL,
    ADD COLUMN listens_to_all boolean NOT NULL DEFAULT false;

-- Lower roles have higher numbers. The name puts it before the triggers that compare roles.
CREATE FUNCTION limit_bot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.role := greatest(NEW.role, (SELECT role FROM users WHERE user_id = NEW.bot_owner_id));
    RETURN NEW;
END;
$$;
CREATE TRIGGER a_limit_bot BEFORE INSERT OR UPDATE OF role, bot_owner_id ON users
    FOR EACH ROW WHEN (NEW.bot_type IS NOT NULL) EXECUTE FUNCTION limit_bot();
CREATE FUNCTION limit_bots() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE users SET role = NEW.role WHERE bot_owner_id = NEW.user_id AND role < NEW.role;
    RETURN NULL;
END;
$$;
CREATE TRIGGER limit_bots AFTER UPDATE OF role ON users
    FOR EACH ROW WHEN (NEW.role > OLD.role AND NEW.bot_type IS NULL) EXECUTE FUNCTION limit_bots();

-- The owner of a bot and administrators, bots among them, hear about it. The notes have the numbers of
-- channels as they are now. Whoever reads them gets the names of those that they know.
CREATE FUNCTION tell_bot() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    concerned bigint[] := ARRAY(SELECT u.user_id FROM users u WHERE u.active AND u.server_bot IS NULL
        AND (u.user_id = NEW.bot_owner_id OR u.role <= 200) ORDER BY 1);
    now_is    jsonb := jsonb_build_object('default_sending_stream', NEW.sends_to,
        'default_events_register_stream', NEW.listens_to, 'default_all_public_streams', NEW.listens_to_all);
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO events (kind, op, object_id, note, people) SELECT 'realm_bot', 'add', NEW.user_id, now_is::text, concerned WHERE concerned <> '{}';
        RETURN NULL;
    END IF;
    IF NEW.bot_owner_id IS DISTINCT FROM OLD.bot_owner_id THEN
        -- Administrators have all bots in their list already.
        INSERT INTO events (kind, op, object_id, note, people)
        SELECT 'realm_bot', CASE WHEN u.user_id = OLD.bot_owner_id THEN 'delete' ELSE 'add' END, NEW.user_id,
            CASE WHEN u.user_id = NEW.bot_owner_id THEN now_is::text END, ARRAY[u.user_id]
        FROM users u WHERE u.user_id IN (OLD.bot_owner_id, NEW.bot_owner_id) AND u.active AND u.role > 200;
    END IF;
    INSERT INTO events (kind, op, object_id, note, people)
    SELECT 'realm_bot', 'update', NEW.user_id, jsonb_build_object(d.property, now_is->d.property)::text, concerned
    FROM (VALUES
        (1, 'default_sending_stream', NEW.sends_to IS DISTINCT FROM OLD.sends_to),
        (2, 'default_events_register_stream', NEW.listens_to IS DISTINCT FROM OLD.listens_to),
        (3, 'default_all_public_streams', NEW.listens_to_all <> OLD.listens_to_all)
    ) AS d(place, property, changed) WHERE d.changed AND concerned <> '{}' ORDER BY d.place;
    RETURN NULL;
END;
$$;
-- These come after tell_new and tell, which tell everyone about the account.
CREATE TRIGGER tell_new_bot AFTER INSERT ON users FOR EACH ROW WHEN (NEW.bot_type IS NOT NULL AND NEW.server_bot IS NULL) EXECUTE FUNCTION tell_bot();
CREATE TRIGGER tell_of_bot AFTER UPDATE OF bot_owner_id, sends_to, listens_to, listens_to_all ON users
    FOR EACH ROW WHEN (NEW.bot_type IS NOT NULL AND NEW.server_bot IS NULL) EXECUTE FUNCTION tell_bot();

-- The keys themselves aren't in the audit log, only that a bot got a new one.
CREATE FUNCTION audit_bot_key(bot bigint) RETURNS void LANGUAGE sql AS $$
    SELECT append_audit('people', 'users', 'UPDATE', o.item, o.item, ARRAY['apiKey'], NULL)
    FROM (SELECT jsonb_build_object('id', user_id, 'name', display_name) AS item FROM users WHERE user_id = bot) AS o
$$;

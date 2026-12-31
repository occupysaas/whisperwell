-- Adapted from Zulip: zerver/actions/message_edit.py and zerver/lib/message.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: history and sparse flags in PostgreSQL.

ALTER TABLE permissions
    ADD COLUMN can_delete_any_message_group bigint NOT NULL DEFAULT system_group('role:administrators') REFERENCES groups,
    ADD COLUMN can_delete_own_message_group bigint NOT NULL DEFAULT system_group('role:everyone') REFERENCES groups;

CREATE TABLE message_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    allow_message_editing boolean NOT NULL DEFAULT true,
    message_content_edit_limit_seconds integer DEFAULT 600 CHECK (message_content_edit_limit_seconds > 0),
    message_content_delete_limit_seconds integer DEFAULT 600 CHECK (message_content_delete_limit_seconds > 0),
    message_edit_history_visibility_policy text NOT NULL DEFAULT 'all' CHECK (message_edit_history_visibility_policy IN ('all','moves','none'))
);
INSERT INTO message_settings DEFAULT VALUES;

ALTER TABLE messages ADD COLUMN last_edit_timestamp bigint;
CREATE TABLE message_history (
    revision bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    editor bigint NOT NULL REFERENCES users,
    edited bigint NOT NULL,
    channel_id bigint,
    topic text,
    content text NOT NULL,
    rendered_content text NOT NULL,
    rendered_content_version integer NOT NULL
);
CREATE INDEX history_by_message ON message_history(message_id, revision);

-- Keep personal flags while save_mentions replaces the marks from the text.
CREATE FUNCTION replace_mentions(mid bigint, named bigint[], teams bigint[], everyone boolean, participants boolean)
RETURNS text LANGUAGE plpgsql AS $$
DECLARE
    saved message_flags[];
    denied text;
BEGIN
    SELECT array_agg(f) INTO saved FROM message_flags f WHERE message_id = mid AND flags && '{starred,collapsed}';
    DELETE FROM message_flags WHERE message_id = mid;
    denied := save_mentions(mid, named, teams, everyone, participants);
    INSERT INTO message_flags AS f
        SELECT user_id, mid, ARRAY(SELECT flag FROM unnest(flags) flag WHERE flag IN ('starred','collapsed'))
        FROM unnest(saved)
        ON CONFLICT (user_id, message_id) DO UPDATE SET flags = f.flags || excluded.flags;
    RETURN denied;
END;
$$;

CREATE OR REPLACE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted IN ('can_set_topics_policy_group', 'direct_message_permission_group', 'direct_message_initiator_group', 'can_mention_many_users_group',
            'can_delete_any_message_group', 'can_delete_own_message_group'))
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

CREATE FUNCTION record_message_settings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'message_settings', TG_OP,
            (to_jsonb(OLD) - 'singleton') || '{"id":1}', (to_jsonb(NEW) - 'singleton') || '{"id":1}', ARRAY[]::text[], NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER UPDATE ON message_settings FOR EACH ROW EXECUTE FUNCTION record_message_settings();

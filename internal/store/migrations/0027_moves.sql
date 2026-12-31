-- Adapted from Zulip: zerver/actions/message_edit.py and zerver/lib/message.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: history and sparse flags in PostgreSQL.

ALTER TABLE permissions
    ADD COLUMN can_move_messages_between_topics_group bigint NOT NULL DEFAULT system_group('role:everyone') REFERENCES groups,
    ADD COLUMN can_move_messages_between_channels_group bigint NOT NULL DEFAULT system_group('role:members') REFERENCES groups,
    ADD COLUMN can_resolve_topics_group bigint NOT NULL DEFAULT system_group('role:everyone') REFERENCES groups;

ALTER TABLE message_settings
    ADD COLUMN move_messages_within_stream_limit_seconds integer DEFAULT 604800 CHECK (move_messages_within_stream_limit_seconds > 0),
    ADD COLUMN move_messages_between_streams_limit_seconds integer DEFAULT 604800 CHECK (move_messages_between_streams_limit_seconds > 0);

ALTER TABLE message_history
    ADD COLUMN move_id bigint,
    ADD COLUMN new_channel bigint,
    ADD COLUMN new_topic text,
    ADD COLUMN changed_content boolean NOT NULL DEFAULT true;

CREATE OR REPLACE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted IN ('can_set_topics_policy_group', 'direct_message_permission_group', 'direct_message_initiator_group', 'can_mention_many_users_group',
            'can_move_messages_between_topics_group', 'can_move_messages_between_channels_group', 'can_resolve_topics_group',
            'can_delete_any_message_group', 'can_delete_own_message_group'))
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

ALTER TABLE messages ADD COLUMN resolution_notice boolean NOT NULL DEFAULT false;

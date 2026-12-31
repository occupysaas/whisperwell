-- Adapted from Zulip: zerver/lib/user_groups.py and zerver/models/realms.py,
-- commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: PostgreSQL.

-- The organization's permissions to delete any message and to move messages to other
-- channels are never a guest's, even if a guest is in the group. A channel can still
-- give them these for itself.
CREATE OR REPLACE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted IN ('can_set_topics_policy_group', 'direct_message_permission_group', 'direct_message_initiator_group', 'can_mention_many_users_group',
            'can_move_messages_between_topics_group', 'can_resolve_topics_group', 'can_delete_own_message_group'))
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

-- So "everyone" means the same as "members" there, and can't be chosen any more.
UPDATE permissions SET can_delete_any_message_group = system_group('role:members') WHERE can_delete_any_message_group = system_group('role:everyone');
UPDATE permissions SET can_move_messages_between_channels_group = system_group('role:members') WHERE can_move_messages_between_channels_group = system_group('role:everyone');

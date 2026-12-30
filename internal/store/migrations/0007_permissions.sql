-- Who may do what in the organization. A row of its own, with one column for each
-- permission: its value is a group, as for the settings of groups and channels.
CREATE TABLE permissions (
    id integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    can_add_subscribers_group           bigint NOT NULL REFERENCES groups,
    can_create_groups                   bigint NOT NULL REFERENCES groups,
    can_create_private_channel_group    bigint NOT NULL REFERENCES groups,
    can_create_public_channel_group     bigint NOT NULL REFERENCES groups,
    can_invite_users_group              bigint NOT NULL REFERENCES groups,
    can_manage_all_groups               bigint NOT NULL REFERENCES groups,
    can_set_delete_message_policy_group bigint NOT NULL REFERENCES groups,
    can_set_topics_policy_group         bigint NOT NULL REFERENCES groups,
    create_multiuse_invite_group        bigint NOT NULL REFERENCES groups
);
INSERT INTO permissions (can_add_subscribers_group, can_create_groups, can_create_private_channel_group, can_create_public_channel_group,
    can_invite_users_group, can_manage_all_groups, can_set_delete_message_policy_group, can_set_topics_policy_group, create_multiuse_invite_group)
SELECT m, m, m, m, m, system_group('role:owners'), system_group('role:moderators'), m, system_group('role:administrators')
FROM system_group('role:members') AS m;

-- The one answer to "may this person do that in the organization". wanted is the
-- name of a column above, and nobody has one that isn't there. Administrators always
-- have the two about policies, and guests can only have the one about topics.
CREATE FUNCTION has_permission(person bigint, wanted text) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM users u CROSS JOIN permissions p WHERE u.user_id = person AND u.active
        AND (u.role <> 600 OR wanted = 'can_set_topics_policy_group')
        AND (u.role <= 200 AND wanted IN ('can_set_topics_policy_group', 'can_set_delete_message_policy_group')
            OR is_in_group(person, (to_jsonb(p)->>wanted)::bigint)))
$$;

-- Whether someone manages this group: with the permission for all, or its own setting.
CREATE OR REPLACE FUNCTION manages_group(person bigint, managed bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM groups g JOIN users u ON u.user_id = person
        WHERE g.group_id = managed AND g.name IS NOT NULL AND NOT g.system AND u.role <> 600
            AND (has_permission(person, 'can_manage_all_groups') OR is_in_group(person, g.can_manage_group)))
$$;

-- Whether someone may add others to a channel: they administer it, or can open it
-- and have the permission for all of those or for this one.
CREATE OR REPLACE FUNCTION can_add_to_channel(person bigint, wanted bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM channels_for(person) f JOIN channels c USING (channel_id) JOIN users u ON u.user_id = person
        WHERE f.channel_id = wanted AND f.can_open AND u.role <> 600
            AND (f.administers OR has_permission(person, 'can_add_subscribers_group') OR is_in_group(person, c.can_add_subscribers_group)))
$$;

-- Whether someone may make invitations of this kind.
CREATE FUNCTION may_invite(person bigint, several boolean) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT has_permission(person, CASE WHEN several THEN 'create_multiuse_invite_group' ELSE 'can_invite_users_group' END)
$$;

-- Whether someone could make an invitation that gives the same, apart from its role.
-- This decides who gets its link.
CREATE OR REPLACE FUNCTION may_give_all(person bigint, i invitations) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT may_invite(person, i.several)
        AND NOT EXISTS (SELECT FROM unnest(i.groups) AS wanted WHERE NOT can_add_to_group(person, wanted))
        AND may_invite_to_channels(person, i.channels)
$$;

CREATE OR REPLACE FUNCTION invitation_works(i invitations) RETURNS boolean LANGUAGE sql VOLATILE AS $$
    SELECT i.status = 'open' AND (i.expires_at IS NULL OR i.expires_at > clock_timestamp())
        AND EXISTS (SELECT FROM users u WHERE u.user_id = i.invited_by AND u.active AND may_invite_as(u.role, i.role))
        AND may_invite(i.invited_by, i.several)
        AND NOT EXISTS (SELECT FROM unnest(i.groups) AS wanted WHERE NOT can_add_to_group(i.invited_by, wanted))
        -- An archived channel is left out, so it doesn't matter who could open it.
        AND may_invite_to_channels(i.invited_by, ARRAY(SELECT c.channel_id FROM channels c WHERE c.channel_id = ANY(i.channels) AND NOT c.archived))
$$;

CREATE FUNCTION audit_permissions(p permissions) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_object_agg(key, CASE WHEN key = 'id' THEN value ELSE to_jsonb(audit_setting(value::text::bigint)) END)
    FROM jsonb_each(to_jsonb(p))
$$;
CREATE FUNCTION audit_permission_changes() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'permissions', TG_OP, audit_permissions(OLD), audit_permissions(NEW), ARRAY[]::text[], NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER UPDATE ON permissions
    FOR EACH ROW EXECUTE FUNCTION audit_permission_changes();

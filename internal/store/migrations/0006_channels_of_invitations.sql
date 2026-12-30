-- The channels that an invitation puts people in.
ALTER TABLE invitations
    ADD COLUMN channels bigint[] NOT NULL DEFAULT '{}',
    -- Whether the default channels come too. Invitations from before promised that.
    ADD COLUMN default_channels boolean NOT NULL DEFAULT true;
ALTER TABLE invitations ALTER COLUMN default_channels DROP DEFAULT;

-- Whether someone may invite people to all of these channels. The default channels
-- are for everyone, so they only need to be open to whoever invites. Archived ones
-- count too: they can come back.
CREATE FUNCTION may_invite_to_channels(person bigint, wanted bigint[]) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (SELECT FROM channels c LEFT JOIN channels_for(person) f USING (channel_id)
        WHERE c.channel_id = ANY(wanted)
            AND NOT (coalesce(f.can_open, false) AND (c.is_default OR can_add_to_channel(person, c.channel_id))))
$$;

-- Whether someone could give all that an invitation gives, apart from its role. This
-- decides who gets its link.
CREATE FUNCTION may_give_all(person bigint, i invitations) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (SELECT FROM unnest(i.groups) AS wanted WHERE NOT can_add_to_group(person, wanted))
        AND may_invite_to_channels(person, i.channels)
$$;

CREATE OR REPLACE FUNCTION invitation_works(i invitations) RETURNS boolean LANGUAGE sql VOLATILE AS $$
    SELECT i.status = 'open' AND (i.expires_at IS NULL OR i.expires_at > clock_timestamp())
        AND EXISTS (SELECT FROM users u WHERE u.user_id = i.invited_by AND u.active
            AND may_invite_as(u.role, i.role) AND (NOT i.several OR u.role <= 200))
        AND NOT EXISTS (SELECT FROM unnest(i.groups) AS wanted WHERE NOT can_add_to_group(i.invited_by, wanted))
        -- An archived channel is left out, so it doesn't matter who could open it.
        AND may_invite_to_channels(i.invited_by, ARRAY(SELECT c.channel_id FROM channels c WHERE c.channel_id = ANY(i.channels) AND NOT c.archived))
$$;

CREATE OR REPLACE FUNCTION audit_invitation(i invitations) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('id', i.invitation_id, 'several', i.several, 'role', i.role, 'invited_by', i.invited_by,
        'groups', nullif(array_to_string(i.groups, ' '), ''), 'channels', nullif(array_to_string(i.channels, ' '), ''),
        'default_channels', i.default_channels, 'expires_at', i.expires_at, 'status', i.status)
$$;

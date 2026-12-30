-- Invitations: someone gets an account when they accept one.

-- Whether someone with one role may invite people as another.
CREATE FUNCTION may_invite_as(inviter integer, wanted integer) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN wanted = 100 THEN inviter = 100 WHEN wanted < 400 THEN inviter <= 200 ELSE inviter < 600 END
$$;

-- Whether someone may put others in this group by hand.
CREATE FUNCTION can_add_to_group(person bigint, wanted bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM groups g JOIN users u ON u.user_id = person
        WHERE g.group_id = wanted AND g.name IS NOT NULL AND NOT g.system AND NOT g.deactivated AND u.role <> 600
            AND NOT EXISTS (SELECT FROM provider_groups p WHERE p.group_id = wanted)
            AND (manages_group(person, wanted) OR is_in_group(person, g.can_add_members_group)))
$$;

-- An invitation is for one address, or a link that several people can use.
CREATE TABLE invitations (
    invitation_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    several       boolean NOT NULL,
    email         email_address,
    -- What the inviter called the person. They choose their name themselves.
    name          text NOT NULL DEFAULT '',
    role          integer NOT NULL CHECK (role IN (100, 200, 300, 400, 600)),
    groups        bigint[] NOT NULL DEFAULT '{}',
    invited_by    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz, -- never without one
    notify        boolean NOT NULL DEFAULT true,
    status        text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'used', 'revoked')),
    token_hash    bytea NOT NULL UNIQUE,
    -- Only of a link for several people, because the list shows it.
    token         text,
    -- For the history.
    sent_again_at timestamptz,
    copied_at     timestamptz,
    used_at       timestamptz,
    CHECK (several = (email IS NULL)),
    CHECK (several = (token IS NOT NULL)),
    -- Whoever gets hold of the link can use it.
    CHECK (NOT several OR role >= 300)
);
CREATE INDEX invitations_email ON invitations (email) WHERE status = 'open';
CREATE INDEX invitations_by ON invitations (invited_by);

-- Whether it can be used now. The rights of whoever made it may have changed since.
CREATE FUNCTION invitation_works(i invitations) RETURNS boolean LANGUAGE sql VOLATILE AS $$
    SELECT i.status = 'open' AND (i.expires_at IS NULL OR i.expires_at > clock_timestamp())
        AND EXISTS (SELECT FROM users u WHERE u.user_id = i.invited_by AND u.active
            AND may_invite_as(u.role, i.role) AND (NOT i.several OR u.role <= 200))
        AND NOT EXISTS (SELECT FROM unnest(i.groups) AS wanted WHERE NOT can_add_to_group(i.invited_by, wanted))
$$;

-- Addresses that people typed after opening a link for several. The email there
-- has the secret, which shows that the address is theirs.
CREATE TABLE invitation_addresses (
    hash          bytea PRIMARY KEY,
    invitation_id bigint NOT NULL REFERENCES invitations ON DELETE CASCADE,
    email         text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX invitation_addresses_email ON invitation_addresses (email, created_at);
CREATE INDEX invitation_addresses_time ON invitation_addresses (created_at);

-- The emails of the last day, for the limits.
CREATE TABLE invitation_emails (
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    email   text NOT NULL,
    sent_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX invitation_emails_user ON invitation_emails (user_id, sent_at);
CREATE INDEX invitation_emails_email ON invitation_emails (email, sent_at);
CREATE INDEX invitation_emails_time ON invitation_emails (sent_at);

-- Set when someone goes to a provider from the page of an invitation.
ALTER TABLE oidc_attempts ADD COLUMN invitation_hash bytea;

-- An address that has an account needs no invitation, however it got the account.
-- Its secret for a link for several people ends too, or the same person could make
-- a second account after changing the address of the first.
CREATE FUNCTION end_invitations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE invitations SET status = 'revoked' WHERE status = 'open' AND email = NEW.email;
    DELETE FROM invitation_addresses WHERE email = NEW.email::text;
    RETURN NULL;
END;
$$;
CREATE TRIGGER end_invitations AFTER INSERT OR UPDATE OF email ON users
    FOR EACH ROW EXECUTE FUNCTION end_invitations();

-- The history has no addresses, and never a secret.
CREATE FUNCTION audit_invitation(i invitations) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('id', i.invitation_id, 'several', i.several, 'role', i.role, 'invited_by', i.invited_by,
        'groups', nullif(array_to_string(i.groups, ' '), ''), 'expires_at', i.expires_at, 'status', i.status)
$$;

CREATE FUNCTION audit_invitations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'invitations', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN audit_invitation(OLD) END,
            CASE WHEN TG_OP <> 'DELETE' THEN audit_invitation(NEW) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[
                CASE WHEN OLD.sent_again_at IS DISTINCT FROM NEW.sent_again_at THEN 'sentAgain' END,
                CASE WHEN OLD.copied_at IS DISTINCT FROM NEW.copied_at THEN 'copied' END,
                CASE WHEN NEW.several AND OLD.used_at IS DISTINCT FROM NEW.used_at THEN 'used' END]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON invitations
    FOR EACH ROW EXECUTE FUNCTION audit_invitations();

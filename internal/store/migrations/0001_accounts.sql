-- Accounts, groups, sign-in, stored files and the history of administration.
-- Taken from the final state of these tables in Gidora: see docs/siblings.md.

CREATE DOMAIN email_address AS text;

-- Zulip's API identifies people by a number.
CREATE TABLE users (
    user_id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email         email_address NOT NULL CHECK (email::text COLLATE "C" = lower(email::text)),
    display_name  text NOT NULL,
    password_hash text NOT NULL, -- empty for someone without a password
    administrator boolean NOT NULL DEFAULT false,
    active        boolean NOT NULL DEFAULT true,
    created_at    timestamptz NOT NULL DEFAULT now(),
    reset_hash    bytea UNIQUE,
    reset_until   timestamptz,
    language      text,
    time_zone     text NOT NULL DEFAULT 'UTC'
);
CREATE UNIQUE INDEX users_email ON users (email);

CREATE FUNCTION lowercase_email() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.email := lower(NEW.email::text);
    RETURN NEW;
END;
$$;
CREATE TRIGGER lowercase_email BEFORE INSERT OR UPDATE OF email ON users
    FOR EACH ROW EXECUTE FUNCTION lowercase_email();

-- Use this to find an address that someone typed.
CREATE FUNCTION email_matches(email_address, text) RETURNS boolean
    LANGUAGE sql IMMUTABLE PARALLEL SAFE RETURN $1::text = lower($2);

-- Secrets are stored as SHA-256 hashes, so a copy of the database can't be used
-- to sign in.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    issuer     text -- the provider, or null after signing in with a password
);
CREATE INDEX sessions_expires_at ON sessions (expires_at);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE api_tokens (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX api_tokens_user ON api_tokens (user_id);

CREATE TABLE password_requests (
    hash       bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX password_requests_user ON password_requests (user_id, created_at);

-- Losing the counts in a crash is fine, and this makes them cheap.
CREATE UNLOGGED TABLE sign_in_attempts (
    key      bytea PRIMARY KEY,
    failures integer NOT NULL,
    since    timestamptz NOT NULL
);
CREATE INDEX sign_in_attempts_since ON sign_in_attempts (since);

CREATE TABLE known_browsers (
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    hash    bytea NOT NULL,
    used    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (hash, user_id)
);
CREATE INDEX known_browsers_user ON known_browsers (user_id, used DESC);

CREATE TABLE groups (
    group_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name     text NOT NULL CHECK (length(name) BETWEEN 1 AND 255),
    built_in text UNIQUE CHECK (built_in IN ('everyone', 'administrators'))
);
CREATE UNIQUE INDEX groups_name ON groups (lower(name));
INSERT INTO groups (name, built_in) VALUES ('Everyone', 'everyone'), ('Administrators', 'administrators');

CREATE TABLE group_members (
    group_id bigint NOT NULL REFERENCES groups ON DELETE CASCADE,
    user_id  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user ON group_members (user_id);

-- The active people in each group, the built-in ones included.
CREATE VIEW group_people AS
    SELECT m.group_id, m.user_id FROM group_members m JOIN users u USING (user_id) WHERE u.active
    UNION ALL
    SELECT g.group_id, u.user_id FROM groups g CROSS JOIN users u
    WHERE u.active AND (g.built_in = 'everyone' OR g.built_in = 'administrators' AND u.administrator);

CREATE TABLE sign_in_settings (
    one                  boolean PRIMARY KEY DEFAULT true CHECK (one),
    passwords            boolean NOT NULL DEFAULT true,
    administrator_groups text[] NOT NULL DEFAULT '{}',
    groups_provider      text NOT NULL DEFAULT 'main'
);
INSERT INTO sign_in_settings DEFAULT VALUES;

-- Domains whose verified addresses get an account through a provider.
CREATE TABLE account_domains (
    domain   text NOT NULL CHECK (domain = lower(domain)),
    provider text NOT NULL,
    PRIMARY KEY (domain, provider)
);

CREATE TABLE oidc_links (
    issuer  text NOT NULL,
    subject text NOT NULL,
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (issuer, subject),
    UNIQUE (user_id, issuer)
);

CREATE TABLE oidc_attempts (
    cookie_hash  bytea PRIMARY KEY,
    expires_at   timestamptz NOT NULL,
    session_hash bytea REFERENCES sessions ON DELETE CASCADE -- set when adding a link
);
CREATE INDEX oidc_attempts_expires_at ON oidc_attempts (expires_at);

CREATE TABLE provider_groups (
    provider_group text NOT NULL CHECK (length(provider_group) BETWEEN 1 AND 255),
    group_id       bigint NOT NULL REFERENCES groups ON DELETE CASCADE,
    PRIMARY KEY (provider_group, group_id)
);
CREATE INDEX provider_groups_group ON provider_groups (group_id);

CREATE TABLE group_problems (
    provider text PRIMARY KEY,
    problem  text NOT NULL,
    at       timestamptz NOT NULL
);

-- Files. M8 adds who may see each one. created_at is null during the upload.
CREATE TABLE files (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uploaded_by bigint NOT NULL REFERENCES users,
    name        text NOT NULL,
    mime_type   text NOT NULL DEFAULT '',
    size        bigint NOT NULL DEFAULT 0,
    started_at  timestamptz NOT NULL DEFAULT now(),
    created_at  timestamptz,
    storage_key text
);
CREATE INDEX files_storage_key ON files (storage_key) WHERE storage_key IS NOT NULL;
CREATE INDEX files_to_move ON files (created_at, id) WHERE created_at IS NOT NULL AND storage_key IS NULL;
CREATE INDEX files_unfinished ON files (started_at) WHERE created_at IS NULL;
CREATE INDEX files_uploaded_by ON files (uploaded_by);

CREATE TABLE file_pieces (
    file_id bigint NOT NULL REFERENCES files ON DELETE CASCADE,
    number  integer NOT NULL,
    data    bytea STORAGE EXTERNAL NOT NULL,
    PRIMARY KEY (file_id, number)
);

-- Objects in the bucket. One stays for some days after its file is deleted.
CREATE TABLE file_objects (
    key          text PRIMARY KEY,
    file_id      bigint REFERENCES files ON DELETE SET NULL,
    size         bigint NOT NULL,
    content_type text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    orphaned_at  timestamptz,
    CHECK ((file_id IS NULL) = (orphaned_at IS NOT NULL))
);
CREATE UNIQUE INDEX file_objects_file ON file_objects (file_id) WHERE orphaned_at IS NULL;
CREATE INDEX file_objects_orphaned ON file_objects (orphaned_at) WHERE orphaned_at IS NOT NULL;
ALTER TABLE files ADD FOREIGN KEY (storage_key) REFERENCES file_objects;

CREATE FUNCTION orphan_file_object() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE file_objects SET file_id = NULL, orphaned_at = clock_timestamp() WHERE file_id = OLD.id;
    RETURN OLD;
END;
$$;
CREATE TRIGGER orphan_file_object BEFORE DELETE ON files
    FOR EACH ROW EXECUTE FUNCTION orphan_file_object();

-- What administrators and providers changed. D1 adds a page for it.
CREATE TABLE audit_entries (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created     timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor       text NOT NULL,
    actor_name  text NOT NULL,
    origin      text NOT NULL,
    category    text NOT NULL,
    action      text NOT NULL,
    object_type text NOT NULL,
    object_id   text NOT NULL,
    object_name text NOT NULL,
    changes     jsonb NOT NULL
);
CREATE INDEX audit_time ON audit_entries (created DESC, id DESC);

CREATE FUNCTION protect_audit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' AND current_setting('whisperwell.cleanup', true) = 'on'
       AND OLD.created < now() - interval '180 days' THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'Administrative history is read only';
END;
$$;
CREATE TRIGGER protect_audit BEFORE DELETE OR UPDATE ON audit_entries
    FOR EACH ROW EXECUTE FUNCTION protect_audit();
CREATE TRIGGER keep_audit BEFORE TRUNCATE ON audit_entries
    FOR EACH STATEMENT EXECUTE FUNCTION protect_audit();

CREATE FUNCTION expire_audit() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM set_config('whisperwell.cleanup', 'on', true);
    DELETE FROM audit_entries WHERE created < now() - interval '180 days';
    PERFORM set_config('whisperwell.cleanup', 'off', true);
END;
$$;

CREATE FUNCTION audit_label(v text)
 RETURNS text
 LANGUAGE sql
 IMMUTABLE
AS $function$
    SELECT CASE WHEN v LIKE '%@%' OR v LIKE '%://%' THEN '' ELSE coalesce(v,'') END
$function$;

-- previous and current_values have the row's visible columns. hidden names the
-- columns that changed but whose values must not be kept. joined is the column
-- that names the object when the row only connects two others.
CREATE FUNCTION append_audit(section text, kind text, operation text, previous jsonb, current_values jsonb, hidden text[], joined text)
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
        ELSIF previous->'administrator' IS DISTINCT FROM item->'administrator' THEN
            verb := CASE WHEN (item->>'administrator')::boolean THEN 'promoted' ELSE 'demoted' END;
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

CREATE FUNCTION audit_users() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'users', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.user_id, 'name', OLD.display_name, 'active', OLD.active, 'administrator', OLD.administrator) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.user_id, 'name', NEW.display_name, 'active', NEW.active, 'administrator', NEW.administrator) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[CASE WHEN OLD.email IS DISTINCT FROM NEW.email THEN 'email' END, CASE WHEN OLD.password_hash IS DISTINCT FROM NEW.password_hash THEN 'password' END, CASE WHEN OLD.reset_hash IS DISTINCT FROM NEW.reset_hash THEN 'passwordLink' END]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION audit_users();

CREATE FUNCTION audit_groups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'groups', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.group_id, 'name', OLD.name) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.group_id, 'name', NEW.name) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON groups
    FOR EACH ROW EXECUTE FUNCTION audit_groups();

CREATE FUNCTION audit_group_members() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'group_members', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.group_id, 'user_id', OLD.user_id) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.group_id, 'user_id', NEW.user_id) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, 'group_id');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON group_members
    FOR EACH ROW EXECUTE FUNCTION audit_group_members();

CREATE FUNCTION audit_sign_in_settings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('signIn', 'sign_in_settings', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.one, 'passwords', OLD.passwords, 'administrator_groups', OLD.administrator_groups, 'groups_provider', OLD.groups_provider) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.one, 'passwords', NEW.passwords, 'administrator_groups', NEW.administrator_groups, 'groups_provider', NEW.groups_provider) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON sign_in_settings
    FOR EACH ROW EXECUTE FUNCTION audit_sign_in_settings();

CREATE FUNCTION audit_account_domains() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('signIn', 'account_domains', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.domain, 'name', OLD.domain, 'provider', OLD.provider) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.domain, 'name', NEW.domain, 'provider', NEW.provider) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON account_domains
    FOR EACH ROW EXECUTE FUNCTION audit_account_domains();

CREATE FUNCTION audit_provider_groups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('signIn', 'provider_groups', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.group_id, 'provider_group', OLD.provider_group) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.group_id, 'provider_group', NEW.provider_group) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[]::text[] END, 'group_id');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON provider_groups
    FOR EACH ROW EXECUTE FUNCTION audit_provider_groups();

CREATE FUNCTION audit_oidc_links() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('signIn', 'oidc_links', TG_OP,
            CASE WHEN TG_OP <> 'INSERT' THEN jsonb_build_object('id', OLD.user_id) END,
            CASE WHEN TG_OP <> 'DELETE' THEN jsonb_build_object('id', NEW.user_id) END,
            CASE WHEN TG_OP = 'UPDATE' THEN ARRAY[CASE WHEN OLD.issuer IS DISTINCT FROM NEW.issuer THEN 'issuer' END]::text[] END, 'user_id');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER record_change AFTER INSERT OR DELETE OR UPDATE ON oidc_links
    FOR EACH ROW EXECUTE FUNCTION audit_oidc_links();

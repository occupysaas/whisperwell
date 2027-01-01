-- Exports that administrators asked for in the app. The file goes after a week, and the row stays.
CREATE TABLE exports (
    export_id    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind         text NOT NULL CHECK (kind IN ('public', 'full_with_consent')),
    requested_by bigint NOT NULL REFERENCES users,
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at   timestamptz,
    finished_at  timestamptz,
    failed_at    timestamptz,
    deleted_at   timestamptz,
    file_id      bigint REFERENCES files ON DELETE SET NULL
);

-- Whether someone agreed that administrators export what they can read. Only their own choice
-- counts, not what administrators chose for new people.
CREATE FUNCTION agreed_to_export(settings jsonb, edited text[]) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce((settings->>'allow_private_data_export')::boolean, false) AND 'allow_private_data_export' = ANY (edited)
$$;

CREATE FUNCTION tell_administrators(kind text, object_id bigint, note text) RETURNS void LANGUAGE sql AS $$
    INSERT INTO events (kind, object_id, note, people) SELECT kind, object_id, note, list
    FROM (SELECT array_agg(user_id ORDER BY user_id) AS list FROM users WHERE active AND administrator AND bot_type IS NULL AND server_bot IS NULL) x WHERE list IS NOT NULL
$$;

CREATE FUNCTION tell_exports() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM tell_administrators('realm_export', coalesce(NEW.export_id, OLD.export_id), NULL);
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        IF TG_OP = 'INSERT' THEN
            PERFORM append_audit('people', 'exports', TG_OP, NULL, jsonb_build_object('id', NEW.export_id, 'kind', NEW.kind), NULL, NULL);
        ELSIF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
            PERFORM append_audit('people', 'exports', 'DELETE', jsonb_build_object('id', NEW.export_id, 'kind', NEW.kind), NULL, NULL, NULL);
        END IF;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_exports AFTER INSERT OR UPDATE OF finished_at, failed_at, deleted_at ON exports FOR EACH ROW EXECUTE FUNCTION tell_exports();

CREATE FUNCTION tell_consent() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM tell_administrators('realm_export_consent', NEW.user_id, agreed_to_export(NEW.settings, NEW.edited_settings)::text);
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_consent_new AFTER INSERT ON users FOR EACH ROW WHEN (NEW.bot_type IS NULL AND NEW.server_bot IS NULL) EXECUTE FUNCTION tell_consent();
CREATE TRIGGER tell_consent AFTER UPDATE OF settings, edited_settings, active ON users FOR EACH ROW
    WHEN (NEW.bot_type IS NULL AND NEW.server_bot IS NULL AND NEW.active AND (NOT OLD.active
        OR agreed_to_export(NEW.settings, NEW.edited_settings) <> agreed_to_export(OLD.settings, OLD.edited_settings))) EXECUTE FUNCTION tell_consent();

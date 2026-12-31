-- Replacing a key must not restart the week since provider sign-in.
ALTER TABLE api_tokens ADD COLUMN provider_signed_in_at timestamptz,
    ADD COLUMN group_limited boolean NOT NULL DEFAULT false;

CREATE OR REPLACE FUNCTION key_end(t api_tokens) RETURNS timestamptz LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN t.program THEN least(
        coalesce(t.last_used_at + interval '1 minute', t.created_at) + interval '2160 hours',
        CASE WHEN t.group_limited THEN t.provider_signed_in_at + interval '168 hours' END
    ) END
$$;

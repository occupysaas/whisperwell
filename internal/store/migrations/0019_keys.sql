-- An old session has no proof of a recent sign-in.
ALTER TABLE sessions ADD COLUMN signed_in_at timestamptz;
ALTER TABLE sessions ALTER COLUMN signed_in_at SET DEFAULT clock_timestamp();

ALTER TABLE api_tokens ADD COLUMN program boolean NOT NULL DEFAULT false;

-- A use in the minute after the saved one isn't written. Give that whole
-- minute to the program. An unused key has an exact start.
CREATE FUNCTION key_end(t api_tokens) RETURNS timestamptz LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN t.program THEN
        coalesce(t.last_used_at + interval '1 minute', t.created_at) + interval '2160 hours'
    END
$$;

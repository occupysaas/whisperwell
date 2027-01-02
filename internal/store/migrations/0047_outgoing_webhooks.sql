-- Adapted from Zulip: zerver/models/bots.py, zerver/actions/users.py and
-- get_message_triggered_bot_events in zerver/actions/message_send.py, commit
-- 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: written for PostgreSQL. Bots can have a command, requests are
-- signed, and a bot hears of a channel only if it or its owner may open it.

-- Where a bot for outgoing webhooks sends what people ask it. We send the token and sign
-- with the secret, so both are here as they are.
CREATE TABLE bot_services (
    user_id bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    address text NOT NULL,
    format  smallint NOT NULL DEFAULT 1 CHECK (format IN (1, 2)), -- Zulip's or Slack's
    command text UNIQUE CHECK (command ~ '^[a-z0-9][a-z0-9_-]{0,31}$'), -- without the slash
    token   text NOT NULL,
    secret  text NOT NULL
);

CREATE FUNCTION tell_bot_service() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    who jsonb := (SELECT jsonb_build_object('id', user_id, 'name', display_name) FROM users WHERE user_id = NEW.user_id);
BEGIN
    IF nullif(current_setting('whisperwell.origin', true), '') IS NOT NULL THEN
        PERFORM append_audit('people', 'users', 'UPDATE',
            CASE WHEN TG_OP = 'UPDATE' THEN who || jsonb_build_object('address', OLD.address, 'format', OLD.format, 'command', OLD.command) ELSE who END,
            who || jsonb_build_object('address', NEW.address, 'format', NEW.format, 'command', NEW.command), NULL, NULL);
    END IF;
    IF TG_OP = 'UPDATE' AND (NEW.address, NEW.format) IS DISTINCT FROM (OLD.address, OLD.format) THEN
        INSERT INTO events (kind, op, object_id, note, people)
        SELECT 'realm_bot', 'update', NEW.user_id,
            jsonb_build_object('services', jsonb_build_array(jsonb_build_object('base_url', NEW.address, 'interface', NEW.format, 'token', '')))::text, who_hears
        FROM (SELECT ARRAY(SELECT u.user_id FROM users u WHERE u.active AND u.server_bot IS NULL
            AND (u.role <= 200 OR u.user_id = (SELECT bot_owner_id FROM users WHERE user_id = NEW.user_id)) ORDER BY 1) AS who_hears) AS w WHERE who_hears <> '{}';
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER tell_bot_service AFTER INSERT OR UPDATE ON bot_services FOR EACH ROW EXECUTE FUNCTION tell_bot_service();

-- What bots are to be asked. A row goes when its answer is there, or can't be.
CREATE TABLE bot_calls (
    call_id    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    key        uuid NOT NULL DEFAULT gen_random_uuid(), -- the same for each try
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    bot_id     bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    reason     text NOT NULL CHECK (reason IN ('direct_message', 'mention', 'command')),
    asked_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    next_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    taken_at   timestamptz,
    tries      integer NOT NULL DEFAULT 0,
    UNIQUE (message_id, bot_id)
);
CREATE INDEX bot_calls_next ON bot_calls (next_at);
CREATE INDEX bot_calls_bot ON bot_calls (bot_id, next_at, call_id);
CREATE INDEX bot_calls_taken ON bot_calls (taken_at, bot_id) WHERE taken_at IS NOT NULL;

-- Whether messages of a channel may go to the server behind a bot.
CREATE FUNCTION bot_hears(bot bigint, place bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM channels_for(bot) WHERE channel_id = place AND can_open)
        OR EXISTS (SELECT FROM users b JOIN users o ON o.user_id = b.bot_owner_id AND o.active
            JOIN subscriptions s ON s.user_id = o.user_id AND s.active WHERE b.user_id = bot AND s.channel_id = place)
$$;

-- Notes which bots a new message asks. named are the people it mentions by name, and
-- wanted is the command that it begins with. Messages of bots ask nobody.
CREATE FUNCTION ask_bots(mid bigint, named bigint[], wanted text) RETURNS void LANGUAGE sql AS $$
    INSERT INTO bot_calls (message_id, bot_id, reason)
    SELECT mid, b.user_id, CASE WHEN m.channel_id IS NULL THEN 'direct_message' WHEN s.command = wanted THEN 'command' ELSE 'mention' END
    FROM messages m JOIN users u ON u.user_id = m.sender_id AND u.bot_type IS NULL
    -- From the few that it can be for, as there can be many bots.
    CROSS JOIN LATERAL (
        SELECT p.user_id FROM conversation_people p WHERE p.conversation_id = m.conversation_id
        UNION SELECT n FROM unnest(named) n WHERE m.channel_id IS NOT NULL
        UNION SELECT c.user_id FROM bot_services c WHERE c.command = wanted AND m.channel_id IS NOT NULL
    ) these
    JOIN bot_services s ON s.user_id = these.user_id JOIN users b ON b.user_id = s.user_id AND b.active AND b.bot_type = 3
    WHERE m.message_id = mid AND (m.channel_id IS NULL OR bot_hears(b.user_id, m.channel_id))
    ORDER BY b.user_id
$$;

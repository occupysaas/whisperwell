-- Who may read which message. The messages themselves get more columns with M2.

-- The numbers of messages, and of their arrivals in a channel. Everything counts
-- with the same numbers, one by one, so a later one is always greater.
CREATE SEQUENCE message_numbers AS bigint CACHE 1;

-- A conversation between people, without a channel. Who is in it never changes:
-- other people are another conversation.
CREATE TABLE conversations (
    conversation_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    people bigint[] NOT NULL UNIQUE CHECK (cardinality(people) > 0) -- sorted, each once
);
CREATE TABLE conversation_people (
    user_id bigint NOT NULL REFERENCES users,
    conversation_id bigint NOT NULL REFERENCES conversations,
    PRIMARY KEY (user_id, conversation_id)
);
CREATE INDEX conversation_people_conversation ON conversation_people (conversation_id);

-- The second table only repeats the first, to find someone's conversations.
CREATE FUNCTION list_conversation_people() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO conversation_people SELECT id, NEW.conversation_id FROM unnest(NEW.people) AS id;
    RETURN NULL;
END;
$$;
CREATE TRIGGER list_people AFTER INSERT ON conversations FOR EACH ROW EXECUTE FUNCTION list_conversation_people();
CREATE FUNCTION keep_conversation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF EXISTS (SELECT FROM conversations WHERE conversation_id = NEW.conversation_id AND NEW.user_id = ANY(people)) THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE 'who is in a conversation never changes';
END;
$$;
CREATE TRIGGER keep_people BEFORE UPDATE OR DELETE ON conversations FOR EACH ROW EXECUTE FUNCTION keep_conversation();
CREATE TRIGGER keep_people BEFORE INSERT OR UPDATE OR DELETE ON conversation_people FOR EACH ROW EXECUTE FUNCTION keep_conversation();

-- The conversation of exactly these people, which is made if there is none.
CREATE FUNCTION conversation_of(wanted bigint[]) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE
    sorted bigint[] := ARRAY(SELECT DISTINCT id FROM unnest(wanted) AS id ORDER BY id);
    found bigint;
BEGIN
    SELECT conversation_id INTO found FROM conversations WHERE people = sorted;
    IF found IS NULL THEN
        INSERT INTO conversations (people) VALUES (sorted) ON CONFLICT DO NOTHING RETURNING conversation_id INTO found;
        IF found IS NULL THEN -- someone else just made it
            SELECT conversation_id INTO STRICT found FROM conversations WHERE people = sorted;
        END IF;
    END IF;
    RETURN found;
END;
$$;

CREATE TABLE messages (
    message_id      bigint PRIMARY KEY,
    channel_id      bigint REFERENCES channels,
    conversation_id bigint REFERENCES conversations,
    -- When it came to its channel: its own number, or a newer one if it was moved there.
    arrival         bigint NOT NULL,
    sender_id       bigint NOT NULL REFERENCES users,
    sent_at         timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (num_nonnulls(channel_id, conversation_id) = 1),
    CHECK (arrival >= message_id)
);
CREATE INDEX messages_channel ON messages (channel_id, message_id DESC) INCLUDE (arrival) WHERE channel_id IS NOT NULL;
CREATE INDEX messages_conversation ON messages (conversation_id, message_id DESC) WHERE conversation_id IS NOT NULL;
CREATE INDEX messages_moved ON messages (channel_id, message_id DESC) INCLUDE (arrival) WHERE arrival > message_id;

-- When someone was in a channel: for the arrivals after the one number, up to and
-- including the other. Without an end they are still there. Someone whose account is
-- turned off isn't. The triggers below keep this, and only readable and audience
-- read it.
CREATE TABLE channel_times (
    user_id     bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id  bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    after       bigint NOT NULL,
    until       bigint CHECK (until > after),
    PRIMARY KEY (user_id, channel_id, after)
);
CREATE UNIQUE INDEX channel_times_open ON channel_times (channel_id, user_id) WHERE until IS NULL;

-- Everyone who is in a channel now has always been there: there are no messages yet.
-- Another server may still run, and must not change that before the triggers are there.
LOCK TABLE users, subscriptions IN SHARE ROW EXCLUSIVE MODE;
INSERT INTO channel_times (user_id, channel_id, after)
SELECT s.user_id, s.channel_id, 0 FROM subscriptions s JOIN users u USING (user_id) WHERE s.active AND u.active;

-- Every message gets its number here, after its channel is locked for sharing. Whoever
-- joins or leaves the channel locks it for themselves and then reads the newest number,
-- so a message is on the right side of that. Sending doesn't wait for sending.
CREATE FUNCTION number_message() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.message_id <> OLD.message_id OR NEW.conversation_id IS DISTINCT FROM OLD.conversation_id THEN
            RAISE 'a message keeps its number, and only moves between channels';
        ELSIF NEW.channel_id IS NOT DISTINCT FROM OLD.channel_id THEN
            NEW.arrival := OLD.arrival;
            RETURN NEW;
        END IF;
    END IF;
    PERFORM FROM channels WHERE channel_id IN (NEW.channel_id, CASE WHEN TG_OP = 'UPDATE' THEN OLD.channel_id END) ORDER BY channel_id FOR SHARE;
    NEW.arrival := nextval('message_numbers');
    IF TG_OP = 'INSERT' THEN
        NEW.message_id := NEW.arrival;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER number_message BEFORE INSERT OR UPDATE ON messages FOR EACH ROW EXECUTE FUNCTION number_message();

-- Makes the times of these people in these channels agree with who is there now. The
-- caller holds the lock on the administration, as everyone who changes that does.
CREATE FUNCTION keep_times(people bigint[], places bigint[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    newest bigint;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE 'who is in a channel only changes in a transaction that is read committed'; -- others see an old state here
    END IF;
    PERFORM FROM channels WHERE channel_id = ANY(places) ORDER BY channel_id FOR NO KEY UPDATE;
    -- Only now, and not in the statement that waited.
    SELECT CASE WHEN is_called THEN last_value ELSE 0 END INTO newest FROM message_numbers;
    WITH gone AS (
        SELECT t.user_id, t.channel_id, t.after FROM channel_times t
        WHERE t.user_id = ANY(people) AND t.channel_id = ANY(places) AND t.until IS NULL
            AND NOT EXISTS (SELECT FROM subscriptions s JOIN users u USING (user_id) WHERE s.user_id = t.user_id AND s.channel_id = t.channel_id AND s.active AND u.active)
    ), empty AS (
        DELETE FROM channel_times t USING gone g WHERE (t.user_id, t.channel_id, t.after) = (g.user_id, g.channel_id, g.after) AND g.after = newest
    )
    UPDATE channel_times t SET until = newest FROM gone g WHERE (t.user_id, t.channel_id, t.after) = (g.user_id, g.channel_id, g.after) AND g.after < newest;
    INSERT INTO channel_times (user_id, channel_id, after)
    SELECT s.user_id, s.channel_id, newest FROM subscriptions s JOIN users u USING (user_id)
    WHERE s.user_id = ANY(people) AND s.channel_id = ANY(places) AND s.active AND u.active
        AND NOT EXISTS (SELECT FROM channel_times t WHERE t.user_id = s.user_id AND t.channel_id = s.channel_id AND t.until IS NULL);
END;
$$;

CREATE FUNCTION keep_times_of_subscriptions() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    people bigint[];
    places bigint[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT array_agg(DISTINCT user_id), array_agg(DISTINCT channel_id) INTO people, places FROM now_there WHERE active;
    ELSIF TG_OP = 'DELETE' THEN
        SELECT array_agg(DISTINCT user_id), array_agg(DISTINCT channel_id) INTO people, places FROM there_before WHERE active;
    ELSE
        IF EXISTS (SELECT FROM now_there n WHERE NOT EXISTS (SELECT FROM there_before b WHERE b.user_id = n.user_id AND b.channel_id = n.channel_id)) THEN
            RAISE 'a subscription stays with its person and channel';
        END IF;
        SELECT array_agg(DISTINCT n.user_id), array_agg(DISTINCT n.channel_id) INTO people, places
        FROM now_there n JOIN there_before b USING (user_id, channel_id) WHERE n.active <> b.active;
    END IF;
    IF people IS NOT NULL THEN
        PERFORM keep_times(people, places);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER keep_times_joined AFTER INSERT ON subscriptions REFERENCING NEW TABLE AS now_there
    FOR EACH STATEMENT EXECUTE FUNCTION keep_times_of_subscriptions();
CREATE TRIGGER keep_times_changed AFTER UPDATE ON subscriptions REFERENCING OLD TABLE AS there_before NEW TABLE AS now_there
    FOR EACH STATEMENT EXECUTE FUNCTION keep_times_of_subscriptions();
CREATE TRIGGER keep_times_deleted AFTER DELETE ON subscriptions REFERENCING OLD TABLE AS there_before
    FOR EACH STATEMENT EXECUTE FUNCTION keep_times_of_subscriptions();

-- Emptying a whole table would pass the triggers for its rows.
CREATE FUNCTION refuse_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE 'who reads which message depends on this table';
END;
$$;
CREATE TRIGGER refuse_truncate BEFORE TRUNCATE ON subscriptions FOR EACH STATEMENT EXECUTE FUNCTION refuse_truncate();
CREATE TRIGGER refuse_truncate BEFORE TRUNCATE ON conversation_people FOR EACH STATEMENT EXECUTE FUNCTION refuse_truncate();

-- Joining makes some rows and changes others, and each of the two has a trigger. So
-- the channels are locked first, all in one order, or it could block a move.
-- Nothing else calls add_subscriptions.
ALTER FUNCTION join_channels(bigint[], bigint[], text[]) RENAME TO add_subscriptions;
CREATE FUNCTION join_channels(people bigint[], channels bigint[], colors text[])
RETURNS TABLE (person bigint, channel bigint) LANGUAGE sql AS $$
    SELECT FROM channels c WHERE c.channel_id = ANY(channels) ORDER BY c.channel_id FOR NO KEY UPDATE;
    SELECT * FROM add_subscriptions(people, channels, colors);
$$;

-- For a whole statement, because an account is turned off together with its bots, and
-- all channels have to be locked in one order.
CREATE FUNCTION keep_times_of_people() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    people bigint[];
BEGIN
    SELECT array_agg(n.user_id) INTO people FROM now_so n JOIN so_before b USING (user_id) WHERE n.active <> b.active;
    IF people IS NOT NULL THEN
        PERFORM keep_times(people, ARRAY(SELECT DISTINCT channel_id FROM subscriptions WHERE user_id = ANY(people) AND active));
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER keep_times AFTER UPDATE ON users REFERENCING OLD TABLE AS so_before NEW TABLE AS now_so
    FOR EACH STATEMENT EXECUTE FUNCTION keep_times_of_people();

-- The one answer to "what does this person read": the arrivals after one number, up to
-- and including the other, in each channel or conversation. Without an end, all later
-- ones too. Lists, searches, single messages, events, files, exports and emails all
-- ask this, and nothing else decides. A channel can be there several times, but never
-- twice for one message.
CREATE FUNCTION readable(person bigint)
RETURNS TABLE (channel_id bigint, conversation_id bigint, after bigint, until bigint) LANGUAGE sql STABLE AS $$
    SELECT f.channel_id, NULL::bigint, coalesce(t.after, 0), t.until
    FROM channels_for(person) f JOIN channels c ON c.channel_id = f.channel_id
    LEFT JOIN channel_times t ON c.private AND NOT c.shared_history AND t.user_id = person AND t.channel_id = c.channel_id
    WHERE f.can_open AND (NOT c.private OR c.shared_history OR t.user_id IS NOT NULL)
    UNION ALL
    SELECT NULL, p.conversation_id, 0, NULL FROM conversation_people p JOIN users u USING (user_id)
    WHERE p.user_id = person AND u.active
$$;

-- Which of these messages someone may read.
CREATE FUNCTION may_read(person bigint, wanted bigint[]) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    WITH mine AS MATERIALIZED (SELECT * FROM readable(person))
    SELECT m.message_id FROM messages m WHERE m.message_id = ANY(wanted)
        AND (EXISTS (SELECT FROM mine r WHERE r.channel_id = m.channel_id AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until))
            OR EXISTS (SELECT FROM mine r WHERE r.conversation_id = m.conversation_id))
$$;

-- Who gets events and notifications about a message: those who are in its channel or
-- conversation and may read it. Others who may read it don't get any.
CREATE FUNCTION audience(message bigint) RETURNS SETOF bigint LANGUAGE sql STABLE AS $$
    SELECT s.user_id FROM messages m JOIN channels c USING (channel_id) JOIN subscriptions s USING (channel_id) JOIN users u USING (user_id)
    WHERE m.message_id = message AND s.active AND u.active
        AND (NOT c.private OR c.shared_history OR EXISTS (SELECT FROM channel_times t
            WHERE t.user_id = s.user_id AND t.channel_id = c.channel_id AND m.arrival > t.after AND (t.until IS NULL OR m.arrival <= t.until)))
    UNION ALL
    SELECT p.user_id FROM messages m JOIN conversation_people p USING (conversation_id) JOIN users u USING (user_id)
    WHERE m.message_id = message AND u.active
$$;

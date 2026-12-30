-- Adapted from Zulip: zerver/lib/user_topics.py, zerver/actions/user_topics.py and
-- zerver/lib/message.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: the database follows topics, in one statement for each message.

-- Topics that someone muted, unmuted in a muted channel, or follows. All others are as
-- their channel is.
CREATE TABLE user_topics (
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id bigint NOT NULL REFERENCES channels ON DELETE CASCADE,
    topic      text NOT NULL CHECK (length(topic) <= 60),
    policy     smallint NOT NULL CHECK (policy IN (1, 2, 3)), -- muted, unmuted, followed
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX user_topics_one ON user_topics (user_id, channel_id, lower(topic));
CREATE INDEX user_topics_channel ON user_topics (channel_id, lower(topic));

-- What one person sets for topics comes one after the other, also if there is no row yet.
CREATE FUNCTION lock_topics(person bigint) RETURNS void LANGUAGE sql AS $$
    SELECT pg_advisory_xact_lock(hashtextextended('topics of ' || person, 0))
$$;

-- Changes what someone set for a topic; 0 is nothing. Returns whether it was something
-- else. The event has the values of now, so that several changes keep their order.
CREATE FUNCTION set_topic(person bigint, channel bigint, wanted text, new smallint) RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE
    saved text;
BEGIN
    PERFORM lock_topics(person);
    IF new = 0 THEN
        DELETE FROM user_topics t WHERE t.user_id = person AND t.channel_id = channel AND lower(t.topic) = lower(wanted) RETURNING t.topic INTO saved;
    ELSE
        INSERT INTO user_topics AS t (user_id, channel_id, topic, policy) VALUES (person, channel, wanted, new)
        ON CONFLICT (user_id, channel_id, lower(topic)) DO UPDATE SET policy = excluded.policy, updated_at = excluded.updated_at WHERE t.policy <> excluded.policy
        RETURNING t.topic INTO saved;
    END IF;
    IF saved IS NULL THEN
        RETURN false;
    END IF;
    INSERT INTO events (kind, people) VALUES ('muted_topics', ARRAY[person]);
    INSERT INTO events (kind, object_id, property, about, people) VALUES ('user_topic', channel, saved, ARRAY[new, extract(epoch FROM now())::bigint], ARRAY[person]);
    RETURN true;
END;
$$;

-- Whoever starts a topic follows it, and whoever writes in a channel that they muted
-- unmutes the topic there. Returns what is new for the sender, or nothing. The messages
-- of a channel are saved one after the other, so only one of them starts a topic.
CREATE FUNCTION follow_own_topic(message bigint) RETURNS smallint LANGUAGE plpgsql AS $$
DECLARE
    m       messages;
    current smallint;
    silent  boolean;
    new     smallint;
BEGIN
    SELECT * INTO m FROM messages WHERE message_id = message;
    IF m.channel_id IS NULL OR EXISTS (SELECT FROM users u WHERE u.user_id = m.sender_id AND u.bot_type IS NOT NULL) THEN
        RETURN NULL;
    END IF;
    current := (SELECT t.policy FROM user_topics t WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic));
    silent := EXISTS (SELECT FROM subscriptions s WHERE s.user_id = m.sender_id AND s.channel_id = m.channel_id AND s.active AND s.muted);
    -- Older messages that the sender can't read don't count, because the answer would tell.
    IF current IS NULL AND NOT EXISTS (SELECT FROM messages o JOIN channels c USING (channel_id)
            WHERE o.channel_id = m.channel_id AND lower(o.topic) = lower(m.topic) AND o.message_id <> m.message_id
                AND (NOT c.private OR c.shared_history OR EXISTS (SELECT FROM channel_times t
                    WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND o.arrival > t.after AND o.arrival <= coalesce(t.until, 9223372036854775807)))) THEN
        new := 3;
    ELSIF silent AND current IS DISTINCT FROM 2 AND current IS DISTINCT FROM 3 THEN
        new := 2;
    END IF;
    IF new IS NOT NULL THEN
        -- What they set themselves at the same moment is what counts.
        PERFORM lock_topics(m.sender_id);
        IF current IS DISTINCT FROM (SELECT t.policy FROM user_topics t WHERE t.user_id = m.sender_id AND t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic)) THEN
            RETURN NULL;
        END IF;
        PERFORM set_topic(m.sender_id, m.channel_id, m.topic, new);
    END IF;
    RETURN new;
END;
$$;

-- New programs don't get topics of archived channels, so those that began while a
-- channel was archived hear of them when it's back. The older list has names of channels.
CREATE FUNCTION tell_topics_of_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO events (kind, people) SELECT 'muted_topics', array_agg(DISTINCT t.user_id ORDER BY t.user_id) FROM user_topics t
    WHERE t.channel_id = NEW.channel_id AND t.policy = 1 HAVING count(*) > 0;
    IF OLD.archived AND NOT NEW.archived THEN
        INSERT INTO events (kind, object_id, property, about, people)
        SELECT 'user_topic', t.channel_id, t.topic, ARRAY[t.policy, extract(epoch FROM t.updated_at)::bigint], ARRAY[t.user_id] FROM user_topics t
        WHERE t.channel_id = NEW.channel_id ORDER BY t.user_id, t.updated_at;
    END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER tell_topics AFTER UPDATE ON channels DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN (NEW.archived <> OLD.archived OR NEW.name <> OLD.name) EXECUTE FUNCTION tell_topics_of_channel();

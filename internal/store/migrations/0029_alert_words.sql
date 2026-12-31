-- Adapted from Zulip: zerver/lib/alert_words.py, zerver/lib/markdown/__init__.py and
-- zerver/actions/message_edit.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
-- Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
-- Licensed under the Apache License, Version 2.0.
-- Changed for Whisperwell: the words are looked for in one query, also in languages that
-- write without spaces.

CREATE TABLE alert_words (
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    word    text NOT NULL CHECK (length(word) BETWEEN 1 AND 100),
    lowered text NOT NULL GENERATED ALWAYS AS (lower(word)) STORED,
    -- The first letters in it that belong together. A text with the word has them between
    -- other characters, so an index finds the few words to look for. Empty for languages
    -- without spaces, and for words without letters.
    token   text GENERATED ALWAYS AS (CASE WHEN word ~ '^[\u0e00-\u0e7f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]|[\u0e00-\u0e7f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]$' THEN NULL ELSE substring(lower(word) FROM '\w+') END) STORED,
    added   bigint GENERATED ALWAYS AS IDENTITY,
    PRIMARY KEY (user_id, lowered)
);
CREATE INDEX alert_words_lowered ON alert_words (lowered);
CREATE INDEX alert_words_token ON alert_words (token);
CREATE INDEX alert_words_joined ON alert_words (user_id) WHERE token IS NULL;

-- NOT VALID, because the longer list allows whatever the shorter one did.
ALTER TABLE message_flags DROP CONSTRAINT message_flags_flags_check,
    ADD CONSTRAINT message_flags_flags_check CHECK (flags <> '{}' AND flags <@ '{starred,collapsed,mentioned,stream_wildcard_mentioned,topic_wildcard_mentioned,group_mentioned,has_alert_word}') NOT VALID;
CREATE INDEX message_flags_alerts ON message_flags (user_id, message_id) WHERE 'has_alert_word' = ANY(flags);

-- A word as a pattern. It stands between spaces or punctuation, as in Zulip: a period in a
-- web address is one too, a slash isn't. Chinese, Japanese, Korean and Thai have no such borders.
CREATE FUNCTION alert_pattern(word text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN word ~ '^[\u0e00-\u0e7f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]' THEN '' ELSE '(?:^|(?<=[\s(".,'';\[*`>\u3000-\u303f\uff00-\uff20]))' END
        || regexp_replace(word, '([^\w\s])', '\\\1', 'g')
        || CASE WHEN word ~ '[\u0e00-\u0e7f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]$' THEN '' ELSE '(?=$|[\s)"?:.,'';\]!*`\u3000-\u303f\uff00-\uff20])' END
$$;

-- Marks a message for those who get it and wait for a word in it.
CREATE FUNCTION mark_alerts(mid bigint) RETURNS void LANGUAGE sql SET jit = off AS $$
    WITH m AS MATERIALIZED (SELECT *, lower(content) AS lowered_content FROM messages WHERE message_id = mid),
    tokens AS MATERIALIZED (SELECT DISTINCT token FROM m, regexp_split_to_table(m.lowered_content, '\W+') AS token WHERE length(token) BETWEEN 1 AND 100),
    -- Without a token, only the words of those who get the message are looked at.
    people AS MATERIALIZED (SELECT s.user_id FROM subscriptions s JOIN m USING (channel_id) WHERE s.active
        UNION SELECT p.user_id FROM conversation_people p JOIN m USING (conversation_id)),
    near AS MATERIALIZED (SELECT DISTINCT w.lowered FROM m, (SELECT lowered FROM alert_words WHERE token IN (SELECT token FROM tokens)
            UNION ALL SELECT w.lowered FROM people JOIN alert_words w USING (user_id) WHERE w.token IS NULL) w
        WHERE strpos(m.lowered_content, w.lowered) > 0),
    found AS MATERIALIZED (SELECT near.lowered FROM near, m WHERE m.lowered_content ~ alert_pattern(near.lowered)),
    waiting AS (SELECT DISTINCT w.user_id FROM found JOIN alert_words w USING (lowered) JOIN users u USING (user_id) WHERE u.active)
    INSERT INTO message_flags AS f (user_id, message_id, flags)
        SELECT w.user_id, mid, '{has_alert_word}' FROM waiting w JOIN people USING (user_id)
        ORDER BY 1
        ON CONFLICT (user_id, message_id) DO UPDATE SET flags = array_append(array_remove(f.flags, 'has_alert_word'), 'has_alert_word')
$$;

-- As before, and it notes whom the new text mentions first, for emails.
CREATE OR REPLACE FUNCTION replace_mentions(mid bigint, named bigint[], teams bigint[], everyone boolean, participants boolean)
RETURNS text LANGUAGE plpgsql AS $$
DECLARE
    marks CONSTANT text[] := '{mentioned,group_mentioned,stream_wildcard_mentioned,topic_wildcard_mentioned}';
    saved message_flags[];
    before bigint[];
    added bigint[];
    denied text;
BEGIN
    SELECT array_agg(f) FILTER (WHERE flags && '{starred,collapsed}'), coalesce(array_agg(user_id) FILTER (WHERE flags && marks), '{}')
        INTO saved, before FROM message_flags f WHERE message_id = mid;
    DELETE FROM message_flags WHERE message_id = mid;
    denied := save_mentions(mid, named, teams, everyone, participants);
    added := ARRAY(SELECT f.user_id FROM message_flags f JOIN messages m USING (message_id) JOIN users u USING (user_id)
        WHERE message_id = mid AND f.flags && marks AND NOT f.user_id = ANY(before) AND f.user_id <> m.sender_id
            AND u.active AND u.bot_type IS NULL AND u.server_bot IS NULL ORDER BY 1);
    INSERT INTO message_flags AS f
        SELECT user_id, mid, ARRAY(SELECT flag FROM unnest(flags) flag WHERE flag IN ('starred','collapsed'))
        FROM unnest(saved)
        ON CONFLICT (user_id, message_id) DO UPDATE SET flags = f.flags || excluded.flags;
    PERFORM note_missed_by(added, array_fill(mid, ARRAY[cardinality(added)]));
    RETURN denied;
END;
$$;

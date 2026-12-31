-- What someone says that they are doing: a text, an emoji, or both. It stays until they
-- change it.
CREATE TABLE user_statuses (
    user_id    bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    text       text NOT NULL DEFAULT '' CHECK (char_length(text) <= 60),
    emoji_name text NOT NULL DEFAULT '',
    emoji_code text NOT NULL DEFAULT '',
    emoji_kind text NOT NULL DEFAULT 'unicode_emoji',
    CHECK (text <> '' OR emoji_name <> '')
);

ALTER TABLE permissions ADD COLUMN can_add_custom_emoji_group bigint REFERENCES groups;
UPDATE permissions SET can_add_custom_emoji_group = system_group('role:members');
ALTER TABLE permissions ALTER COLUMN can_add_custom_emoji_group SET NOT NULL;

CREATE TABLE realm_emoji (
    emoji_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    author_id bigint NOT NULL REFERENCES users,
    deactivated boolean NOT NULL DEFAULT false,
    path text UNIQUE NOT NULL,
    picture bytea NOT NULL,
    still bytea
);
CREATE UNIQUE INDEX active_emoji ON realm_emoji (name) WHERE NOT deactivated;

CREATE TABLE reactions (
    reaction_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
    user_id bigint NOT NULL REFERENCES users,
    emoji_name text NOT NULL,
    emoji_code text NOT NULL,
    reaction_type text NOT NULL,
    UNIQUE (message_id, reaction_type, emoji_code, user_id)
);

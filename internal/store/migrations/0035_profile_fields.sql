-- What administrators ask people to say about themselves, and what they said.
CREATE TABLE profile_fields (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name     text NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 40),
    kind     integer NOT NULL CHECK (kind BETWEEN 1 AND 8),
    hint     text NOT NULL CHECK (char_length(hint) <= 80),
    data     text NOT NULL, -- JSON in Zulip's format for a choice or an account elsewhere
    position bigint NOT NULL,
    summary  boolean NOT NULL,
    required boolean NOT NULL,
    editable boolean NOT NULL, -- by the person themselves
    matching boolean NOT NULL  -- people can be found by it
);

CREATE TABLE profile_values (
    user_id  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    field_id bigint NOT NULL REFERENCES profile_fields ON DELETE CASCADE,
    value    text NOT NULL,
    rendered text, -- HTML, for the kinds that can have formatting
    PRIMARY KEY (user_id, field_id)
);
CREATE INDEX ON profile_values (field_id);

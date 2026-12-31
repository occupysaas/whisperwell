-- A smaller copy of a picture that was uploaded, for showing it in messages. Only
-- pictures that could be read have one. Whoever may open the file may open this.
CREATE TABLE file_previews (
    file_id   bigint PRIMARY KEY REFERENCES files ON DELETE CASCADE,
    width     integer NOT NULL, -- of the picture itself, as it's meant to be held
    height    integer NOT NULL,
    mime_type text NOT NULL,    -- of the copy
    picture   bytea NOT NULL
);

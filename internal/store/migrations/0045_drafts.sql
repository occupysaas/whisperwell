-- What people began to write, to go on with it elsewhere.
CREATE TABLE drafts (
    draft_id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id bigint REFERENCES channels ON DELETE CASCADE,
    people     bigint[], -- for a conversation: the others, or only the person themselves
    topic      text NOT NULL,
    content    text NOT NULL,
    edited     double precision NOT NULL, -- seconds, as programs give it
    CHECK (channel_id IS NULL OR people IS NULL)
);
CREATE INDEX drafts_of ON drafts (user_id, edited);
CREATE INDEX drafts_to ON drafts (channel_id);

-- Who stops keeping them on the server leaves none there.
CREATE FUNCTION forget_drafts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM drafts WHERE user_id = NEW.user_id;
    RETURN NULL;
END $$;
CREATE TRIGGER forget_drafts AFTER UPDATE OF settings ON users FOR EACH ROW
    WHEN (NEW.settings->'enable_drafts_synchronization' = 'false' AND NEW.settings IS DISTINCT FROM OLD.settings)
    EXECUTE FUNCTION forget_drafts();

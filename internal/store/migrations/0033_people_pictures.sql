-- The picture that someone chose, square and in the two sizes that programs ask for. Its
-- name is random and changes with the picture, as its address works without signing in.
-- Whoever has none gets one that the server draws.
CREATE TABLE user_pictures (
    user_id bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    name    text NOT NULL UNIQUE,
    small   bytea NOT NULL,
    medium  bytea NOT NULL
);
-- Counts the changes, for programs.
ALTER TABLE users ADD COLUMN picture_version integer NOT NULL DEFAULT 1;

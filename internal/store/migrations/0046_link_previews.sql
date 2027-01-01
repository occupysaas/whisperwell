-- Previews of the pages that messages link to.

ALTER TABLE message_settings ADD COLUMN inline_url_embed_preview boolean NOT NULL DEFAULT false;

-- What a page said when it was opened. Without a title there is nothing to show. A row that
-- isn't done keeps others from opening the page at the same time.
CREATE TABLE link_pages (
    page_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    address text NOT NULL,
    fetched_at timestamptz NOT NULL DEFAULT now(),
    done boolean NOT NULL DEFAULT false,
    title text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    picture_key text UNIQUE, -- the part of its address that nobody can guess
    picture bytea,
    picture_type text,
    CHECK ((picture_key IS NULL) = (picture IS NULL) AND (picture IS NULL) = (picture_type IS NULL))
);
CREATE INDEX link_pages_address ON link_pages (address, page_id);
CREATE INDEX link_pages_fetched ON link_pages (fetched_at);

-- Messages whose links wait. An edit gives the message another job.
CREATE TABLE link_jobs (
    message_id bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    job bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    links text[] NOT NULL,
    tries integer NOT NULL DEFAULT 0,
    taken_at timestamptz
);

-- A page stays as long as a message shows it or did.
CREATE TABLE message_link_pages (
    message_id bigint REFERENCES messages ON DELETE CASCADE,
    page_id bigint REFERENCES link_pages,
    PRIMARY KEY (message_id, page_id)
);
CREATE INDEX message_link_pages_page ON message_link_pages (page_id);

-- An empty table lets us build the index without reading old messages.
CREATE TABLE message_search (
    message_id bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    -- With its place, as #c and the number of the channel, or #d and that of the
    -- conversation. No word has a #. So the index also finds what is in a small channel.
    words tsvector NOT NULL,
    body text NOT NULL,
    subject text NOT NULL,
    link boolean NOT NULL,
    image boolean NOT NULL
);
CREATE INDEX search_words ON message_search USING gin(words);

CREATE TABLE search_progress (last_id bigint NOT NULL);
INSERT INTO search_progress VALUES (0);

CREATE FUNCTION english_root(w text) RETURNS text LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT (ts_lexize('pg_catalog.english_stem', w))[1]
$$;

CREATE FUNCTION search_vector(tokens text[]) RETURNS tsvector LANGUAGE sql IMMUTABLE AS $$
    SELECT array_to_tsvector(ARRAY(
        SELECT w FROM unnest(tokens) w
        UNION SELECT english_root(w) FROM unnest(tokens) w WHERE english_root(w) IS NOT NULL
    ))
$$;

-- Only generated, quoted lexemes enter the query grammar.
CREATE FUNCTION search_query(tokens text[]) RETURNS tsquery LANGUAGE sql IMMUTABLE AS $$
    SELECT string_agg('(' || quote_literal(w) || ':*' ||
        coalesce(' | ' || quote_literal(english_root(w)), '') || ')', ' & ')::tsquery
    FROM unnest(tokens) w
$$;

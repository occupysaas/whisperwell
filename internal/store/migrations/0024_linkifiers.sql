CREATE TABLE linkifiers (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    position integer NOT NULL UNIQUE DEFERRABLE INITIALLY DEFERRED,
    pattern text NOT NULL UNIQUE,
    url_template text NOT NULL,
    example_input text,
    reverse_template text,
    alternative_url_templates text[] NOT NULL
);

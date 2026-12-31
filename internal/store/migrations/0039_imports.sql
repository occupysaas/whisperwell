-- An import that began. Until it has finished, no server starts.
CREATE TABLE imports (
    one         boolean PRIMARY KEY DEFAULT true CHECK (one),
    fingerprint text NOT NULL,           -- of the export
    step        integer NOT NULL DEFAULT 0, -- how many steps are done
    state       jsonb NOT NULL DEFAULT '{}', -- what later steps need, and the counts
    started_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    finished_at timestamptz
);

-- The first schema. Once this file has run anywhere, never edit it: add
-- 0002_<what>.sql instead. The kit refuses to start on an edited migration.
CREATE TABLE readings (
    id         INTEGER PRIMARY KEY,
    sensor     TEXT    NOT NULL CHECK (length(sensor) BETWEEN 1 AND 40),
    value      REAL    NOT NULL,
    created_at TEXT    NOT NULL -- RFC 3339, UTC
);
CREATE INDEX readings_created ON readings (created_at);

-- One row for each digest occurrence, keyed by the occurrence's due
-- instant, so a second run of the same occurrence replaces the row and
-- never adds one.
CREATE TABLE digests (
    due        TEXT    PRIMARY KEY, -- the occurrence's due instant, UTC
    readings   INTEGER NOT NULL,
    written_at TEXT    NOT NULL
);

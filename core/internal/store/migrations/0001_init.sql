-- Settings are a single row holding the tfparser.v1.Settings message as protobuf JSON.
CREATE TABLE settings (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    data TEXT NOT NULL
);

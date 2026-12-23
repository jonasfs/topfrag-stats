-- The quick scan's player lists: who played in a demo, read from its first live round, so
-- the setup wizard's "Who are you?" can fill in before full parsing gets there.
ALTER TABLE demos ADD COLUMN roster_scanned INTEGER NOT NULL DEFAULT 0;

CREATE TABLE demo_roster (
    demo_id  INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    steam_id INTEGER NOT NULL,
    name     TEXT    NOT NULL,
    PRIMARY KEY (demo_id, steam_id)
) WITHOUT ROWID;
CREATE INDEX demo_roster_player ON demo_roster (steam_id);

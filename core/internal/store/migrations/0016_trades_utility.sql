-- Parser version 6: trades, flashes and utility. NULL / empty until a demo is reparsed.
-- A hit's health damage before it was capped at the health left.
ALTER TABLE hits ADD COLUMN damage INTEGER;
-- The grenades the victim still held, comma-separated, a name per unit ("" for none).
ALTER TABLE kills ADD COLUMN victim_grenades TEXT;

-- Everyone else alive at a kill and where they stood; steam_id NULL for bots.
CREATE TABLE kill_positions (
    demo_id  INTEGER NOT NULL,
    kill_n   INTEGER NOT NULL,
    i        INTEGER NOT NULL,
    steam_id INTEGER,
    side     INTEGER NOT NULL,
    x REAL NOT NULL, y REAL NOT NULL, z REAL NOT NULL,
    PRIMARY KEY (demo_id, kill_n, i),
    FOREIGN KEY (demo_id, kill_n) REFERENCES kills (demo_id, n) ON DELETE CASCADE
) WITHOUT ROWID;

-- A flashbang reaching a player, any side, any angle. victim_speed NULL when unknown.
CREATE TABLE flashes (
    demo_id      INTEGER NOT NULL,
    seq          INTEGER NOT NULL,
    n            INTEGER NOT NULL,
    time_ms      INTEGER NOT NULL,
    thrower      INTEGER,
    victim       INTEGER,
    thrower_side INTEGER NOT NULL,
    victim_side  INTEGER NOT NULL,
    duration_ms  INTEGER NOT NULL,
    angle        REAL    NOT NULL,
    victim_x REAL NOT NULL, victim_y REAL NOT NULL, victim_z REAL NOT NULL,
    victim_speed REAL,
    PRIMARY KEY (demo_id, seq, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

-- A grenade thrown, and where the thrower stood.
CREATE TABLE throws (
    demo_id  INTEGER NOT NULL,
    seq      INTEGER NOT NULL,
    n        INTEGER NOT NULL,
    time_ms  INTEGER NOT NULL,
    thrower  INTEGER,
    side     INTEGER NOT NULL,
    grenade  TEXT    NOT NULL,
    x REAL NOT NULL, y REAL NOT NULL, z REAL NOT NULL,
    PRIMARY KEY (demo_id, seq, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

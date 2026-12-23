-- The round movement chart (parser version 7). Empty until a demo is reparsed.

-- A gun's first shot after its recoil fully recovered, by a player (not a bot). speed is NULL when
-- unknown; max_speed is the weapon's max player speed with the scope as it was (movement
-- inaccuracy starts at 34% of it). side as tfparser.v1.Side.
CREATE TABLE shots (
    demo_id       INTEGER NOT NULL,
    seq           INTEGER NOT NULL,
    n             INTEGER NOT NULL,
    time_ms       INTEGER NOT NULL,
    steam_id      INTEGER NOT NULL,
    side          INTEGER NOT NULL,
    weapon        TEXT    NOT NULL,
    speed         REAL,
    max_speed     REAL    NOT NULL,
    on_ground     INTEGER NOT NULL,
    crouched      INTEGER NOT NULL,
    scoped        INTEGER NOT NULL,
    enemy_in_view INTEGER NOT NULL,
    PRIMARY KEY (demo_id, seq, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

-- Each player's speed through a round, read from the demo again when a round's chart is first
-- opened (the worker's movement mode), and dropped with the round when the demo is reparsed.
-- samples: rate per second from start_ms, units/s capped at 254, 255 where unknown.
CREATE TABLE speed_traces (
    demo_id  INTEGER NOT NULL,
    seq      INTEGER NOT NULL,
    steam_id INTEGER NOT NULL,
    start_ms INTEGER NOT NULL,
    rate     INTEGER NOT NULL,
    samples  BLOB    NOT NULL,
    PRIMARY KEY (demo_id, seq, steam_id),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

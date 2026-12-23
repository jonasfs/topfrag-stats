-- Round swing (parser version 5): when freeze time ended, every hit, and the bomb's events.
-- NULL / empty until a demo is reparsed.
ALTER TABLE rounds ADD COLUMN freeze_ms INTEGER;

-- Damage dealt to a player, in order within the round. attacker is NULL for bots and the world;
-- sides are as tfparser.v1.Side (1 CT, 2 T, 0 unknown).
CREATE TABLE hits (
    demo_id       INTEGER NOT NULL,
    seq           INTEGER NOT NULL,
    n             INTEGER NOT NULL,
    time_ms       INTEGER NOT NULL,
    attacker      INTEGER,
    victim        INTEGER,
    attacker_side INTEGER NOT NULL,
    victim_side   INTEGER NOT NULL,
    health        INTEGER NOT NULL,
    armor         INTEGER NOT NULL,
    health_after  INTEGER NOT NULL,
    hit_group     INTEGER NOT NULL,
    weapon        TEXT    NOT NULL,
    PRIMARY KEY (demo_id, seq, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX hits_victim ON hits (victim) WHERE victim IS NOT NULL;

-- kind: 1 planted, 2 defused, 3 exploded. steam_id is the planter or defuser, NULL when unknown.
CREATE TABLE bomb_events (
    demo_id  INTEGER NOT NULL,
    seq      INTEGER NOT NULL,
    n        INTEGER NOT NULL,
    kind     INTEGER NOT NULL,
    time_ms  INTEGER NOT NULL,
    steam_id INTEGER,
    site     TEXT    NOT NULL,
    PRIMARY KEY (demo_id, seq, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

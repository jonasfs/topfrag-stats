-- Aim encounters: an enemy spotted by a player (the game's spotted flag) after 0.5 s+
-- unspotted, counted for crosshair placement, crosshair height and time to damage. CS2 demos only,
-- from parser 9 on. Keyed by player first within a demo: every query reads one player's rows.
CREATE TABLE aim_encounters (
    demo_id        INTEGER NOT NULL,
    steam_id       INTEGER NOT NULL,
    seq            INTEGER NOT NULL,
    n              INTEGER NOT NULL,
    time_ms        INTEGER NOT NULL,
    enemy_steam_id INTEGER NOT NULL,
    weapon         TEXT    NOT NULL,
    -- Hundredths of a degree; height NULL when the placement wasn't under 45°.
    placement      INTEGER NOT NULL,
    height         INTEGER,
    -- NULL without damage in the encounter.
    ttd_ms         INTEGER,
    PRIMARY KEY (demo_id, steam_id, seq, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

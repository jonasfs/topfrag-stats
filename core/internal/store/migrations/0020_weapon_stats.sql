-- Weapon stats (parser version 8). NULL / empty until a demo is reparsed.

-- What the victim held when they died, a CS2 icon name; NULL when unknown or parsed before 8.
ALTER TABLE kills ADD COLUMN victim_weapon TEXT;

-- Shots a player fired with each gun in a round: one per trigger pull, so a shotgun blast counts
-- once. Bots aren't counted.
CREATE TABLE gun_shots (
    demo_id  INTEGER NOT NULL,
    seq      INTEGER NOT NULL,
    steam_id INTEGER NOT NULL,
    weapon   TEXT    NOT NULL,
    shots    INTEGER NOT NULL,
    PRIMARY KEY (demo_id, seq, steam_id, weapon),
    FOREIGN KEY (demo_id, seq, steam_id) REFERENCES round_players (demo_id, seq, steam_id) ON DELETE CASCADE
) WITHOUT ROWID;

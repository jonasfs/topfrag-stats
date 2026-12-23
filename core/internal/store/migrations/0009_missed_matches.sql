-- What the Game Coordinator says about a match whose demo couldn't be had, decoded from
-- downloads.info: shown in the match list as "Demo unavailable".
ALTER TABLE downloads ADD COLUMN score0 INTEGER;
ALTER TABLE downloads ADD COLUMN score1 INTEGER;
-- tfparser.v1.GameMode when the Game Coordinator tells it (Wingman); NULL otherwise.
ALTER TABLE downloads ADD COLUMN mode INTEGER;
ALTER TABLE downloads ADD COLUMN duration_ms INTEGER;

-- The players' totals, as the Game Coordinator counts them (they can lag the match's very end).
CREATE TABLE download_players (
    share_code TEXT    NOT NULL REFERENCES downloads (share_code) ON DELETE CASCADE,
    steam_id   INTEGER NOT NULL,
    team       INTEGER NOT NULL,
    kills      INTEGER NOT NULL,
    assists    INTEGER NOT NULL,
    deaths     INTEGER NOT NULL,
    score      INTEGER NOT NULL,
    mvps       INTEGER NOT NULL,
    PRIMARY KEY (share_code, steam_id)
);
CREATE INDEX download_players_steam_id ON download_players (steam_id);

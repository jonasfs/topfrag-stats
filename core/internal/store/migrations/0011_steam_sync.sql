-- The Steam sync: current Steam names, avatars and bans, checked on a schedule.
ALTER TABLE players ADD COLUMN steam_name TEXT;
-- Steam's avatar hash and image URL; the image itself is cached as avatars/<hash>.jpg in the data
-- folder.
ALTER TABLE players ADD COLUMN avatar_hash TEXT;
ALTER TABLE players ADD COLUMN avatar_url TEXT;
-- Last check of the profile and bans; NULL until the first, which only records a baseline.
ALTER TABLE players ADD COLUMN synced_at INTEGER;
ALTER TABLE players ADD COLUMN vac_banned INTEGER NOT NULL DEFAULT 0;
ALTER TABLE players ADD COLUMN game_bans INTEGER NOT NULL DEFAULT 0;
-- When the current ban started, from Steam's "days since last ban"; NULL when not banned. Matches
-- played before it show the "banned later" marker.
ALTER TABLE players ADD COLUMN banned_since INTEGER;
CREATE INDEX players_synced ON players (synced_at);

-- Every change of a player's ban status, dated when it was noticed. Bans found by the first
-- check are dated from Steam's "days since last ban" and marked baseline: they never notify.
CREATE TABLE ban_changes (
    steam_id   INTEGER NOT NULL,
    -- tfparser.v1.BanChange.Kind: 1 VAC banned, 2 game banned, 3 unbanned.
    kind       INTEGER NOT NULL,
    noticed_at INTEGER NOT NULL,
    baseline   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (steam_id, noticed_at, kind)
) WITHOUT ROWID;

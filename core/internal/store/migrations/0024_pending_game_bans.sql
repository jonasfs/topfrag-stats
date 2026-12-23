-- Game bans wait before they count: Steam reports competitive cooldowns
-- as game bans too, and only time tells them apart. game_bans now counts those that outlasted
-- every cooldown; a newer one waits here: when it was noticed, and whether the player's first check
-- found it (it never notifies).
ALTER TABLE players ADD COLUMN pending_game_ban INTEGER;
ALTER TABLE players ADD COLUMN pending_baseline INTEGER NOT NULL DEFAULT 0;

-- Game bans under 30 days old that were already showing go back to waiting.
UPDATE players SET
    pending_game_ban = banned_since,
    pending_baseline = EXISTS (SELECT 1 FROM ban_changes c
        WHERE c.steam_id = players.steam_id AND c.kind = 2 AND c.noticed_at = players.banned_since AND c.baseline),
    game_bans = 0,
    banned_since = NULL
WHERE game_bans > 0 AND NOT vac_banned AND banned_since > (unixepoch() - 30 * 86400) * 1000;
DELETE FROM ban_changes WHERE kind = 2 AND EXISTS (SELECT 1 FROM players p
    WHERE p.steam_id = ban_changes.steam_id AND p.pending_game_ban = ban_changes.noticed_at);

-- Game bans lifted within 30 days were cooldowns: both entries leave the history.
CREATE TEMP TABLE lifted AS
    SELECT b.steam_id, b.noticed_at AS banned_at, u.noticed_at AS lifted_at
    FROM ban_changes b JOIN ban_changes u ON u.steam_id = b.steam_id AND u.kind = 3
        AND u.noticed_at > b.noticed_at AND u.noticed_at - b.noticed_at < 30 * 86400000
    WHERE b.kind = 2 AND NOT EXISTS (SELECT 1 FROM ban_changes o
        WHERE o.steam_id = b.steam_id AND o.noticed_at > b.noticed_at AND o.noticed_at < u.noticed_at);
DELETE FROM ban_changes WHERE EXISTS (SELECT 1 FROM lifted l WHERE l.steam_id = ban_changes.steam_id
    AND ((ban_changes.kind = 2 AND ban_changes.noticed_at = l.banned_at)
        OR (ban_changes.kind = 3 AND ban_changes.noticed_at = l.lifted_at)));
DROP TABLE lifted;

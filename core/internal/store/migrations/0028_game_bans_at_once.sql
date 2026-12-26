-- Game bans count at once again: competitive cooldowns aren't reported as game bans after all. The
-- ones waiting become normal bans, dated when they were noticed; a VAC ban keeps its own date.
INSERT OR IGNORE INTO ban_changes (steam_id, kind, noticed_at, baseline)
    SELECT steam_id, 2, pending_game_ban, pending_baseline FROM players WHERE pending_game_ban IS NOT NULL;
UPDATE players SET
    game_bans = game_bans + 1,
    banned_since = CASE WHEN vac_banned THEN banned_since ELSE pending_game_ban END
WHERE pending_game_ban IS NOT NULL;
ALTER TABLE players DROP COLUMN pending_game_ban;
ALTER TABLE players DROP COLUMN pending_baseline;

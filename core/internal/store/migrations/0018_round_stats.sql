-- Trade, flash and utility stats ('s parser 6 list), computed by the daemon from the stored events
-- (roundstats): per player and round, NULL until computed or for demos parsed before parser 6.
-- rounds.stats_version is the roundstats.Version the round was computed with.
ALTER TABLE round_players ADD COLUMN trade_kills INTEGER;
ALTER TABLE round_players ADD COLUMN missed_trades INTEGER;
ALTER TABLE round_players ADD COLUMN missed_trades_attempted INTEGER;
ALTER TABLE round_players ADD COLUMN untradeable_death INTEGER;
ALTER TABLE round_players ADD COLUMN flash_kills INTEGER;
ALTER TABLE round_players ADD COLUMN reposition_flashes INTEGER;
ALTER TABLE round_players ADD COLUMN team_flash_deaths INTEGER;
ALTER TABLE round_players ADD COLUMN unused_utility INTEGER;
ALTER TABLE round_players ADD COLUMN he_damage INTEGER;
ALTER TABLE round_players ADD COLUMN fire_damage INTEGER;
ALTER TABLE round_players ADD COLUMN utility_kills INTEGER;
ALTER TABLE rounds ADD COLUMN stats_version INTEGER;

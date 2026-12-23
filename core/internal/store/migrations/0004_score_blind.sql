-- In-game score and enemy blind time (parser version 2). NULL for demos parsed before, until they
-- are reparsed.
ALTER TABLE demo_players ADD COLUMN score INTEGER;
ALTER TABLE demo_players ADD COLUMN enemy_blind_ms INTEGER;
ALTER TABLE round_players ADD COLUMN score INTEGER;
ALTER TABLE round_players ADD COLUMN enemy_blind_ms INTEGER;

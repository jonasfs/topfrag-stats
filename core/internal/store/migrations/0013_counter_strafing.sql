-- Counter-strafing (parser version 3): rifle shots and the sum of their movement penalties. NULL for
-- demos parsed before, until they are reparsed.
ALTER TABLE demo_players ADD COLUMN shots INTEGER;
ALTER TABLE demo_players ADD COLUMN move_penalty REAL;

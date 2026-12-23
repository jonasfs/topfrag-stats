-- Round swing, computed by the daemon after parsing: each player's swing in the round and each
-- kill's swing for the killer's side, in win probability (-1..1). NULL until computed, or when the
-- round can't be (older parses, bots, partial rounds). swing_generation is the model the round was
-- last computed with; a refit computes every round again.
ALTER TABLE round_players ADD COLUMN swing REAL;
ALTER TABLE kills ADD COLUMN swing REAL;
ALTER TABLE rounds ADD COLUMN swing_generation INTEGER;

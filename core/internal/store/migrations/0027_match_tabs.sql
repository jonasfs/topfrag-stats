-- Teammates' kills the player's grenades set up, in place of the flash and utility kills shown
-- before; roundstats version 2 computes it for the rounds already stored.
ALTER TABLE round_players ADD COLUMN utility_assists INTEGER;
-- The player's deaths a teammate traded or was near enough to trade, and of those the ones a teammate
-- tried to; traded says which succeeded.
ALTER TABLE round_players ADD COLUMN trade_death_opportunities INTEGER;
ALTER TABLE round_players ADD COLUMN trade_death_attempts INTEGER;

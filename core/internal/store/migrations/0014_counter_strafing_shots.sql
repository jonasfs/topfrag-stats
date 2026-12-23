-- Counter-strafing as Leetify defines it (parser version 4): the bad shots among the counted ones.
-- move_penalty (version 3's sum of penalties) is no longer written or read. NULL until reparsed.
ALTER TABLE demo_players ADD COLUMN bad_shots INTEGER;

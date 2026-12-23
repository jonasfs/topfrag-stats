-- Matches from Steam's own match history, kept with the ones known from the Game Coordinator:
-- downloads.state 5, their share_code made up ("steam:…"), since the page has none.
ALTER TABLE downloads ADD COLUMN game INTEGER NOT NULL DEFAULT 2; -- tfparser.v1.Game
ALTER TABLE downloads ADD COLUMN map TEXT;
-- The library's demo of this match, once it has one: the match then isn't listed without its demo.
ALTER TABLE downloads ADD COLUMN demo_id INTEGER REFERENCES demos (id) ON DELETE SET NULL;
CREATE INDEX downloads_demo ON downloads (demo_id);
CREATE INDEX downloads_played_at ON downloads (played_at);
ALTER TABLE download_players ADD COLUMN name TEXT;
ALTER TABLE download_players ADD COLUMN headshots INTEGER;

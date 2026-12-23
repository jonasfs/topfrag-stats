-- What's needed to retry a failed download without the Game Coordinator: the demo link and
-- the match for the .dem.info file.
ALTER TABLE downloads ADD COLUMN demo_url TEXT;
ALTER TABLE downloads ADD COLUMN info BLOB;

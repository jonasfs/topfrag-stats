-- The Compare tab's queries join matches by their primary demo once per round: without an
-- index each of those joins scanned the matches table.
CREATE INDEX matches_primary_demo ON matches (primary_demo);

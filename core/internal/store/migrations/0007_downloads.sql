-- Matches the downloader handled: the demo it wrote, or why there's none. A match two linked
-- accounts played together is fetched once, and an expired demo isn't asked for again.
CREATE TABLE downloads (
    -- From Valve's share code, the same for every player of the match.
    share_code TEXT    PRIMARY KEY,
    match_id   INTEGER NOT NULL,
    played_at  INTEGER,
    -- 1 downloaded, 2 demo expired, 3 unknown to the Game Coordinator.
    state      INTEGER NOT NULL,
    path       TEXT,
    at         INTEGER NOT NULL
);

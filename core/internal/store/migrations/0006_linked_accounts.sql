-- Accounts whose matches are downloaded. The game authentication code is a secret and lives in
-- the secret store, not here.
CREATE TABLE linked_accounts (
    steam_id      INTEGER PRIMARY KEY,
    -- The newest match known in the account's chain of share codes.
    last_code     TEXT    NOT NULL,
    -- 1 until the match of the code given when linking is downloaded too, not only the ones after.
    start_pending INTEGER NOT NULL DEFAULT 1,
    last_match_at INTEGER,
    -- tfparser.v1.LinkedAccount.DownloadStatus as last seen.
    status        INTEGER NOT NULL DEFAULT 0,
    added_at      INTEGER NOT NULL
);

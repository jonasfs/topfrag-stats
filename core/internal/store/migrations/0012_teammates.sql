-- Regular teammates (the profile's Teammates tab and the "Solo queue" filter): a player's
-- Steam friends who've been on their team, when their friends list could be read, otherwise
-- anyone on their team in 5 or more matches; minus the ones the user hid.

-- The last friends list fetch per player: status 1 read, 2 private.
CREATE TABLE friend_lists (
    owner      INTEGER PRIMARY KEY,
    status     INTEGER NOT NULL,
    fetched_at INTEGER NOT NULL
);

CREATE TABLE friends (
    owner    INTEGER NOT NULL,
    steam_id INTEGER NOT NULL,
    since    INTEGER,
    PRIMARY KEY (owner, steam_id)
) WITHOUT ROWID;

CREATE TABLE hidden_teammates (
    owner    INTEGER NOT NULL,
    steam_id INTEGER NOT NULL,
    PRIMARY KEY (owner, steam_id)
) WITHOUT ROWID;

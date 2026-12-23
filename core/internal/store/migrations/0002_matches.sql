-- Demos, matches and parsed data.
-- Enums are stored as their protobuf numbers. Times are Unix milliseconds, durations milliseconds.
-- SteamIDs are SteamID64; round signatures are uint64 stored bit for bit as INTEGER.

-- One row per content hash (BLAKE3). All parsed data hangs off the demo, not a file.
CREATE TABLE demos (
    id                   INTEGER PRIMARY KEY,
    hash                 BLOB    NOT NULL UNIQUE,
    -- 0 pending, 1 parsed, 2 failed.
    status               INTEGER NOT NULL DEFAULT 0,
    -- The parser version that produced the data or the failure; reparsed when the app's is newer.
    parser_version       INTEGER,
    parsed_at            INTEGER,
    error                TEXT,
    warning              TEXT,
    match_id             INTEGER REFERENCES matches (id) ON DELETE SET NULL,
    -- When the match was played and where that came from: 1 .info file, 2 file name, 3 file
    -- modification time (best first).
    played_at            INTEGER,
    date_source          INTEGER,

    -- From the parse result.
    demoinfocs_version   TEXT,
    game                 INTEGER,
    map                  TEXT,
    server_name          TEXT,
    duration_ms          INTEGER,
    partial              INTEGER,
    first_recorded_round INTEGER,
    last_recorded_round  INTEGER,
    source               INTEGER,
    mode                 INTEGER,
    match_source         INTEGER
);
CREATE INDEX demos_match ON demos (match_id);
CREATE INDEX demos_status ON demos (status, parser_version);

-- One row per path on disk. Unchanged size and modification time mean no re-hash.
CREATE TABLE files (
    path        TEXT    PRIMARY KEY,
    size        INTEGER NOT NULL,
    modified_at INTEGER NOT NULL,
    demo_id     INTEGER NOT NULL REFERENCES demos (id),
    seen_at     INTEGER NOT NULL
);
CREATE INDEX files_demo ON files (demo_id);

-- One row per real match: a group of demos of the same game.
CREATE TABLE matches (
    id             INTEGER PRIMARY KEY,
    -- The demo whose stats are shown; 1 when the user picked it, so imports keep it.
    primary_demo   INTEGER REFERENCES demos (id) ON DELETE SET NULL,
    primary_manual INTEGER NOT NULL DEFAULT 0,
    -- Best date among the match's demos.
    played_at      INTEGER,
    date_source    INTEGER
);

-- Pairs the user split apart: grouping never merges them again.
CREATE TABLE never_merge (
    demo_a INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    demo_b INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    PRIMARY KEY (demo_a, demo_b),
    CHECK (demo_a < demo_b)
) WITHOUT ROWID;

-- One row per SteamID, with the name from the most recent demo.
CREATE TABLE players (
    steam_id     INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL,
    last_seen_at INTEGER
);

-- Teams by index: team 0 was CT in the first recorded round.
CREATE TABLE demo_teams (
    demo_id    INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    team       INTEGER NOT NULL,
    name       TEXT    NOT NULL,
    final_side INTEGER NOT NULL,
    score      INTEGER NOT NULL,
    PRIMARY KEY (demo_id, team)
) WITHOUT ROWID;

-- Match totals per player, over counted rounds.
CREATE TABLE demo_players (
    demo_id           INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    steam_id          INTEGER NOT NULL REFERENCES players (steam_id),
    -- Name used in this match.
    name              TEXT    NOT NULL,
    team              INTEGER NOT NULL,
    rounds_played     INTEGER NOT NULL,
    kills             INTEGER NOT NULL,
    deaths            INTEGER NOT NULL,
    assists           INTEGER NOT NULL,
    damage            INTEGER NOT NULL,
    headshot_kills    INTEGER NOT NULL,
    team_kills        INTEGER NOT NULL,
    kast_rounds       INTEGER NOT NULL,
    enemies_flashed   INTEGER NOT NULL,
    teammates_flashed INTEGER NOT NULL,
    opening_kills     INTEGER NOT NULL,
    opening_deaths    INTEGER NOT NULL,
    clutches          INTEGER NOT NULL,
    clutches_won      INTEGER NOT NULL,
    rounds_with_1k    INTEGER NOT NULL,
    rounds_with_2k    INTEGER NOT NULL,
    rounds_with_3k    INTEGER NOT NULL,
    rounds_with_4k    INTEGER NOT NULL,
    rounds_with_5k    INTEGER NOT NULL,
    utility_damage    INTEGER NOT NULL,
    mvps              INTEGER NOT NULL,
    -- Rank after the match, NULL when unranked. rank_type: 1 Premier, 2 Competitive (CS2, per
    -- map), 3 Wingman, 4 CSGO matchmaking, 0 unknown (pre-2019 CSGO demos). rank_change is NULL
    -- when the match-end update isn't in the demo.
    rank_type         INTEGER,
    rank              INTEGER,
    rank_change       INTEGER,
    PRIMARY KEY (demo_id, steam_id)
) WITHOUT ROWID;
CREATE INDEX demo_players_player ON demo_players (steam_id);

-- Every round seen, in order; seq is the position, since a restored round and its replay share a
-- number.
CREATE TABLE rounds (
    demo_id      INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    seq          INTEGER NOT NULL,
    number       INTEGER NOT NULL,
    -- -1 when the round has no result.
    winner_team  INTEGER NOT NULL,
    winner_side  INTEGER NOT NULL,
    end_reason   INTEGER NOT NULL,
    score_team0  INTEGER NOT NULL,
    score_team1  INTEGER NOT NULL,
    restored     INTEGER NOT NULL,
    recording    INTEGER NOT NULL,
    duration_ms  INTEGER NOT NULL,
    buy_team0    INTEGER NOT NULL,
    buy_team1    INTEGER NOT NULL,
    -- Fingerprint for grouping; 0 for partially recorded rounds.
    signature    INTEGER NOT NULL,
    PRIMARY KEY (demo_id, seq)
) WITHOUT ROWID;
CREATE INDEX rounds_signature ON rounds (signature) WHERE signature != 0;

CREATE TABLE round_players (
    demo_id            INTEGER NOT NULL,
    seq                INTEGER NOT NULL,
    steam_id           INTEGER NOT NULL,
    team               INTEGER NOT NULL,
    side               INTEGER NOT NULL,
    kills              INTEGER NOT NULL,
    deaths             INTEGER NOT NULL,
    assists            INTEGER NOT NULL,
    damage             INTEGER NOT NULL,
    headshot_kills     INTEGER NOT NULL,
    survived           INTEGER NOT NULL,
    traded             INTEGER NOT NULL,
    kast               INTEGER NOT NULL,
    enemies_flashed    INTEGER NOT NULL,
    teammates_flashed  INTEGER NOT NULL,
    opening_kill       INTEGER NOT NULL,
    opening_death      INTEGER NOT NULL,
    utility_damage     INTEGER NOT NULL,
    mvp                INTEGER NOT NULL,
    -- Economy: all NULL when the buy period wasn't recorded.
    money_at_start     INTEGER,
    money_spent        INTEGER,
    equipment_value    INTEGER,
    spent_on_teammates INTEGER,
    armor              INTEGER,
    helmet             INTEGER,
    defuse_kit         INTEGER,
    PRIMARY KEY (demo_id, seq, steam_id),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX round_players_player ON round_players (steam_id);

-- Weapons and grenades in a player's loadout. buyer is set when a teammate paid for them; a stack
-- can split into a bought and a gifted row of the same item.
CREATE TABLE loadout_items (
    demo_id  INTEGER NOT NULL,
    seq      INTEGER NOT NULL,
    steam_id INTEGER NOT NULL,
    item     TEXT    NOT NULL,
    count    INTEGER NOT NULL,
    buyer    INTEGER,
    FOREIGN KEY (demo_id, seq, steam_id) REFERENCES round_players (demo_id, seq, steam_id) ON DELETE CASCADE
);
CREATE INDEX loadout_items_round ON loadout_items (demo_id, seq, steam_id);
CREATE INDEX loadout_items_buyer ON loadout_items (buyer) WHERE buyer IS NOT NULL;

CREATE TABLE clutches (
    demo_id  INTEGER NOT NULL,
    seq      INTEGER NOT NULL,
    steam_id INTEGER NOT NULL,
    team     INTEGER NOT NULL,
    side     INTEGER NOT NULL,
    versus   INTEGER NOT NULL,
    won      INTEGER NOT NULL,
    PRIMARY KEY (demo_id, seq, team),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;

-- SteamIDs are NULL for bots, the world, or no assister. Positions are NULL when unknown.
CREATE TABLE kills (
    demo_id        INTEGER NOT NULL,
    seq            INTEGER NOT NULL,
    -- Order of the kill in the demo.
    n              INTEGER NOT NULL,
    time_ms        INTEGER NOT NULL,
    killer         INTEGER,
    victim         INTEGER,
    assister       INTEGER,
    weapon         TEXT    NOT NULL,
    headshot       INTEGER NOT NULL,
    wallbang       INTEGER NOT NULL,
    flash_assist   INTEGER NOT NULL,
    team_kill      INTEGER NOT NULL,
    opening        INTEGER NOT NULL,
    killer_x       REAL, killer_y REAL, killer_z REAL,
    victim_x       REAL, victim_y REAL, victim_z REAL,
    PRIMARY KEY (demo_id, n),
    FOREIGN KEY (demo_id, seq) REFERENCES rounds (demo_id, seq) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX kills_round ON kills (demo_id, seq);
CREATE INDEX kills_killer ON kills (killer) WHERE killer IS NOT NULL;
CREATE INDEX kills_victim ON kills (victim) WHERE victim IS NOT NULL;

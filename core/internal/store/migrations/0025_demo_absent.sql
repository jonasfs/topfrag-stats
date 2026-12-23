-- Players of a match who were on a team but never played a round, for its scoreboard only: apart
-- from demo_players, whose rows count as matches played.
CREATE TABLE demo_absent (
    demo_id  INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    steam_id INTEGER NOT NULL,
    name     TEXT    NOT NULL,
    team     INTEGER NOT NULL,
    PRIMARY KEY (demo_id, steam_id)
) WITHOUT ROWID;

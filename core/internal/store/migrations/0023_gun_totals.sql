-- The Weapons tab's numbers per demo: each player's gun rounds summed by gun and the enemy's
-- buy, filled when a demo is saved and when its round swing is. The tab sums these rows instead of
-- joining every round's hits, shots and kills (26 s over a library of 2,200 demos).
CREATE TABLE gun_totals (
    demo_id              INTEGER NOT NULL REFERENCES demos (id) ON DELETE CASCADE,
    steam_id             INTEGER NOT NULL,
    weapon               TEXT    NOT NULL,
    enemy_buy            INTEGER NOT NULL,
    rounds               INTEGER NOT NULL,
    kills                INTEGER NOT NULL,
    headshot_kills       INTEGER NOT NULL,
    opening_kills        INTEGER NOT NULL,
    deaths               INTEGER NOT NULL,
    opening_deaths       INTEGER NOT NULL,
    damage               INTEGER NOT NULL,
    shots                INTEGER NOT NULL,
    hit_shots            INTEGER NOT NULL,
    first_shots          INTEGER NOT NULL,
    accurate_first_shots INTEGER NOT NULL,
    swing_sum            REAL    NOT NULL,
    swing_rounds         INTEGER NOT NULL,
    PRIMARY KEY (demo_id, steam_id, weapon, enemy_buy)
) WITHOUT ROWID;

-- 1 once a demo's gun_totals are filled; demos parsed before this migration are filled in the
-- background at start-up.
ALTER TABLE demos ADD COLUMN guns_totaled INTEGER NOT NULL DEFAULT 0;

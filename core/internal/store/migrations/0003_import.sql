-- Import pipeline: watched folders, files that went missing, failure details.

CREATE TABLE demo_folders (
    path     TEXT    PRIMARY KEY,
    added_at INTEGER NOT NULL
);

-- 0 when a scan no longer finds the file: its stats stay, the demo is "source missing" if no other
-- file has it.
ALTER TABLE files ADD COLUMN present INTEGER NOT NULL DEFAULT 1;

-- parse.v1.FailureKind, and the Go stack of a panic or crash, for the exported report.
ALTER TABLE demos ADD COLUMN failure_kind INTEGER;
ALTER TABLE demos ADD COLUMN failure_stack TEXT;

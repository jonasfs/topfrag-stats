-- Small values the daemon keeps for itself, never served by the API (e.g. the GSI token).
CREATE TABLE daemon_state (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

package store

import (
	"context"
	"database/sql"
	"errors"
)

// The round movement chart (parser 7): each player's first shots, stored with the parse, and their
// speed through the round, read from the demo again when a round's chart is first opened.

// Shot is a gun's first shot after its recoil fully recovered.
type Shot struct {
	TimeMs   int64
	SteamID  int64
	Weapon   string
	Speed    sql.NullFloat64
	MaxSpeed float64
	// OnGround, Crouched, Scoped and EnemyInView are as when it was fired.
	OnGround, Crouched, Scoped, EnemyInView bool
}

// RoundShots lists a round's first shots in order.
func (s *Store) RoundShots(ctx context.Context, demoID int64, seq int) ([]Shot, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT time_ms, steam_id, weapon, speed, max_speed, on_ground, crouched, scoped,
		enemy_in_view FROM shots WHERE demo_id = ? AND seq = ? ORDER BY n`, demoID, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Shot
	for rows.Next() {
		var sh Shot
		if err := rows.Scan(&sh.TimeMs, &sh.SteamID, &sh.Weapon, &sh.Speed, &sh.MaxSpeed, &sh.OnGround, &sh.Crouched,
			&sh.Scoped, &sh.EnemyInView); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// SpeedTrace is a player's speed through a round: Rate samples a second from StartMs, in units per
// second capped at 254, 255 where unknown.
type SpeedTrace struct {
	SteamID int64
	StartMs int64
	Rate    int
	Samples []byte
}

// SpeedTraces lists a round's speed traces; ok is false when the demo's weren't read yet.
func (s *Store) SpeedTraces(ctx context.Context, demoID int64, seq int) (traces []SpeedTrace, ok bool, err error) {
	if err := s.read.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM speed_traces WHERE demo_id = ?)`, demoID).Scan(&ok); err != nil || !ok {
		return nil, false, err
	}
	rows, err := s.read.QueryContext(ctx, `SELECT steam_id, start_ms, rate, samples FROM speed_traces
		WHERE demo_id = ? AND seq = ?`, demoID, seq)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var t SpeedTrace
		if err := rows.Scan(&t.SteamID, &t.StartMs, &t.Rate, &t.Samples); err != nil {
			return nil, false, err
		}
		traces = append(traces, t)
	}
	return traces, true, rows.Err()
}

// TraceSource is where a demo's speed traces are read from.
type TraceSource struct {
	DemoID        int64
	ParsedAt      int64
	ParserVersion int
	// Path is a file of the demo that's still there; empty when none is.
	Path string
}

// TraceSourceOf finds the demo's file and its parse.
func (s *Store) TraceSourceOf(ctx context.Context, demoID int64) (TraceSource, error) {
	src := TraceSource{DemoID: demoID}
	var parsedAt sql.NullInt64
	var version sql.NullInt64
	if err := s.read.QueryRowContext(ctx, `SELECT parsed_at, parser_version FROM demos WHERE id = ?`, demoID).Scan(&parsedAt, &version); err != nil {
		return src, err
	}
	src.ParsedAt, src.ParserVersion = parsedAt.Int64, int(version.Int64)
	err := s.read.QueryRowContext(ctx, `SELECT path FROM files WHERE demo_id = ? AND present = 1 ORDER BY seen_at DESC LIMIT 1`,
		demoID).Scan(&src.Path)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return src, err
}

// RoundTraces are one round's speed traces, by its seq; Number checks it's the stored round.
type RoundTraces struct {
	Seq, Number int
	Traces      []SpeedTrace
}

// ErrRoundsChanged means the demo read again doesn't have the stored rounds.
var ErrRoundsChanged = errors.New("the demo's rounds don't match the stored ones")

// SaveSpeedTraces stores a demo's speed traces, unless it was parsed again since src was read.
func (s *Store) SaveSpeedTraces(ctx context.Context, src TraceSource, rounds []RoundTraces) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var parsedAt sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT parsed_at FROM demos WHERE id = ?`, src.DemoID).Scan(&parsedAt); err == sql.ErrNoRows {
		return nil
	} else if err != nil {
		return err
	}
	if !parsedAt.Valid || parsedAt.Int64 != src.ParsedAt {
		return nil
	}
	numbers := map[int]int{}
	rows, err := tx.QueryContext(ctx, `SELECT seq, number FROM rounds WHERE demo_id = ?`, src.DemoID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var seq, number int
		if err := rows.Scan(&seq, &number); err != nil {
			rows.Close()
			return err
		}
		numbers[seq] = number
	}
	rows.Close()
	if len(numbers) != len(rounds) {
		return ErrRoundsChanged
	}
	for _, r := range rounds {
		if n, ok := numbers[r.Seq]; !ok || n != r.Number {
			return ErrRoundsChanged
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM speed_traces WHERE demo_id = ?`, src.DemoID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO speed_traces VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rounds {
		for _, t := range r.Traces {
			if _, err := stmt.ExecContext(ctx, src.DemoID, r.Seq, t.SteamID, t.StartMs, t.Rate, t.Samples); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// RoundTiming is when a round's freeze time ended (invalid when unknown) and how long it lasted.
func (s *Store) RoundTiming(ctx context.Context, demoID int64, seq int) (freezeMs sql.NullInt64, durationMs int64, err error) {
	err = s.read.QueryRowContext(ctx, `SELECT freeze_ms, duration_ms FROM rounds WHERE demo_id = ? AND seq = ?`, demoID, seq).
		Scan(&freezeMs, &durationMs)
	return freezeMs, durationMs, err
}

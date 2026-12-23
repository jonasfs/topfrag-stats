package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// LinkedAccount is an account whose matches are downloaded.
type LinkedAccount struct {
	SteamID      int64
	Name         string // from its most recent demo, if any
	LastCode     string
	StartPending bool
	LastMatchAt  sql.NullInt64 // Unix ms
	Status       int32
}

// LinkAccount adds an account, or restarts its chain from code if it was linked already.
func (s *Store) LinkAccount(ctx context.Context, steamID int64, code string, status int32) error {
	_, err := s.write.ExecContext(ctx, `
		INSERT INTO linked_accounts (steam_id, last_code, start_pending, status, added_at) VALUES (?, ?, 1, ?, ?)
		ON CONFLICT (steam_id) DO UPDATE SET last_code = excluded.last_code, start_pending = 1, status = excluded.status`,
		steamID, code, status, time.Now().UnixMilli())
	return err
}

func (s *Store) UnlinkAccount(ctx context.Context, steamID int64) error {
	_, err := s.write.ExecContext(ctx, `DELETE FROM linked_accounts WHERE steam_id = ?`, steamID)
	return err
}

func (s *Store) LinkedAccounts(ctx context.Context) ([]LinkedAccount, error) {
	rows, err := s.read.QueryContext(ctx, `
		SELECT a.steam_id, COALESCE(p.name, ''), a.last_code, a.start_pending, a.last_match_at, a.status
		FROM linked_accounts a LEFT JOIN players p ON p.steam_id = a.steam_id ORDER BY a.added_at, a.steam_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LinkedAccount
	for rows.Next() {
		var a LinkedAccount
		if err := rows.Scan(&a.SteamID, &a.Name, &a.LastCode, &a.StartPending, &a.LastMatchAt, &a.Status); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ErrNotLinked means the account isn't linked.
var ErrNotLinked = errors.New("account not linked")

func (s *Store) LinkedAccount(ctx context.Context, steamID int64) (*LinkedAccount, error) {
	all, err := s.LinkedAccounts(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].SteamID == steamID {
			return &all[i], nil
		}
	}
	return nil, ErrNotLinked
}

// AdvanceChain records that the match of code is handled: the chain continues after it.
func (s *Store) AdvanceChain(ctx context.Context, steamID int64, code string, playedAt time.Time) error {
	var at any
	if !playedAt.IsZero() {
		at = playedAt.UnixMilli()
	}
	_, err := s.write.ExecContext(ctx, `UPDATE linked_accounts SET last_code = ?, start_pending = 0,
		last_match_at = COALESCE(?, last_match_at) WHERE steam_id = ?`, code, at, steamID)
	return err
}

func (s *Store) SetAccountStatus(ctx context.Context, steamID int64, status int32) error {
	_, err := s.write.ExecContext(ctx, `UPDATE linked_accounts SET status = ? WHERE steam_id = ?`, status, steamID)
	return err
}

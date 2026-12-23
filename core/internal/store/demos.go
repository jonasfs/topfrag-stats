package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// Demo statuses.
const (
	DemoPending = 0
	DemoParsed  = 1
	DemoFailed  = 2
)

// Rank types in demo_players.rank_type.
const (
	rankUnknown     = 0
	rankPremier     = 1
	rankCompetitive = 2
	rankWingman     = 3
	rankCSGO        = 4
)

// ErrNoDemo means no demo has the given ID.
var ErrNoDemo = errors.New("no such demo")

// File is a path on disk and the demo its content hashes to.
type File struct {
	Path       string
	Size       int64
	ModifiedAt time.Time
	DemoID     int64
}

// AddDemo returns the demo with this content hash, creating a pending one if it's new; created
// says which.
func (s *Store) AddDemo(ctx context.Context, hash []byte) (id int64, created bool, err error) {
	err = s.write.QueryRowContext(ctx,
		`INSERT INTO demos (hash) VALUES (?) ON CONFLICT (hash) DO NOTHING RETURNING id`, hash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.write.QueryRowContext(ctx, `SELECT id FROM demos WHERE hash = ?`, hash).Scan(&id)
		return id, false, err
	}
	return id, err == nil, err
}

// SaveFile records where a demo was seen, replacing what was known about that path.
func (s *Store) SaveFile(ctx context.Context, f File) error {
	_, err := s.write.ExecContext(ctx, `
		INSERT INTO files (path, size, modified_at, demo_id, seen_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (path) DO UPDATE SET size = excluded.size, modified_at = excluded.modified_at,
			demo_id = excluded.demo_id, seen_at = excluded.seen_at`,
		f.Path, f.Size, f.ModifiedAt.UnixMilli(), f.DemoID, time.Now().UnixMilli())
	return err
}

// SaveFailure marks a demo as failed by this parser version; it's retried only by a newer one or
// on request.
// kind is a parse.v1.FailureKind; stack is the Go stack of a panic or crash, if any. Parsed data
// from an earlier version is kept: a failed reparse doesn't lose stats.
// libraries is the parser libraries' versions at the time (parser.Libraries), kept in
// demoinfocs_version: a library update retries the demo once.
func (s *Store) SaveFailure(ctx context.Context, demoID int64, parserVersion int32, kind int32, msg, stack, libraries string) error {
	_, err := s.write.ExecContext(ctx, `
		UPDATE demos SET status = ?, parser_version = ?, parsed_at = ?, error = ?, warning = NULL,
			failure_kind = ?, failure_stack = ?, demoinfocs_version = ?
		WHERE id = ?`,
		DemoFailed, parserVersion, time.Now().UnixMilli(), msg, kind, nullString(stack), nullString(libraries), demoID)
	return err
}

// SaveParse replaces a demo's parsed data in one transaction: readers see the old data or the new,
// never a mix, and a crash keeps the old.
func (s *Store) SaveParse(ctx context.Context, demoID int64, res *parsev1.ParseResult) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var playedAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT played_at FROM demos WHERE id = ?`, demoID).Scan(&playedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoDemo
	} else if err != nil {
		return err
	}
	// Rounds cascade to their players, loadouts, clutches, kills (and their positions), hits, bomb
	// events, flashes, throws, shots, gun shots and speed traces.
	for _, table := range []string{"demo_teams", "demo_players", "demo_absent", "rounds"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE demo_id = ?`, demoID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE demos SET status = ?, parser_version = ?, parsed_at = ?, error = NULL, warning = ?,
			failure_kind = NULL, failure_stack = NULL,
			demoinfocs_version = ?, game = ?, map = ?, server_name = ?, duration_ms = ?, partial = ?,
			first_recorded_round = ?, last_recorded_round = ?, source = ?, mode = ?, match_source = ?
		WHERE id = ?`,
		DemoParsed, res.GetParserVersion(), time.Now().UnixMilli(), nullString(res.GetWarning()),
		res.GetDemoinfocsVersion(), res.GetGame(), res.GetMap(), res.GetServerName(), res.GetDuration().AsDuration().Milliseconds(),
		res.GetPartial(), res.GetFirstRecordedRound(), res.GetLastRecordedRound(), res.GetSource(), res.GetMode(), res.GetMatchSource(),
		demoID); err != nil {
		return err
	}

	for i, t := range res.GetTeams() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO demo_teams VALUES (?, ?, ?, ?, ?)`,
			demoID, i, t.GetName(), t.GetFinalSide(), t.GetScore()); err != nil {
			return err
		}
	}

	for _, p := range res.GetPlayers() {
		// The name from the most recent demo wins; undated demos only fill in unknown players.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO players (steam_id, name, last_seen_at) VALUES (?, ?, ?)
			ON CONFLICT (steam_id) DO UPDATE SET name = excluded.name, last_seen_at = excluded.last_seen_at
			WHERE excluded.last_seen_at >= COALESCE(players.last_seen_at, 0)`,
			int64(p.GetSteamId()), p.GetName(), playedAt); err != nil {
			return err
		}
		t := p.GetTotals()
		rankType, rank, change := rankColumns(p.GetRank())
		if _, err := tx.ExecContext(ctx, `INSERT INTO demo_players VALUES
			(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?)`,
			demoID, int64(p.GetSteamId()), p.GetName(), p.GetTeam(),
			t.GetRoundsPlayed(), t.GetKills(), t.GetDeaths(), t.GetAssists(), t.GetDamage(), t.GetHeadshotKills(), t.GetTeamKills(),
			t.GetKastRounds(), t.GetEnemiesFlashed(), t.GetTeammatesFlashed(), t.GetOpeningKills(), t.GetOpeningDeaths(),
			t.GetClutches(), t.GetClutchesWon(),
			t.GetRoundsWith_1K(), t.GetRoundsWith_2K(), t.GetRoundsWith_3K(), t.GetRoundsWith_4K(), t.GetRoundsWith_5K(),
			t.GetUtilityDamage(), t.GetMvps(), rankType, rank, change,
			t.GetScore(), t.GetEnemyBlindTime().AsDuration().Milliseconds(), t.GetShots(), t.GetBadShots()); err != nil {
			return err
		}
	}

	for _, p := range res.GetAbsent() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO demo_absent VALUES (?, ?, ?, ?)`,
			demoID, int64(p.GetSteamId()), p.GetName(), p.GetTeam()); err != nil {
			return err
		}
	}

	for seq, r := range res.GetRounds() {
		scores, buys := r.GetScoresAfter(), r.GetBuyTypes()
		var freeze any // NULL when freeze time's end wasn't recorded
		if r.GetFreezeTime() != nil {
			freeze = r.GetFreezeTime().AsDuration().Milliseconds()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rounds VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL)`,
			demoID, seq, r.GetNumber(), r.GetWinnerTeam(), r.GetWinnerSide(), r.GetEndReason(),
			index(scores, 0), index(scores, 1), r.GetRestored(), r.GetRecording(), r.GetDuration().AsDuration().Milliseconds(),
			index(buys, 0), index(buys, 1), int64(r.GetSignature()), freeze); err != nil {
			return err
		}
		if err := saveRoundEvents(ctx, tx, demoID, seq, r); err != nil {
			return err
		}
		for _, rp := range r.GetPlayers() {
			if err := saveRoundPlayer(ctx, tx, demoID, seq, rp); err != nil {
				return err
			}
		}
		for _, c := range r.GetClutches() {
			if _, err := tx.ExecContext(ctx, `INSERT INTO clutches VALUES (?, ?, ?, ?, ?, ?, ?)`,
				demoID, seq, int64(c.GetSteamId()), c.GetTeam(), c.GetSide(), c.GetVersus(), c.GetWon()); err != nil {
				return err
			}
		}
	}

	for n, k := range res.GetKills() {
		kp, vp := k.GetKillerPosition(), k.GetVictimPosition()
		if _, err := tx.ExecContext(ctx, `INSERT INTO kills VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?)`,
			demoID, k.GetRoundIndex(), n, k.GetTimeInRound().AsDuration().Milliseconds(),
			nullSteamID(k.GetKillerSteamId()), nullSteamID(k.GetVictimSteamId()), nullSteamID(k.GetAssisterSteamId()),
			k.GetWeapon(), k.GetHeadshot(), k.GetWallbang(), k.GetFlashAssist(), k.GetTeamKill(), k.GetOpening(),
			coord(kp, kp.GetX()), coord(kp, kp.GetY()), coord(kp, kp.GetZ()),
			coord(vp, vp.GetX()), coord(vp, vp.GetY()), coord(vp, vp.GetZ()), strings.Join(k.GetVictimGrenades(), ","), nullString(k.GetVictimWeapon())); err != nil {
			return err
		}
		for i, o := range k.GetOthers() {
			op := o.GetPosition()
			if _, err := tx.ExecContext(ctx, `INSERT INTO kill_positions VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				demoID, n, i, nullSteamID(o.GetSteamId()), o.GetSide(), op.GetX(), op.GetY(), op.GetZ()); err != nil {
				return err
			}
		}
	}
	if err := totalGuns(ctx, tx, demoID); err != nil {
		return err
	}
	return tx.Commit()
}

// saveRoundEvents stores a round's hits and bomb events, with prepared statements: a match
// has a couple of thousand hits.
func saveRoundEvents(ctx context.Context, tx *sql.Tx, demoID int64, seq int, r *parsev1.Round) error {
	if hits := r.GetHits(); len(hits) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO hits VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for n, h := range hits {
			if _, err := stmt.ExecContext(ctx, demoID, seq, n, h.GetTimeInRound().AsDuration().Milliseconds(),
				nullSteamID(h.GetAttackerSteamId()), nullSteamID(h.GetVictimSteamId()), h.GetAttackerSide(), h.GetVictimSide(),
				h.GetHealthDamage(), h.GetArmorDamage(), h.GetHealthAfter(), h.GetHitGroup(), h.GetWeapon(), h.GetRawHealthDamage()); err != nil {
				return err
			}
		}
	}
	for n, f := range r.GetFlashes() {
		var speed any // NULL when unknown
		if f.VictimSpeed != nil {
			speed = f.GetVictimSpeed()
		}
		vp := f.GetVictimPosition()
		if _, err := tx.ExecContext(ctx, `INSERT INTO flashes VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			demoID, seq, n, f.GetTimeInRound().AsDuration().Milliseconds(), nullSteamID(f.GetThrowerSteamId()), nullSteamID(f.GetVictimSteamId()),
			f.GetThrowerSide(), f.GetVictimSide(), f.GetDuration().AsDuration().Milliseconds(), f.GetAngle(),
			vp.GetX(), vp.GetY(), vp.GetZ(), speed); err != nil {
			return err
		}
	}
	for n, t := range r.GetThrows() {
		tp := t.GetPosition()
		if _, err := tx.ExecContext(ctx, `INSERT INTO throws VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			demoID, seq, n, t.GetTimeInRound().AsDuration().Milliseconds(), nullSteamID(t.GetSteamId()), t.GetSide(), t.GetGrenade(),
			tp.GetX(), tp.GetY(), tp.GetZ()); err != nil {
			return err
		}
	}
	if shots := r.GetShots(); len(shots) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO shots VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for n, sh := range shots {
			var speed any // NULL when unknown
			if sh.Speed != nil {
				speed = sh.GetSpeed()
			}
			if _, err := stmt.ExecContext(ctx, demoID, seq, n, sh.GetTimeInRound().AsDuration().Milliseconds(), int64(sh.GetSteamId()),
				sh.GetSide(), sh.GetWeapon(), speed, sh.GetMaxSpeed(), sh.GetOnGround(), sh.GetCrouched(), sh.GetScoped(),
				sh.GetEnemyInView()); err != nil {
				return err
			}
		}
	}
	if aims := r.GetAimEncounters(); len(aims) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO aim_encounters VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for n, a := range aims {
			var height, ttd any // NULL when unset
			if a.Height != nil {
				height = int64(math.Round(float64(a.GetHeight()) * 100))
			}
			if a.TimeToDamage != nil {
				ttd = a.GetTimeToDamage().AsDuration().Milliseconds()
			}
			if _, err := stmt.ExecContext(ctx, demoID, int64(a.GetSteamId()), seq, n, a.GetTimeInRound().AsDuration().Milliseconds(),
				int64(a.GetEnemySteamId()), a.GetWeapon(), int64(math.Round(float64(a.GetPlacement())*100)), height, ttd); err != nil {
				return err
			}
		}
	}
	for n, e := range r.GetBombEvents() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO bomb_events VALUES (?, ?, ?, ?, ?, ?, ?)`,
			demoID, seq, n, e.GetKind(), e.GetTimeInRound().AsDuration().Milliseconds(), nullSteamID(e.GetSteamId()), e.GetSite()); err != nil {
			return err
		}
	}
	return nil
}

func saveRoundPlayer(ctx context.Context, tx *sql.Tx, demoID int64, seq int, rp *parsev1.RoundPlayer) error {
	var money, spent, value, onTeammates, armor, helmet, kit any // NULL without an economy
	e := rp.GetEconomy()
	if e != nil {
		money, spent, value, onTeammates = e.GetMoneyAtStart(), e.GetMoneySpent(), e.GetEquipmentValue(), e.GetSpentOnTeammates()
		armor, helmet, kit = e.GetArmor(), e.GetHelmet(), e.GetDefuseKit()
	}
	steamID := int64(rp.GetSteamId())
	// The trailing NULLs are what the daemon computes after parsing: swing and the round stats.
	if _, err := tx.ExecContext(ctx, `INSERT INTO round_players VALUES
		(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)`,
		demoID, seq, steamID, rp.GetTeam(), rp.GetSide(), rp.GetKills(), rp.GetDeaths(), rp.GetAssists(), rp.GetDamage(),
		rp.GetHeadshotKills(), rp.GetSurvived(), rp.GetTraded(), rp.GetKast(), rp.GetEnemiesFlashed(), rp.GetTeammatesFlashed(),
		rp.GetOpeningKill(), rp.GetOpeningDeath(), rp.GetUtilityDamage(), rp.GetMvp(),
		money, spent, value, onTeammates, armor, helmet, kit,
		rp.GetScore(), rp.GetEnemyBlindTime().AsDuration().Milliseconds()); err != nil {
		return err
	}
	for _, it := range loadoutItems(e, rp.GetGifts()) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO loadout_items VALUES (?, ?, ?, ?, ?, ?)`,
			demoID, seq, steamID, it.item, it.count, it.buyer); err != nil {
			return err
		}
	}
	for _, g := range rp.GetGunShots() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO gun_shots VALUES (?, ?, ?, ?, ?)`,
			demoID, seq, steamID, g.GetWeapon(), g.GetShots()); err != nil {
			return err
		}
	}
	return nil
}

type loadoutItem struct {
	item  string
	count int32
	buyer any // SteamID, or NULL when bought by the player
}

// loadoutItems splits a loadout into rows: each item once, with gifted units on their own rows.
func loadoutItems(e *tfparserv1.Economy, gifts []*parsev1.Gift) []loadoutItem {
	if e == nil {
		return nil
	}
	var names []string
	units := map[string]int32{}
	add := func(name string) {
		if name == "" {
			return
		}
		if units[name] == 0 {
			names = append(names, name)
		}
		units[name]++
	}
	add(e.GetPrimaryWeapon())
	add(e.GetSecondaryWeapon())
	for _, g := range e.GetGrenades() {
		add(g)
	}

	var out []loadoutItem
	for _, name := range names {
		for _, g := range gifts {
			if g.GetItem() != name || units[name] == 0 {
				continue
			}
			n := min(max(g.GetCount(), 1), units[name])
			units[name] -= n
			out = append(out, loadoutItem{item: name, count: n, buyer: int64(g.GetBuyerSteamId())})
		}
		if units[name] > 0 {
			out = append(out, loadoutItem{item: name, count: units[name]})
		}
	}
	return out
}

func rankColumns(r *tfparserv1.Rank) (rankType, rank, change any) {
	if p := r.GetPremier(); p != nil {
		return rankPremier, p.GetRating(), optional(p.Change)
	}
	g := r.GetSkillGroup()
	if g == nil {
		return nil, nil, nil
	}
	t := map[tfparserv1.SkillGroup_Ladder]int{
		tfparserv1.SkillGroup_LADDER_COMPETITIVE:      rankCompetitive,
		tfparserv1.SkillGroup_LADDER_WINGMAN:          rankWingman,
		tfparserv1.SkillGroup_LADDER_CSGO_MATCHMAKING: rankCSGO,
	}[g.GetLadder()] // rankUnknown otherwise
	return t, g.GetLevel(), optional(g.Change)
}

func optional(v *int32) any {
	if v == nil {
		return nil
	}
	return *v
}

func index[T any](s []T, i int) T {
	var zero T
	if i < len(s) {
		return s[i]
	}
	return zero
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullSteamID(id uint64) any {
	if id == 0 {
		return nil
	}
	return int64(id)
}

func coord(v *tfparserv1.Vector3, c float32) any {
	if v == nil {
		return nil
	}
	return c
}

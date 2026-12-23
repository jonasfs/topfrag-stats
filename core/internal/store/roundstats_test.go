package store

import (
	"context"
	"testing"

	"topfrag.org/tfparser/core/internal/roundstats"
)

func TestSaveRoundStats(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, err := st.AddDemo(ctx, []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveParse(ctx, id, testResult(6, "alice")); err != nil {
		t.Fatal(err)
	}
	pending, err := st.StatsPending(ctx, 1)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v; want the demo", pending, err)
	}
	if tu, err := st.tradeUtility(ctx, id, WholeMatch); err != nil || tu[alice].UtilityAssists.Valid {
		t.Errorf("utility assists before computing = %+v, %v; want none", tu[alice].UtilityAssists, err)
	}
	var seq int
	if err := st.read.QueryRow(`SELECT seq FROM rounds WHERE demo_id = ? AND restored = 0`, id).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	stats := map[int]map[int64]*roundstats.Stats{seq: {alice: {TradeKills: 1, HEDamage: 40, UtilityAssists: 3, TradeDeathOpportunities: 2, TradeDeathAttempts: 1}}}
	if err := st.SaveRoundStats(ctx, 1, pending[0], stats); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT COUNT(*) FROM round_players WHERE trade_kills = 1 AND he_damage = 40 AND steam_id = ?`, int64(alice)); n != 1 {
		t.Errorf("alice's stats not stored")
	}
	if tu, err := st.tradeUtility(ctx, id, WholeMatch); err != nil || tu[alice].UtilityAssists.Int32 != 3 || tu[alice].TradeDeathOpportunities != 2 || tu[alice].TradeDeathAttempts != 1 {
		t.Errorf("alice's stats = %+v, %v; want 3 utility assists, 2 trade chances, 1 tried", tu[alice], err)
	}
	// Carol lost a 1v2: in round 1: in the whole match and the rounds with it, not in later ones.
	for _, c := range []struct {
		part Part
		want int32
	}{{WholeMatch, 1}, {Part{From: 1, To: 1}, 1}, {Part{From: 2, To: 9}, 0}} {
		if got, err := st.clutchSizes(ctx, id, c.part); err != nil || got[carol][0][1] != c.want || got[carol][1][1] != 0 {
			t.Errorf("clutches in %+v = %v, %v; want %d 1v2 played, none won", c.part, got[carol], err, c.want)
		}
	}
	// Who killed whom: alice's kill, not the death to the world in the restored round.
	if rounds, err := st.Rounds(ctx, id, false); err != nil || len(rounds) != 1 || len(rounds[0].Duels) != 1 || rounds[0].Duels[0] != (Duel{alice, carol}) {
		t.Errorf("rounds = %+v, %v; want alice's kill of carol", rounds, err)
	}
	// The round's other players get zeros, the restored round stays NULL.
	if n := count(t, st, `SELECT COUNT(*) FROM round_players WHERE demo_id = ? AND seq = ? AND trade_kills = 0`, id, seq); n != 2 {
		t.Errorf("%d zeroed players, want 2", n)
	}
	if n := count(t, st, `SELECT COUNT(*) FROM round_players WHERE demo_id = ? AND seq != ? AND trade_kills IS NOT NULL`, id, seq); n != 0 {
		t.Errorf("%d players of other rounds got stats", n)
	}
	if pending, err := st.StatsPending(ctx, 1); err != nil || len(pending) != 0 {
		t.Errorf("pending after saving = %v, %v", pending, err)
	}
}

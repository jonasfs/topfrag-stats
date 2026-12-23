package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

const (
	alice = 76561198000000001
	bob   = 76561198000000002
	carol = 76561198000000003
)

// testResult is a two-round demo: round 1 restored and replayed, with a flashbang Bob bought for
// Alice.
func testResult(version int32, aliceName string) *parsev1.ParseResult {
	change := int32(1)
	econ := &tfparserv1.Economy{MoneyAtStart: 800, MoneySpent: 200, EquipmentValue: 600, SecondaryWeapon: "glock",
		Grenades: []string{"flashbang", "flashbang"}}
	return &parsev1.ParseResult{
		ParserVersion: version, Game: tfparserv1.Game_GAME_CS2, Map: "de_nuke",
		Duration: durationpb.New(40 * time.Minute), Source: parsev1.Source_SOURCE_SERVER,
		Teams: []*parsev1.Team{{Name: "A", Score: 1}, {Name: "B"}},
		Players: []*parsev1.Player{
			{SteamId: alice, Name: aliceName, Team: 0, Totals: &parsev1.Totals{RoundsPlayed: 1, Kills: 1},
				Rank: &tfparserv1.Rank{Kind: &tfparserv1.Rank_SkillGroup{SkillGroup: &tfparserv1.SkillGroup{
					Ladder: tfparserv1.SkillGroup_LADDER_COMPETITIVE, Level: 12, Change: &change}}}},
			{SteamId: bob, Name: "bob", Team: 0, Totals: &parsev1.Totals{RoundsPlayed: 1},
				Rank: &tfparserv1.Rank{Kind: &tfparserv1.Rank_Premier{Premier: &tfparserv1.PremierRating{Rating: 15000}}}},
			{SteamId: carol, Name: "carol", Team: 1, Totals: &parsev1.Totals{RoundsPlayed: 1, Deaths: 1}},
		},
		Rounds: []*parsev1.Round{
			{Number: 1, Restored: true, WinnerTeam: -1, ScoresAfter: []int32{0, 0}},
			{Number: 1, WinnerTeam: 0, ScoresAfter: []int32{1, 0}, Signature: 1 << 63,
				BuyTypes: []tfparserv1.BuyType{tfparserv1.BuyType_BUY_TYPE_PISTOL, tfparserv1.BuyType_BUY_TYPE_PISTOL},
				Players: []*parsev1.RoundPlayer{
					{SteamId: alice, Team: 0, Kills: 1, Survived: true, Economy: econ,
						Gifts:    []*parsev1.Gift{{Item: "flashbang", BuyerSteamId: bob, Count: 1}},
						GunShots: []*parsev1.GunShots{{Weapon: "glock", Shots: 7}, {Weapon: "deagle", Shots: 1}}},
					{SteamId: bob, Team: 0, Survived: true},
					{SteamId: carol, Team: 1, Deaths: 1},
				},
				Clutches:   []*parsev1.Clutch{{SteamId: carol, Team: 1, Versus: 2}},
				FreezeTime: durationpb.New(15 * time.Second),
				Hits: []*parsev1.Hit{
					{TimeInRound: durationpb.New(20 * time.Second), AttackerSteamId: alice, VictimSteamId: carol,
						AttackerSide: tfparserv1.Side_SIDE_CT, VictimSide: tfparserv1.Side_SIDE_T, HealthDamage: 100, HitGroup: 1, Weapon: "glock"},
					{TimeInRound: durationpb.New(18 * time.Second), VictimSteamId: carol, HealthDamage: 5, HealthAfter: 95, Weapon: "world"},
				},
				BombEvents: []*parsev1.BombEvent{{Kind: parsev1.BombEvent_KIND_PLANTED, TimeInRound: durationpb.New(19 * time.Second), Site: "A"}},
				Flashes: []*parsev1.Flash{{TimeInRound: durationpb.New(17 * time.Second), ThrowerSteamId: bob, VictimSteamId: carol,
					Duration: durationpb.New(2500 * time.Millisecond), Angle: 30, VictimPosition: &tfparserv1.Vector3{X: 5}}},
				Throws: []*parsev1.Throw{{TimeInRound: durationpb.New(16 * time.Second), SteamId: bob, Grenade: "flashbang",
					Position: &tfparserv1.Vector3{Y: 7}}},
				Shots: []*parsev1.Shot{
					{TimeInRound: durationpb.New(19 * time.Second), SteamId: alice, Side: tfparserv1.Side_SIDE_CT, Weapon: "glock",
						Speed: proto.Float32(12), MaxSpeed: 240, OnGround: true, EnemyInView: true},
					{TimeInRound: durationpb.New(20 * time.Second), SteamId: alice, Side: tfparserv1.Side_SIDE_CT, Weapon: "glock", MaxSpeed: 240},
				},
			},
		},
		Kills: []*parsev1.Kill{
			{Round: 1, RoundIndex: 0, VictimSteamId: carol, Weapon: "world"},
			{Round: 1, RoundIndex: 1, KillerSteamId: alice, VictimSteamId: carol, Weapon: "glock",
				KillerPosition: &tfparserv1.Vector3{X: 1, Y: 2, Z: 3}, VictimGrenades: []string{"flashbang", "flashbang"}, VictimWeapon: "awp",
				Others: []*parsev1.PlayerPosition{{SteamId: alice, Position: &tfparserv1.Vector3{X: 1}}, {SteamId: bob, Position: &tfparserv1.Vector3{X: 9}}}},
		},
	}
}

func count(t *testing.T, st *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := st.read.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestSaveParse(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)

	id, created, err := st.AddDemo(ctx, []byte("hash"))
	if err != nil || !created {
		t.Fatal(created, err)
	}
	if again, created, err := st.AddDemo(ctx, []byte("hash")); err != nil || again != id || created {
		t.Fatalf("same hash: id %d, created %v, %v; want %d", again, created, err, id)
	}
	if err := st.SaveFile(ctx, File{Path: "/a.dem", Size: 1, ModifiedAt: time.Now(), DemoID: id}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(ctx, File{Path: "/copy/a.dem", Size: 1, ModifiedAt: time.Now(), DemoID: id}); err != nil {
		t.Fatal(err)
	}

	// Saving twice (a reparse) replaces the data instead of adding to it.
	for _, version := range []int32{1, 2} {
		if err := st.SaveParse(ctx, id, testResult(version, "alice")); err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
	}
	for table, want := range map[string]int{
		"files": 2, "demo_teams": 2, "demo_players": 3, "rounds": 2, "round_players": 3,
		"loadout_items": 3, "clutches": 1, "kills": 2, "players": 3, "hits": 2, "bomb_events": 1,
		"flashes": 1, "throws": 1, "kill_positions": 2,
	} {
		if got := count(t, st, `SELECT COUNT(*) FROM `+table); got != want {
			t.Errorf("%s: %d rows, want %d", table, got, want)
		}
	}
	if got := count(t, st, `SELECT parser_version FROM demos WHERE id = ? AND status = ?`, id, DemoParsed); got != 2 {
		t.Errorf("parser_version = %d, want 2", got)
	}

	// Two flashbangs, one of them Bob's gift, plus the glock.
	if got := count(t, st, `SELECT count FROM loadout_items WHERE item = 'flashbang' AND buyer = ?`, int64(bob)); got != 1 {
		t.Errorf("gifted flashbangs = %d, want 1", got)
	}
	if got := count(t, st, `SELECT count FROM loadout_items WHERE item = 'flashbang' AND buyer IS NULL`); got != 1 {
		t.Errorf("own flashbangs = %d, want 1", got)
	}
	// Kills land in the right round although both rounds are number 1.
	if got := count(t, st, `SELECT COUNT(*) FROM kills WHERE seq = 1 AND killer = ? AND killer_z = 3`, int64(alice)); got != 1 {
		t.Errorf("Alice's kill in the replayed round: %d rows, want 1", got)
	}
	if got := count(t, st, `SELECT COUNT(*) FROM kills WHERE seq = 0 AND killer IS NULL AND killer_x IS NULL`); got != 1 {
		t.Errorf("world kill in the restored round: %d rows, want 1", got)
	}
	if got := count(t, st, `SELECT COUNT(*) FROM round_players WHERE steam_id = ? AND money_at_start IS NULL`, int64(bob)); got != 1 {
		t.Errorf("Bob without an economy should have NULL money")
	}
	// Round swing's events: freeze time, hits with the world's attacker NULL, the bomb with
	// no planter known.
	if got := count(t, st, `SELECT COUNT(*) FROM rounds WHERE seq = 1 AND freeze_ms = 15000`); got != 1 {
		t.Error("freeze time wasn't stored")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM rounds WHERE seq = 0 AND freeze_ms IS NULL`); got != 1 {
		t.Error("a round without freeze time should have NULL")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM hits WHERE seq = 1 AND n = 0 AND attacker = ? AND victim = ? AND health = 100 AND hit_group = 1 AND attacker_side = 1`, int64(alice), int64(carol)); got != 1 {
		t.Error("Alice's hit wasn't stored")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM hits WHERE n = 1 AND attacker IS NULL AND health_after = 95`); got != 1 {
		t.Error("the world's hit should have a NULL attacker")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM bomb_events WHERE kind = 1 AND steam_id IS NULL AND site = 'A' AND time_ms = 19000`); got != 1 {
		t.Error("the plant wasn't stored")
	}
	// Parser 6: flashes (speed unknown), throws, positions at a kill, the victim's grenades.
	if got := count(t, st, `SELECT COUNT(*) FROM flashes WHERE thrower = ? AND victim = ? AND duration_ms = 2500 AND victim_x = 5 AND victim_speed IS NULL`, int64(bob), int64(carol)); got != 1 {
		t.Error("Bob's flash wasn't stored")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM throws WHERE thrower = ? AND grenade = 'flashbang' AND y = 7`, int64(bob)); got != 1 {
		t.Error("Bob's throw wasn't stored")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM kills k JOIN kill_positions p ON p.demo_id = k.demo_id AND p.kill_n = k.n
		WHERE k.killer = ? AND k.victim_grenades = 'flashbang,flashbang' AND p.steam_id = ? AND p.x = 9`, int64(alice), int64(bob)); got != 1 {
		t.Error("the kill's positions or the victim's grenades weren't stored")
	}
	// Parser 8: shots per gun, the victim's gun (NULL when unknown).
	if got := count(t, st, `SELECT COUNT(*) FROM gun_shots WHERE steam_id = ? AND ((weapon = 'glock' AND shots = 7) OR (weapon = 'deagle' AND shots = 1))`, int64(alice)); got != 2 {
		t.Errorf("%d of Alice's gun shots stored; want 2", got)
	}
	if got := count(t, st, `SELECT COUNT(*) FROM kills WHERE (killer = ? AND victim_weapon = 'awp') OR (killer IS NULL AND victim_weapon IS NULL)`, int64(alice)); got != 2 {
		t.Errorf("victim weapons: %d of 2 kills right", got)
	}
	// The signature keeps its top bit.
	var sig int64
	if err := st.read.QueryRow(`SELECT signature FROM rounds WHERE seq = 1`).Scan(&sig); err != nil || uint64(sig) != 1<<63 {
		t.Errorf("signature = %x, %v", uint64(sig), err)
	}
	// Ranks: Competitive with a known change, Premier without, Carol unranked.
	if got := count(t, st, `SELECT COUNT(*) FROM demo_players WHERE steam_id = ? AND rank_type = 2 AND rank = 12 AND rank_change = 1`, int64(alice)); got != 1 {
		t.Error("Alice's Competitive rank wasn't stored")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM demo_players WHERE steam_id = ? AND rank_type = 1 AND rank = 15000 AND rank_change IS NULL`, int64(bob)); got != 1 {
		t.Error("Bob's Premier rating wasn't stored")
	}
	if got := count(t, st, `SELECT COUNT(*) FROM demo_players WHERE steam_id = ? AND rank_type IS NULL`, int64(carol)); got != 1 {
		t.Error("Carol should be unranked")
	}

	if err := st.SaveParse(ctx, 999, testResult(1, "x")); !errors.Is(err, ErrNoDemo) {
		t.Errorf("unknown demo: err = %v, want ErrNoDemo", err)
	}
}

func TestPlayerNameFromLatestDemo(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)

	save := func(hash string, playedAt any, name string) {
		t.Helper()
		id, _, err := st.AddDemo(ctx, []byte(hash))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.write.Exec(`UPDATE demos SET played_at = ? WHERE id = ?`, playedAt, id); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveParse(ctx, id, testResult(1, name)); err != nil {
			t.Fatal(err)
		}
	}
	name := func() string {
		var n string
		if err := st.read.QueryRow(`SELECT name FROM players WHERE steam_id = ?`, int64(alice)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	save("new", 2000, "new name")
	save("old", 1000, "old name") // imported later, played earlier
	save("undated", nil, "undated name")
	if got := name(); got != "new name" {
		t.Errorf("name = %q, want the most recent demo's", got)
	}
	if got := count(t, st, `SELECT COUNT(*) FROM demo_players WHERE steam_id = ? AND name = 'old name'`, int64(alice)); got != 1 {
		t.Error("the old demo should keep the name used back then")
	}
}

func TestSaveFailure(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)

	id, _, err := st.AddDemo(ctx, []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveParse(ctx, id, testResult(1, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFailure(ctx, id, 2, 6, "worker crashed", "", ""); err != nil {
		t.Fatal(err)
	}
	var status, version int
	var msg string
	if err := st.read.QueryRow(`SELECT status, parser_version, error FROM demos WHERE id = ?`, id).Scan(&status, &version, &msg); err != nil {
		t.Fatal(err)
	}
	if status != DemoFailed || version != 2 || msg != "worker crashed" {
		t.Errorf("got status %d, version %d, error %q", status, version, msg)
	}
}

// TestRetryAfterLibraryUpdate: a "corrupt" failure is retried once when the parser libraries
// differ from the ones it failed with.
func TestRetryAfterLibraryUpdate(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, _ := st.AddDemo(ctx, []byte("corrupt"))
	if err := st.SaveFile(ctx, File{Path: "/c.dem", Size: 1, ModifiedAt: time.Now(), DemoID: id}); err != nil {
		t.Fatal(err)
	}
	const corrupt = 3
	queued := func(libraries string) bool {
		t.Helper()
		q, err := st.Queue(ctx, 1, nil, []int32{corrupt}, libraries)
		if err != nil {
			t.Fatal(err)
		}
		return len(q) == 1
	}
	// Failed before versions were recorded: retried once with any known libraries.
	if err := st.SaveFailure(ctx, id, 1, corrupt, "nextByte: insufficient buffer", "", ""); err != nil {
		t.Fatal(err)
	}
	if !queued("v5 v5.3.0") || queued("") {
		t.Error("an unversioned failure isn't retried once, or is without known libraries")
	}
	// Failed again with v5.3.0: not retried until the libraries change.
	if err := st.SaveFailure(ctx, id, 1, corrupt, "still broken", "", "v5 v5.3.0"); err != nil {
		t.Fatal(err)
	}
	if queued("v5 v5.3.0") || !queued("v5 v5.4.0") {
		t.Error("retry doesn't follow the library version")
	}
	// Other kinds aren't retried for a library update.
	if err := st.SaveFailure(ctx, id, 1, 2, "not a demo", "", ""); err != nil {
		t.Fatal(err)
	}
	if queued("v5 v5.4.0") {
		t.Error("a non-demo file was retried")
	}
}

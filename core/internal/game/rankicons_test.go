package game

import (
	"errors"
	"os"
	"testing"
)

func TestSkillGroupIcon(t *testing.T) {
	dir := t.TempDir()
	mge := `<svg id="mge"/>`
	wingmanGE := `<svg id="wingman-ge"/>`
	writeVPK(t, dir, []file{
		{"vsvg_c", rankDir, "skillgroup13", 0, resource(mge)},
		{"vsvg_c", rankDir, "wingman18", archiveInDir, resource(wingmanGE)},
		{"vsvg_c", "panorama/images/other", "skillgroup1", 0, resource(mge)},
	})
	for _, tc := range []struct {
		ladder, level int
		want          string
	}{
		{LadderCompetitive, 13, mge},
		{LadderCSGO, 13, mge},
		{LadderWingman, 18, wingmanGE},
	} {
		got, err := SkillGroupIcon(dir, tc.ladder, tc.level)
		if err != nil || string(got) != tc.want {
			t.Errorf("SkillGroupIcon(%d, %d) = %q, %v; want %q", tc.ladder, tc.level, got, err, tc.want)
		}
	}
	for _, tc := range [][2]int{{LadderCompetitive, 1}, {LadderWingman, 13}, {LadderCompetitive, 0}, {LadderCompetitive, 19}} {
		if _, err := SkillGroupIcon(dir, tc[0], tc[1]); !errors.Is(err, ErrNoRankIcon) {
			t.Errorf("SkillGroupIcon(%d, %d) error = %v; want ErrNoRankIcon", tc[0], tc[1], err)
		}
	}
}

func TestPremierBackground(t *testing.T) {
	plain := `<svg id="plain"/>`
	rare := `<svg id="rare"/>`
	dir := t.TempDir()
	writeVPK(t, dir, []file{
		{"vsvg_c", premierDir, "premier_rating_bg", 0, resource(plain)},
		{"vsvg_c", premierDir, "premier_rating_bg_rare", 0, resource(rare)},
		{"vsvg_c", premierDir, "other_bg", 0, resource(rare)},
	})
	for _, tc := range []struct {
		rating   int
		want     string
		wantTint bool
	}{
		{12_345, rare, false},
		{10_000, rare, false},
		{9_999, plain, true},
		{35_000, plain, true},
	} {
		got, tint, err := PremierBackground(dir, tc.rating)
		if err != nil || string(got) != tc.want || tint != tc.wantTint {
			t.Errorf("PremierBackground(%d) = %q, %v, %v; want %q, %v", tc.rating, got, tint, err, tc.want, tc.wantTint)
		}
	}

	empty := t.TempDir()
	writeVPK(t, empty, []file{{"vsvg_c", premierDir, "other_bg", 0, resource(rare)}})
	if _, _, err := PremierBackground(empty, 5_000); !errors.Is(err, ErrNoRankIcon) {
		t.Errorf("PremierBackground without backgrounds: error = %v; want ErrNoRankIcon", err)
	}
}

func TestPremierTier(t *testing.T) {
	for rating, want := range map[int]int{-5: 0, 0: 0, 4_999: 0, 5_000: 1, 14_999: 2, 29_999: 5, 30_000: 6, 41_000: 6} {
		if got := PremierTier(rating); got != want {
			t.Errorf("PremierTier(%d) = %d; want %d", rating, got, want)
		}
	}
}

// TestRankIconsRealInstall reads rank icons from a real CS2 install when TFPARSER_TEST_CS2 names
// its game/csgo folder.
func TestRankIconsRealInstall(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_CS2")
	if dir == "" {
		t.Skip("TFPARSER_TEST_CS2 not set")
	}
	for level := 1; level <= 18; level++ {
		if _, err := SkillGroupIcon(dir, LadderCompetitive, level); err != nil {
			t.Errorf("skill group %d: %v", level, err)
		}
	}
	for _, rating := range []int{1_000, 6_000, 11_000, 16_000, 21_000, 26_000, 31_000} {
		_, tint, err := PremierBackground(dir, rating)
		t.Logf("Premier %d: tinted %v, %v", rating, tint, err)
		if err != nil {
			t.Errorf("Premier %d: %v", rating, err)
		}
	}
}

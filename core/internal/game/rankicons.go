package game

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"topfrag.org/tfparser/core/internal/debuglog"
)

// Rank icons and Premier rating backgrounds come from the user's CS2 install, like the map badges:
// skill groups in panorama/images/icons/skillgroups, Premier backgrounds in
// panorama/images/icons/ui/premier_rating_bg*. Valve's art isn't shipped with the app.

// ErrNoRankIcon means CS2 has no icon for this rank, or names it in a way we don't know yet.
var ErrNoRankIcon = errors.New("no icon for this rank")

const (
	rankDir       = "panorama/images/icons/skillgroups"
	premierDir    = "panorama/images/icons/ui"
	premierPrefix = "premier_rating_bg"
)

// Skill group ladders, as in SkillGroup.Ladder.
const (
	LadderCompetitive = 1
	LadderWingman     = 2
	LadderCSGO        = 3
)

// SkillGroupIcon returns the SVG icon of a skill group (level 1, Silver I, to 18, The Global Elite).
func SkillGroupIcon(csgo string, ladder, level int) ([]byte, error) {
	if level < 1 || level > 18 {
		return nil, ErrNoRankIcon
	}
	prefix := "skillgroup"
	if ladder == LadderWingman {
		prefix = "wingman"
	}
	return rankIcon(csgo, []string{fmt.Sprintf("%s%d", prefix, level)})
}

// premierTiers names CS2's Premier color tiers, one per 5,000 points, as its item rarities do.
var premierTiers = []string{"common", "uncommon", "rare", "mythical", "legendary", "ancient", "unusual"}

// PremierTier is the color tier of a rating: 0 under 5,000 up to 6 from 30,000.
func PremierTier(rating int) int {
	return min(max(rating, 0)/5000, len(premierTiers)-1)
}

// PremierBackground returns the background CS2 draws a Premier rating on. tinted is false when the
// image already has the tier's colors, true when it's a plain shape for the caller to color.
func PremierBackground(csgo string, rating int) (svg []byte, tinted bool, err error) {
	tier := PremierTier(rating)
	own := []string{
		premierPrefix + "_" + premierTiers[tier],
		fmt.Sprintf("%s_%d", premierPrefix, tier),
		fmt.Sprintf("%s%d", premierPrefix, tier),
		fmt.Sprintf("%s_tier%d", premierPrefix, tier),
	}
	if svg, err := rankIcon(csgo, own); !errors.Is(err, ErrNoRankIcon) {
		return svg, false, err
	}
	svg, err = rankIcon(csgo, []string{premierPrefix})
	return svg, true, err
}

// rankIcon returns the first of these names the install has.
func rankIcon(csgo string, names []string) ([]byte, error) {
	dirFile := filepath.Join(csgo, "pak01_dir.vpk")
	idx, err := loadIconIndex(dirFile)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if e, ok := idx.ranks[name]; ok {
			svg, err := readSVG(csgo, dirFile, e)
			if errors.Is(err, ErrNoMapIcon) {
				return nil, ErrNoRankIcon
			}
			return svg, err
		}
	}
	return nil, ErrNoRankIcon
}

// logRankIcons writes the names found once per install, so a rename in a CS2 update shows in the
// service log. Information, not an error: it stays out of the debug file.
func logRankIcons(ranks map[string]vpkEntry) {
	names := make([]string, 0, len(ranks))
	for name := range ranks {
		names = append(names, name)
	}
	slices.Sort(names)
	debuglog.Info.Printf("game: %d rank icons in CS2: %s", len(names), strings.Join(names, " "))
}

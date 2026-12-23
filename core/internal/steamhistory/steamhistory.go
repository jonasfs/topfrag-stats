// Package steamhistory reads the match history of Steam's "Personal Game Data" page: every
// matchmaking match of an account, with the scoreboard but no demo. Steam shows the page only to
// the account itself. It's a web page, not an API: matches that don't look as expected are skipped.
package steamhistory

import (
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// Match is one match of the history.
type Match struct {
	PlayedAt time.Time
	Duration time.Duration // 0 when the page doesn't say
	Game     tfparserv1.Game
	Mode     tfparserv1.GameMode
	Map      string // as demos name it, e.g. "de_mirage"
	Scores   [2]int32
	Players  []Player
}

// Player is a scoreboard row; Team is the index into Match.Scores.
type Player struct {
	SteamID                       uint64
	Name                          string
	Team                          int32
	Kills, Assists, Deaths, Score int32
	MVPs, Headshots               int32
}

const steamID64Base = 76561197960265728

// cs2Release is when CS2 replaced CS:GO: the page doesn't tell the games apart.
var cs2Release = time.Date(2023, 9, 27, 17, 0, 0, 0, time.UTC)

var (
	cell    = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	row     = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	tag     = regexp.MustCompile(`(?s)<[^>]*>`)
	account = regexp.MustCompile(`data-miniprofile="(\d+)"`)
	name    = regexp.MustCompile(`(?s)<a[^>]*class="linkTitle"[^>]*>(.*?)</a>`)
	score   = regexp.MustCompile(`csgo_scoreboard_score"[^>]*>\s*(\d+)\s*:\s*(\d+)`)
	number  = regexp.MustCompile(`\d+`)
)

// Parse reads the matches in a page or a part of one, as Steam sends it or as a browser saved it.
func Parse(page string) []Match {
	var out []Match
	for _, part := range strings.Split(page, `<table class="csgo_scoreboard_inner_left`)[1:] {
		left, right, ok := strings.Cut(part, "</table>")
		if !ok {
			continue
		}
		if i := strings.Index(right, "</table>"); i >= 0 {
			right = right[:i]
		}
		if m, ok := parseMatch(left, right); ok {
			out = append(out, m)
		}
	}
	return out
}

func parseMatch(left, right string) (m Match, ok bool) {
	info := cells(left)
	if len(info) < 2 {
		return m, false
	}
	if m.Mode, m.Map = modeAndMap(info[0]); m.Mode == 0 {
		return m, false
	}
	at, err := time.Parse("2006-01-02 15:04:05 GMT", info[1])
	if err != nil {
		return m, false
	}
	m.PlayedAt = at
	m.Game = tfparserv1.Game_GAME_CS2
	if at.Before(cs2Release) {
		m.Game = tfparserv1.Game_GAME_CSGO
	}
	for _, s := range info[2:] {
		if d, found := strings.CutPrefix(s, "Match Duration:"); found {
			for _, n := range strings.Split(strings.TrimSpace(d), ":") { // 29:09, 1:02:11
				v, _ := strconv.Atoi(n)
				m.Duration = m.Duration*60 + time.Duration(v)*time.Second
			}
		}
	}
	sc := score.FindStringSubmatch(right)
	if sc == nil {
		return m, false
	}
	m.Scores = [2]int32{num(sc[1]), num(sc[2])}
	team := int32(0)
	for _, r := range row.FindAllStringSubmatch(right, -1) {
		if strings.Contains(r[1], "csgo_scoreboard_score") {
			team = 1 // the score stands between the teams
			continue
		}
		id := account.FindStringSubmatch(r[1])
		c := cells(r[1])
		if id == nil || len(c) < 8 {
			continue
		}
		acc, _ := strconv.ParseUint(id[1], 10, 32)
		if acc == 0 {
			continue
		}
		// Player, ping, kills, assists, deaths, ★, headshot %, score.
		p := Player{SteamID: steamID64Base + acc, Team: team, Kills: num(c[2]), Assists: num(c[3]), Deaths: num(c[4]), Score: num(c[7])}
		if n := name.FindStringSubmatch(r[1]); n != nil {
			p.Name = text(n[1])
		}
		if strings.Contains(c[5], "★") {
			p.MVPs = max(num(c[5]), 1) // one is a star without a number
		}
		p.Headshots = int32(math.Round(float64(p.Kills) * float64(num(c[6])) / 100))
		m.Players = append(m.Players, p)
	}
	return m, len(m.Players) > 0
}

func cells(s string) []string {
	var out []string
	for _, c := range cell.FindAllStringSubmatch(s, -1) {
		out = append(out, text(c[1]))
	}
	return out
}

func text(s string) string {
	return strings.TrimSpace(html.UnescapeString(tag.ReplaceAllString(s, "")))
}

// num is the first number in s, 0 without one (Steam leaves zeros blank).
func num(s string) int32 {
	n, _ := strconv.ParseInt(number.FindString(s), 10, 32)
	return int32(n)
}

// Maps whose demo name isn't "de_" and the shown name.
var maps = map[string]string{
	"Dust II": "de_dust2", "Cobblestone": "de_cbble", "Office": "cs_office", "Agency": "cs_agency", "Italy": "cs_italy",
	"Militia": "cs_militia", "Assault": "cs_assault", "Insertion": "cs_insertion", "Insertion II": "cs_insertion2",
	"Apollo": "cs_apollo", "Workout": "cs_workout", "Backalley": "cs_backalley", "Climb": "cs_climb",
	"Mirage Scrimmage": "de_mirage",
}

// modeAndMap splits e.g. "Competitive Dust II"; other modes (Rush, Casual) aren't kept (mode 0).
func modeAndMap(s string) (tfparserv1.GameMode, string) {
	for prefix, mode := range map[string]tfparserv1.GameMode{
		"Premier ":     tfparserv1.GameMode_GAME_MODE_PREMIER,
		"Competitive ": tfparserv1.GameMode_GAME_MODE_COMPETITIVE,
		"Wingman ":     tfparserv1.GameMode_GAME_MODE_WINGMAN,
	} {
		if m, ok := strings.CutPrefix(s, prefix); ok {
			m = strings.TrimSpace(m)
			if known := maps[m]; known != "" {
				return mode, known
			}
			return mode, "de_" + strings.ToLower(strings.ReplaceAll(m, " ", ""))
		}
	}
	return 0, ""
}

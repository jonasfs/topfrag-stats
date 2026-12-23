package steamhistory

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

func player(id, name, cells string) string {
	return `<tr class="x"><td class="inner_name"><div><a href="#"><img data-miniprofile="` + id + `"></a></div>
		<div><a class="linkTitle" href="#" data-miniprofile="` + id + `">` + name + `</a></div></td>` + cells + `</tr>`
}

func TestParse(t *testing.T) {
	page := `<html><table class="generic"><tr><th>Match Results</th></tr><tr><td>
<table class="csgo_scoreboard_inner_left"><tbody><tr><td>
	Premier Dust II	</td></tr><tr><td>
	2026-12-20 23:05:43 GMT	</td></tr><tr><td>Ranked: Yes</td></tr><tr><td>Match Duration: 29:09</td></tr></tbody></table></td><td>
<table class="csgo_scoreboard_inner_right banchecker-formatted"><tbody><tr><th>Player Name</th><th>Ping</th></tr>` +
		player("10", "A &amp; B", `<td>16</td><td>23</td><td>9</td><td>11</td><td>★6</td><td>56%</td><td>53</td>`) +
		player("11", "one", `<td>16</td><td>0</td><td>0</td><td>11</td><td>★</td><td></td><td></td>`) +
		`<tr><td colspan="8" class="csgo_scoreboard_score">13 : 4</td></tr>` +
		player("12", "enemy", `<td>16</td><td>3</td><td>9</td><td>11</td><td>&nbsp;</td><td>33%</td><td>12</td>`) +
		`</tbody></table></td></tr><tr><td>
<table class="csgo_scoreboard_inner_left"><tr><td>Rush Train</td></tr><tr><td>2026-12-20 23:05:43 GMT</td></tr></table>
<table class="csgo_scoreboard_inner_right"></table>
<table class="csgo_scoreboard_inner_left"><tr><td>Wingman Lake</td></tr><tr><td>2020-02-01 01:02:03 GMT</td></tr></table>
<table class="csgo_scoreboard_inner_right"><tr><td class="csgo_scoreboard_score">8 : 9</td></tr>` +
		player("12", "enemy", `<td>1</td><td>3</td><td>9</td><td>11</td><td></td><td>33%</td><td>12</td>`) + `</table>`
	got := Parse(page)
	if len(got) != 2 {
		t.Fatalf("%d matches, want 2", len(got))
	}
	m := got[0]
	if m.Map != "de_dust2" || m.Mode != tfparserv1.GameMode_GAME_MODE_PREMIER || m.Game != tfparserv1.Game_GAME_CS2 || m.Scores != [2]int32{13, 4} ||
		m.Duration != 29*time.Minute+9*time.Second || !m.PlayedAt.Equal(time.Date(2026, 12, 20, 23, 5, 43, 0, time.UTC)) || len(m.Players) != 3 {
		t.Errorf("Premier match: %+v", m)
	}
	want := []Player{
		{SteamID: steamID64Base + 10, Name: "A & B", Kills: 23, Assists: 9, Deaths: 11, Score: 53, MVPs: 6, Headshots: 13},
		{SteamID: steamID64Base + 11, Name: "one", Deaths: 11, MVPs: 1},
		{SteamID: steamID64Base + 12, Name: "enemy", Team: 1, Kills: 3, Assists: 9, Deaths: 11, Score: 12, Headshots: 1},
	}
	for i, p := range m.Players {
		if p != want[i] {
			t.Errorf("player %d: %+v, want %+v", i, p, want[i])
		}
	}
	if m := got[1]; m.Map != "de_lake" || m.Mode != tfparserv1.GameMode_GAME_MODE_WINGMAN || m.Game != tfparserv1.Game_GAME_CSGO || m.Players[0].Team != 1 {
		t.Errorf("Wingman match: %+v", m)
	}
	if got := Parse("<html>nothing here"); got != nil {
		t.Errorf("another page: %v", got)
	}
}

// TestRealPages reads pages in $TFPARSER_HISTORY_PAGES (never in the repository: personal data).
func TestRealPages(t *testing.T) {
	dir := os.Getenv("TFPARSER_HISTORY_PAGES")
	if dir == "" {
		t.Skip("TFPARSER_HISTORY_PAGES not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "matchhistory*.html"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		got := Parse(string(b))
		t.Logf("%s: %d matches, oldest %v", filepath.Base(f), len(got), got[len(got)-1].PlayedAt)
	}
}

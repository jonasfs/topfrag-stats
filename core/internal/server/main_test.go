package server

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"
	"google.golang.org/protobuf/types/known/timestamppb"

	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
)

// The test binary doubles as a fake downloader: with TFPARSER_FAKE_DOWNLOADER set, it answers one
// command as that mode says.
func TestMain(m *testing.M) {
	if mode := os.Getenv("TFPARSER_FAKE_DOWNLOADER"); mode != "" {
		fakeDownloader(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeDownloader(mode string) {
	cmd := &downloadv1.Command{}
	if err := protodelim.UnmarshalFrom(bufio.NewReader(os.Stdin), cmd); err != nil {
		os.Exit(3)
	}
	out := bufio.NewWriter(os.Stdout)
	send := func(e *downloadv1.Event) {
		protodelim.MarshalTo(out, e)
		out.Flush()
	}
	switch mode {
	case "qr":
		send(&downloadv1.Event{Event: &downloadv1.Event_QrChallenge{QrChallenge: &downloadv1.QrChallenge{Url: "https://s.team/q/1/first"}}})
		send(&downloadv1.Event{Event: &downloadv1.Event_QrChallenge{QrChallenge: &downloadv1.QrChallenge{Url: "https://s.team/q/1/refreshed"}}})
		send(&downloadv1.Event{Event: &downloadv1.Event_LoggedIn{LoggedIn: &downloadv1.LoggedIn{
			AccountName: "tfparser_alt", SteamId: 76561198000000009, RefreshToken: "eyJ.secret.token",
		}}})
	case "fetch":
		// Share codes are CSGO-<X>xxxx-…: match X (its byte value), expired when X is 'E', not
		// uploaded yet when 'P' until $TFPARSER_FAKE_READY is set, just played with its link when 'U'
		// (the demo server may not have it yet). The demos
		// are on $TFPARSER_FAKE_DEMOS; the codes asked for are appended to $TFPARSER_FAKE_FETCHED.
		f := cmd.GetFetch()
		if f.GetRefreshToken() != "eyJ.secret.token" {
			send(&downloadv1.Event{Event: &downloadv1.Event_Failure{Failure: &downloadv1.Failure{Kind: downloadv1.Failure_KIND_LOGIN_EXPIRED}}})
			return
		}
		send(&downloadv1.Event{Event: &downloadv1.Event_LoggedIn{LoggedIn: &downloadv1.LoggedIn{AccountName: f.GetAccountName()}}})
		if log, err := os.OpenFile(os.Getenv("TFPARSER_FAKE_FETCHED"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(log, strings.Join(f.GetShareCodes(), " "))
			log.Close()
		}
		for _, code := range f.GetShareCodes() {
			id := uint64(code[5])
			m := &downloadv1.MatchInfo{ShareCode: code, MatchId: id, PlayedAt: timestamppb.New(time.Unix(1_700_000_000+int64(id)*3600, 0))}
			if code[5] == 'P' && os.Getenv("TFPARSER_FAKE_READY") == "" {
				m.PlayedAt = timestamppb.Now() // just played: not uploaded yet
			} else if code[5] == 'U' {
				m.PlayedAt = timestamppb.New(time.Now().Add(-time.Hour))
				m.DemoUrl = fmt.Sprintf("%s/730/%d_1.dem.bz2", os.Getenv("TFPARSER_FAKE_DEMOS"), id)
				m.Info = []byte{0x10, byte(id)}
			} else if code[5] != 'E' {
				m.DemoUrl = fmt.Sprintf("%s/730/%d_1.dem.bz2", os.Getenv("TFPARSER_FAKE_DEMOS"), id)
				m.Info = []byte{0x10, byte(id)}
			}
			send(&downloadv1.Event{Event: &downloadv1.Event_Match{Match: m}})
		}
	case "history":
		// Each tab asked for has one match; Premier fails when
		// $TFPARSER_FAKE_READY isn't set, after its page.
		for _, tab := range cmd.GetHistory().GetTabs() {
			mode := map[string]string{"matchhistorypremier": "Premier Nuke", "matchhistorycompetitivepermap": "Competitive Dust II",
				"matchhistorycompetitive": "Competitive Train", "matchhistorywingman": "Wingman Lake"}[tab.GetName()]
			at := time.Date(2026, 12, 1, 10+strings.Index("PCW", mode[:1]), 0, 0, 0, time.UTC)
			if tab.GetFrom() != nil {
				at = time.Date(2020, 12, 1, 10, 0, 0, 0, time.UTC)
			}
			failing := os.Getenv("TFPARSER_FAKE_READY") == ""
			send(&downloadv1.Event{Event: &downloadv1.Event_HistoryPage{HistoryPage: &downloadv1.HistoryPage{
				Tab: tab.GetName(), Html: historyPage(mode, at), TabDone: !failing}}})
			if failing {
				send(&downloadv1.Event{Event: &downloadv1.Event_Failure{Failure: &downloadv1.Failure{
					Kind: downloadv1.Failure_KIND_STEAM_UNREACHABLE, Message: "Steam's website doesn't answer"}}})
				return
			}
		}
	case "elsewhere":
		send(&downloadv1.Event{Event: &downloadv1.Event_LoggedIn{LoggedIn: &downloadv1.LoggedIn{}}})
		send(&downloadv1.Event{Event: &downloadv1.Event_Failure{Failure: &downloadv1.Failure{
			Kind: downloadv1.Failure_KIND_PLAYING_ELSEWHERE, Message: "the account is playing in another session",
		}}})
	case "fail":
		send(&downloadv1.Event{Event: &downloadv1.Event_Failure{Failure: &downloadv1.Failure{
			Kind: downloadv1.Failure_KIND_STEAM_UNREACHABLE, Message: "couldn't connect to Steam",
		}}})
	}
}

// historyPage is a page of Steam's match history with one match, won 13 : 5 by players 1 and 2.
func historyPage(name string, at time.Time) string {
	player := func(id int, kills string) string {
		return fmt.Sprintf(`<tr><td><a class="linkTitle" data-miniprofile="%d">player %d</a></td><td>9</td><td>%s</td><td>1</td><td>8</td><td>★</td><td>50%%</td><td>30</td></tr>`,
			id, id, kills)
	}
	return `<table class="csgo_scoreboard_inner_left"><tr><td>` + name + `</td></tr><tr><td>` + at.Format("2006-01-02 15:04:05") +
		` GMT</td></tr><tr><td>Match Duration: 30:00</td></tr></table><table class="csgo_scoreboard_inner_right">` +
		player(1, "20") + player(2, "10") + `<tr><td class="csgo_scoreboard_score">13 : 5</td></tr>` + player(3, "8") + player(4, "6") + `</table>`
}

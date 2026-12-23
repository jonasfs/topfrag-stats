package download

import (
	"context"
	"os"
	"testing"
	"time"

	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
)

// TestRealDownloader runs the built downloader (TFPARSER_DOWNLOADER) with a made-up login: Steam
// refuses it, which checks both ends of the protocol, in the native build, without an account.
func TestRealDownloader(t *testing.T) {
	bin := os.Getenv("TFPARSER_DOWNLOADER")
	if bin == "" {
		t.Skip("TFPARSER_DOWNLOADER not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var events []*downloadv1.Event
	err := Runner{Binary: bin}.Run(ctx, &downloadv1.Command{Command: &downloadv1.Command_Fetch{Fetch: &downloadv1.Fetch{
		AccountName: "tfparser_test_nobody", RefreshToken: "not.a.token",
		ShareCodes: []string{"CSGO-GADqf-jjyJ8-cSP2r-smZRo-TO2xK"},
	}}}, func(e *downloadv1.Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].GetFailure() == nil {
		t.Fatalf("events: %v", events)
	}
	t.Logf("failure: %v", events[0].GetFailure())
	if k := events[0].GetFailure().GetKind(); k != downloadv1.Failure_KIND_LOGIN_EXPIRED && k != downloadv1.Failure_KIND_OTHER {
		t.Errorf("kind = %v", k)
	}
}

func TestMissingBinary(t *testing.T) {
	err := Runner{Binary: "/nonexistent/tfparser-downloader"}.Run(context.Background(), &downloadv1.Command{}, func(*downloadv1.Event) {})
	if err == nil {
		t.Error("no error for a missing binary")
	}
}

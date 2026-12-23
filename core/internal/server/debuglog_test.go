package server

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/debuglog"
)

// TestDebugFile: a UI's error report and the daemon's own internal errors behind API calls land in
// the debug file, whose path the status gives.
func TestDebugFile(t *testing.T) {
	debuglog.Default = debuglog.Open(t.TempDir(), func() string { return "header\n" })
	t.Cleanup(func() { debuglog.Default = nil })
	base, _ := startServer(t)
	ctx := context.Background()
	system := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)

	if _, err := system.ReportError(ctx, connect.NewRequest(&tfparserv1.ReportErrorRequest{
		Doing: "loading the match list", Message: "unexpected answer", Version: "ui 0.1",
	})); err != nil {
		t.Fatal(err)
	}
	st, err := system.GetStatus(ctx, connect.NewRequest(&tfparserv1.GetStatusRequest{}))
	if err != nil || st.Msg.GetDebugFile() != debuglog.Default.Path() {
		t.Fatalf("status: %v, %v", st, err)
	}
	// What the interceptor reports for an internal error behind a call.
	debuglog.Report("api", "/tfparser.v1.Test/Call", os.ErrPermission, "")
	debuglog.Default.Flush()
	data, err := os.ReadFile(debuglog.Default.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"· window", "while: loading the match list", "version: ui 0.1", "· api", "permission denied"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in:\n%s", want, data)
		}
	}
}

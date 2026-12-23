package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

// TestRealSteam is a manual end-to-end check against the real Steam with your own account: $TFPARSER_REAL_STEAM is a user-only file of key=value lines (api_key,
// auth_code, share_code, steam_id), $TFPARSER_REAL_LOGIN the prototype's stored login, and
// $TFPARSER_REAL_OUT the folder the demos go to. Everything else lives in temporary folders: the
// OS keyring and CS2's folders aren't touched. Secrets are never printed.
func TestRealSteam(t *testing.T) {
	secretsFile, loginFile, out, bin := os.Getenv("TFPARSER_REAL_STEAM"), os.Getenv("TFPARSER_REAL_LOGIN"),
		os.Getenv("TFPARSER_REAL_OUT"), os.Getenv("TFPARSER_DOWNLOADER")
	if secretsFile == "" || loginFile == "" || out == "" || bin == "" {
		t.Skip("set TFPARSER_REAL_STEAM, TFPARSER_REAL_LOGIN, TFPARSER_REAL_OUT and TFPARSER_DOWNLOADER")
	}
	given := map[string]string{}
	f, err := os.Open(secretsFile)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			given[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	f.Close()
	var login struct{ AccountName, RefreshToken string }
	b, err := os.ReadFile(loginFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &login); err != nil || login.RefreshToken == "" {
		t.Fatalf("the stored login can't be read (%v)", err)
	}
	steamID, err := strconv.ParseUint(given["steam_id"], 10, 64)
	if err != nil {
		t.Fatal("steam_id isn't a SteamID64")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(t.TempDir())
	srv, err := New(ctx, st, dir, 0, Options{Secrets: sec, DownloaderPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.listener.Close()
	if _, err := srv.system.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
		Settings:   &tfparserv1.Settings{DownloadFolder: out},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"download_folder"}},
	})); err != nil {
		t.Fatal(err)
	}

	if _, err := srv.steam.SetApiKey(ctx, connect.NewRequest(&tfparserv1.SetApiKeyRequest{ApiKey: given["api_key"]})); err != nil {
		t.Fatalf("API key: %v", err)
	}
	if s, _, _ := srv.steam.keyStatus(ctx); s != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING {
		t.Fatalf("API key status %v", s)
	}
	t.Log("API key: working")
	linked, err := srv.steam.LinkAccount(ctx, connect.NewRequest(&tfparserv1.LinkAccountRequest{
		SteamId: steamID, AuthCode: given["auth_code"], ShareCode: given["share_code"]}))
	if err != nil {
		t.Fatalf("linking: %v", err)
	}
	t.Logf("linked: status %v", linked.Msg.GetAccount().GetDownloadStatus())
	if err := sec.Set(secrets.RefreshToken, login.RefreshToken); err != nil {
		t.Fatal(err)
	}
	st.SetValue(ctx, gcAccountKey, login.AccountName)

	start := time.Now()
	res, err := srv.downloads.sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	t.Logf("sync took %v: %d downloaded, %d left", time.Since(start).Round(time.Second), res.downloaded, res.pending)
	a, _ := st.LinkedAccount(ctx, int64(steamID))
	t.Logf("account: status %v, start pending %v, last match at %v",
		tfparserv1.LinkedAccount_DownloadStatus(a.Status), a.StartPending, time.UnixMilli(a.LastMatchAt.Int64).Format(time.RFC3339))
	t.Logf("status: %v", srv.system.status().GetDownloads())

	all, err := st.Downloads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, dl := range all {
		host := ""
		if u, err := url.Parse(dl.DemoURL); err == nil {
			host = u.Host
		}
		size := int64(-1)
		if fi, err := os.Stat(dl.Path); err == nil {
			size = fi.Size()
		}
		t.Logf("match %d played %s: state %d, server %s, %s (%d MB), info %d bytes, fields %s",
			dl.MatchID, dl.PlayedAt.Format(time.RFC3339), dl.State, host, filepath.Base(dl.Path), size>>20, len(dl.Info), fields(dl.Info, 0))
	}
}

// fields outlines a protobuf message: field numbers with their wire types and how often they occur,
// nested messages expanded one level.
func fields(b []byte, depth int) string {
	type seen struct {
		n   int
		typ protowire.Type
		sub string
	}
	var order []protowire.Number
	all := map[protowire.Number]*seen{}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return "?"
		}
		b = b[n:]
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return "?"
		}
		s := all[num]
		if s == nil {
			s = &seen{typ: typ}
			all[num] = s
			order = append(order, num)
			if typ == protowire.BytesType && depth == 0 {
				if v, k := protowire.ConsumeBytes(b); k > 0 {
					s.sub = fields(v, 1)
				}
			}
		}
		s.n++
		b = b[m:]
	}
	var parts []string
	for _, num := range order {
		s := all[num]
		p := strconv.Itoa(int(num)) + "x" + strconv.Itoa(s.n)
		if s.sub != "" && s.sub != "?" {
			p += "{" + s.sub + "}"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

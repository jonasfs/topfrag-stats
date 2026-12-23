package game

import (
	"os"
	"path/filepath"
	"testing"
)

func fakeCSGO(t *testing.T, dir string) string {
	t.Helper()
	csgo := filepath.Join(dir, "game", "csgo")
	if err := os.MkdirAll(filepath.Join(csgo, "cfg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(csgo, "gameinfo.gi"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return csgo
}

func TestLibraries(t *testing.T) {
	root := t.TempDir()
	second := t.TempDir()
	os.MkdirAll(filepath.Join(root, "steamapps"), 0o755)
	// As Steam writes it, with a Windows-style escaped path in another library.
	vdf := `"libraryfolders"
{
	"0"
	{
		"path"		"` + root + `"
		"apps" { "228980" "1" }
	}
	"1"
	{
		"path"		"` + second + `"
		"label"		""
		"apps"
		{
			"730"		"38563447624"
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"), []byte(vdf), 0o644); err != nil {
		t.Fatal(err)
	}
	got := libraries(root)
	if len(got) != 2 || got[0] != root || got[1] != second {
		t.Errorf("libraries = %v", got)
	}

	// CS2 in the second library.
	csgo := fakeCSGO(t, filepath.Join(second, "steamapps", "common", "Counter-Strike Global Offensive"))
	found := ""
	for _, lib := range got {
		if isCSGO(filepath.Join(lib, csgoDir)) {
			found = filepath.Join(lib, csgoDir)
		}
	}
	if found != csgo {
		t.Errorf("found %q, want %q", found, csgo)
	}
}

func TestFindCS2Picked(t *testing.T) {
	top := t.TempDir()
	csgo := fakeCSGO(t, top)
	for _, picked := range []string{top, csgo} {
		if got, err := FindCS2(picked); err != nil || got != csgo {
			t.Errorf("picked %q: %q, %v", picked, got, err)
		}
	}
	if _, err := FindCS2(t.TempDir()); err != ErrNotFound {
		t.Errorf("empty folder: %v", err)
	}
}

func TestParseVDF(t *testing.T) {
	doc, err := parseVDF(`// comment
"a" { "b" "c d" "e\"quoted\"" "f" "{" "x" }`)
	if err != nil {
		t.Fatal(err)
	}
	a := doc.child("A")
	if a == nil || a.child("b").value != "c d" || a.child(`e"quoted"`).value != "f" || a.child("{").value != "x" {
		t.Errorf("parsed %+v", a)
	}
	for _, bad := range []string{`"a" {`, `"a" }`, `"unterminated`, `"key"`} {
		if _, err := parseVDF(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestConfig(t *testing.T) {
	csgo := fakeCSGO(t, t.TempDir())
	if s := CheckConfig(csgo, 47610, "secret"); s != ConfigMissing {
		t.Errorf("before: %v", s)
	}
	old := filepath.Join(csgo, "cfg", oldConfigName)
	os.WriteFile(old, nil, 0o644)
	if err := WriteConfig(csgo, 47610, "secret"); err != nil {
		t.Fatal(err)
	}
	if s := CheckConfig(csgo, 47610, "secret"); s != ConfigCurrent {
		t.Errorf("after writing: %v", s)
	}
	// Another port (the user changed it) or token: outdated, rewritten in place.
	if s := CheckConfig(csgo, 47611, "secret"); s != ConfigOutdated {
		t.Errorf("other port: %v", s)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old name's config is still there: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(csgo, "cfg", ConfigName))
	doc, err := parseVDF(string(data))
	if err != nil {
		t.Fatalf("the config isn't valid VDF: %v\n%s", err, data)
	}
	if uri := doc.child("TopFrag Stats").child("uri").value; uri != "http://127.0.0.1:47610/gsi" {
		t.Errorf("uri = %q", uri)
	}
	if tok := doc.child("TopFrag Stats").child("auth").child("token").value; tok != "secret" {
		t.Errorf("token = %q", tok)
	}
	if entries, _ := os.ReadDir(filepath.Join(csgo, "cfg")); len(entries) != 1 {
		t.Errorf("leftover files: %v", entries)
	}
	if err := RemoveConfig(csgo); err != nil || CheckConfig(csgo, 47610, "secret") != ConfigMissing {
		t.Errorf("remove: %v", err)
	}
	if err := RemoveConfig(csgo); err != nil {
		t.Errorf("removing twice: %v", err)
	}
	if NewToken() == NewToken() || len(NewToken()) != 32 {
		t.Error("tokens should be random 128-bit hex")
	}
}

func TestClientVersion(t *testing.T) {
	csgo := fakeCSGO(t, t.TempDir())
	if v := ClientVersion(csgo); v != 0 {
		t.Errorf("no steam.inf: %d", v)
	}
	os.WriteFile(filepath.Join(csgo, "steam.inf"), []byte("ClientVersion=2000943\r\nServerVersion=2000943\r\nappID=730\r\n"), 0o644)
	if v := ClientVersion(csgo); v != 2000943 {
		t.Errorf("version = %d", v)
	}
	// The real install, read-only, when TFPARSER_TEST_CS2 has its game/csgo folder.
	if v := ClientVersion(os.Getenv("TFPARSER_TEST_CS2")); v != 0 && v < 2000000 {
		t.Errorf("real install: %d", v)
	}
}

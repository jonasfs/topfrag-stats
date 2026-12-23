package autostart

import "testing"

type fakeKey map[string]string

func (f fakeKey) get(n string) (string, bool, error) { v, ok := f[n]; return v, ok, nil }
func (f fakeKey) set(n, v string) error              { f[n] = v; return nil }
func (f fakeKey) remove(n string) error              { delete(f, n); return nil }
func (f fakeKey) copyDisabled(from, to string) error { f["copied"] = from + " > " + to; return nil }

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		`C:\TF\tfparserd.exe`:       `C:\TF\tfparserd.exe`,
		`C:\Program Files\TF\a.exe`: `"C:\Program Files\TF\a.exe"`,
		`D:\my data\`:               `"D:\my data\\"`,
		`say "hi"`:                  `"say \"hi\""`,
		``:                          `""`,
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestApply(t *testing.T) {
	k := fakeKey{}
	e := &Entry{Exe: `C:\Users\Jo Doe\AppData\Local\Programs\TopFrag Stats\tfparserd.exe`, Args: []string{"-background"}, key: k}
	const want = `"C:\Users\Jo Doe\AppData\Local\Programs\TopFrag Stats\tfparserd.exe" -background`
	if e.Apply(true); k[ValueName] != want {
		t.Fatalf("on: %q", k[ValueName])
	}
	// A moved install rewrites it.
	k[ValueName] = `"C:\Old\tfparserd.exe" -background`
	if e.Apply(true); k[ValueName] != want {
		t.Fatalf("moved: %q", k[ValueName])
	}
	// Off removes ours, even with other case.
	k[ValueName] = `"c:\users\jo doe\appdata\local\programs\topfrag stats\TFPARSERD.exe" -background`
	if e.Apply(false); len(k) != 0 {
		t.Fatalf("off: %v", k)
	}
	// Off leaves another install's entry, and a binary whose name only starts the same.
	for _, other := range []string{`"D:\test\tfparserd.exe" -background -data-dir D:\test\test-data`, e.Command()[:len(e.Command())-len(" -background")-1] + `2.exe"`} {
		k[ValueName] = other
		if e.Apply(false); k[ValueName] != other {
			t.Errorf("off removed %q", other)
		}
	}
}

func TestApplyReplacesTheOldName(t *testing.T) {
	k := fakeKey{oldValueName: `C:\TF\tfparser-ui.exe --background`}
	e := &Entry{Exe: `C:\TF\tfparser-ui.exe`, Args: []string{"--background"}, key: k}
	if err := e.Apply(true); err != nil || k[ValueName] != e.Command() || k["copied"] != "TFParser > TopFrag Stats" {
		t.Fatalf("on: %v, %v", k, err)
	}
	if _, ok := k[oldValueName]; ok {
		t.Error("on: both entries are there")
	}
	k = fakeKey{oldValueName: `C:\TF\tfparser-ui.exe --background`}
	e.key = k
	if e.Apply(false); len(k) != 0 {
		t.Errorf("off: %v", k)
	}
	// Another install's stays.
	k[oldValueName] = `D:\test\tfparser-ui.exe --background`
	if e.Apply(true); k[oldValueName] == "" || k[ValueName] == "" {
		t.Errorf("another install's: %v", k)
	}
}

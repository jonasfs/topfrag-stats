package update

import (
	"os"
	"testing"
)

func TestChangelog(t *testing.T) {
	c := ParseChangelog("# Changelog\n\n## 0.9.2 (2027-01-05)\n\n- Two.\n- Three.\n\n## 0.9.1\n- One.\n\n## 0.9.0\nFirst.\n")
	if len(c) != 3 || c[0] != (Change{"0.9.2", "2027-01-05", "- Two.\n- Three."}) || c[1] != (Change{"0.9.1", "", "- One."}) {
		t.Fatalf("versions: %+v", c)
	}
	m := &Manifest{Version: "0.9.2", Changes: c}
	for from, want := range map[string]string{"0.9.1": "- Two.\n- Three.", "0.9.0": "0.9.2\n- Two.\n- Three.\n\n0.9.1\n- One.", "0.9.2": ""} {
		if got := m.Since(from); got != want {
			t.Errorf("since %s: %q", from, got)
		}
	}
}

// TestOwnChangelog: the real file reads well.
func TestOwnChangelog(t *testing.T) {
	data, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	c := ParseChangelog(string(data))
	for i, v := range c {
		if _, ok := parse(v.Version); !ok || v.Text == "" || i > 0 && !Newer(c[i-1].Version, v.Version) {
			t.Errorf("version %q: not a number, empty, or out of order", v.Version)
		}
	}
}

package update

import "strings"

// Change is what's new in one version: a "## 0.9.1" or "## 0.9.1 (2027-01-05)" section of
// CHANGELOG.md.
type Change struct {
	Version string `json:"version"`
	Date    string `json:"date,omitempty"`
	Text    string `json:"text"`
}

// ParseChangelog reads CHANGELOG.md's versions, in its order: newest first.
func ParseChangelog(md string) []Change {
	var out []Change
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			version, date, _ := strings.Cut(strings.TrimSpace(h), " ")
			out = append(out, Change{Version: version, Date: strings.Trim(date, "()")})
		} else if len(out) > 0 {
			out[len(out)-1].Text += line + "\n"
		}
	}
	for i := range out {
		out[i].Text = strings.TrimSpace(out[i].Text)
	}
	return out
}

// Since is what's new for someone on the version: every version after it, each with its number
// when there are several.
func (m *Manifest) Since(version string) string {
	var newer []Change
	for _, c := range m.Changes {
		if Newer(c.Version, version) && !Newer(c.Version, m.Version) && c.Text != "" {
			newer = append(newer, c)
		}
	}
	if len(newer) == 1 {
		return newer[0].Text
	}
	var parts []string
	for _, c := range newer {
		parts = append(parts, c.Version+"\n"+c.Text)
	}
	return strings.Join(parts, "\n\n")
}

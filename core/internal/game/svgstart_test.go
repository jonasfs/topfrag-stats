package game

import "testing"

func TestSVGStart(t *testing.T) {
	for in, want := range map[string]int{
		"<svg>":                      0,
		"\x3a\xe5<\xf6\x00\x00<?xml": 6, // Wingman's icon: a "<" in the checksum
		"\x00\x00<!-- made with -->": 2,
		"\x3a\xe5<\xf6":              -1,
		"":                           -1,
	} {
		if got := svgStart([]byte(in)); got != want {
			t.Errorf("svgStart(%q) = %d, want %d", in, got, want)
		}
	}
}

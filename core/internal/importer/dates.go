package importer

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"topfrag.org/tfparser/core/internal/store"
)

// matchDate finds when a demo's match was played, best source first: Valve's .info file,
// the date in a GamersClub file name, the file's modification time.
func matchDate(path string, modified time.Time) (time.Time, int) {
	if t, ok := infoDate(infoPath(path)); ok {
		return t, store.DateFromInfo
	}
	if t, ok := gamersClubDate(filepath.Base(path)); ok {
		return t, store.DateFromFileName
	}
	return modified, store.DateFromModified
}

// infoPath is where Valve saves the .info file of a matchmaking demo: next to it, with ".info"
// added ("match730_….dem.info"), also for a compressed copy of the demo.
func infoPath(path string) string {
	for _, ext := range compressed {
		if trimmed, ok := strings.CutSuffix(path, ext); ok {
			return trimmed + ".dem.info"
		}
	}
	return path + ".info"
}

// infoDate reads matchtime, field 2 (Unix seconds) of CDataGCCStrike15_v2_MatchInfo. The message
// is decoded by hand, so the daemon doesn't link Valve's protobufs.
func infoDate(path string) (time.Time, bool) {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 1<<20 {
		return time.Time{}, false
	}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return time.Time{}, false
		}
		b = b[n:]
		if num == 2 && typ == protowire.VarintType {
			v, n := protowire.ConsumeVarint(b)
			if n < 0 || v == 0 {
				return time.Time{}, false
			}
			return time.Unix(int64(v), 0), true
		}
		if n = protowire.ConsumeFieldValue(num, typ, b); n < 0 {
			return time.Time{}, false
		}
		b = b[n:]
	}
	return time.Time{}, false
}

// GamersClub names demos "2018-01-08__2307__1__2177539__de_mirage__team__vs__team.dem". The time
// zone isn't stated: Brasília time (UTC−3) is assumed, GamersClub being Brazilian.
var gamersClubName = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})__(\d{4})__\d+__\d+__`)

var brasilia = time.FixedZone("BRT", -3*60*60)

func gamersClubDate(name string) (time.Time, bool) {
	m := gamersClubName.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-021504", m[1]+m[2], brasilia)
	return t, err == nil
}

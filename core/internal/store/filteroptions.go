package store

import (
	"context"
	"strconv"
)

// FilterOption is one value a filter dropdown offers, with how many matches have it.
type FilterOption struct {
	Value   string // map name
	Number  int32  // source or mode, as the protobuf enum number
	Matches int
}

// FilterOptions lists the maps, sources and modes of a player's matches of game (0 both;
// all matches with perspective 0), most matches first, for the main window's filters, and
// the games of all their matches.
func (s *Store) FilterOptions(ctx context.Context, perspective int64, game int32) (maps, sources, modes, games []FilterOption, err error) {
	f := MatchFilter{Perspective: perspective, Game: game}
	// col is the value of a match with its demo, missed that of one without.
	group := func(col, missed string, text bool) ([]FilterOption, error) {
		from, where, args := f.query()
		q := `SELECT ` + col + ` AS v FROM ` + from + ` WHERE ` + where
		if mfrom, mwhere, margs, ok := f.missed(); ok {
			q += ` UNION ALL SELECT ` + missed + ` FROM ` + mfrom + ` WHERE ` + mwhere
			args = append(args, margs...)
		}
		rows, err := s.read.QueryContext(ctx, `SELECT v, COUNT(*) FROM (`+q+`) WHERE v IS NOT NULL GROUP BY v ORDER BY 2 DESC, 1`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []FilterOption
		for rows.Next() {
			var o FilterOption
			var dst any = &o.Number
			if text {
				dst = &o.Value
			}
			if err := rows.Scan(dst, &o.Matches); err != nil {
				return nil, err
			}
			if text && o.Value == "" {
				continue
			}
			out = append(out, o)
		}
		return out, rows.Err()
	}
	if maps, err = group("d.map", "x.map", true); err != nil {
		return
	}
	if sources, err = group("d.match_source", strconv.Itoa(matchSourceValve), false); err != nil {
		return
	}
	if modes, err = group("d.mode", "x.mode", false); err != nil {
		return
	}
	f.Game = 0
	games, err = group("d.game", "x.game", false)
	return
}

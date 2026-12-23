package match

import (
	"encoding/binary"
	"hash/fnv"
)

// Source is who recorded a demo, for picking a match's primary file.
type Source int

const (
	SourceUnknown Source = iota
	SourceServer         // GOTV / SourceTV
	SourcePOV            // a player's own recording
)

// source tells server recordings by the header's client name; a POV demo carries the player's name.
func source(clientName string) Source {
	switch clientName {
	case "GOTV Demo", "SourceTV Demo":
		return SourceServer
	case "":
		return SourceUnknown
	}
	return SourcePOV
}

// signature fingerprints a fully recorded round for matching files of the same match: its
// number, the scores after it, and who killed whom, in order. Partially recorded rounds get none:
// they can't match another file's complete round.
func signature(r *Round) uint64 {
	if r.Recording != RecordingFull {
		return 0
	}
	h := fnv.New64a()
	put := func(v uint64) {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], v)
		h.Write(b[:])
	}
	put(uint64(r.Number))
	put(uint64(r.ScoresAfter[0]))
	put(uint64(r.ScoresAfter[1]))
	for _, k := range r.Kills {
		put(k.Killer.SteamID)
		put(k.Victim.SteamID)
	}
	if s := h.Sum64(); s != 0 {
		return s
	}
	return 1 // 0 means no signature
}

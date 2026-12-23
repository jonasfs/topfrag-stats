package parser

import (
	"bufio"
	"errors"
	"fmt"
	"io"

	"topfrag.org/tfparser/core/internal/parser/roster"
)

// Roster reads only the start of the demo at path to find its human players, for the setup
// wizard's quick scan. It never panics: a panic comes back as an error, with whatever players
// were found before it.
func Roster(path string) (players []roster.Player, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, closeReader, err := decompress(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return nil, err
	}
	defer closeReader()
	magic, err := r.Peek(8)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, ErrUnknownFormat
	} else if err != nil {
		return nil, err
	}
	switch detect(magic) {
	case formatCSGO:
		return roster.CSGO(r)
	case formatCS2:
		return roster.CS2(r)
	}
	return nil, ErrUnknownFormat
}

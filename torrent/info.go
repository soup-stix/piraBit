package torrent

import (
	"fmt"
	"strings"
)

// Info represents the info dictionary of a torrent
type Info struct {
	Name        string     `bencode:"name"`
	PieceLength int64      `bencode:"piece length"`
	Pieces      [][20]byte `bencode:"pieces"`
	Length      *int64     `bencode:"length,omitempty"`
	MD5Sum      *string    `bencode:"md5sum,omitempty"`
	Files       []File     `bencode:"files,omitempty"`
}

func (i *Info) String() string {
	if i == nil {
		return "<nil>"
	}

	var b strings.Builder
	fmt.Fprintln(&b, "Info:")
	fmt.Fprintf(&b, "  Name: %s\n", i.Name)
	fmt.Fprintf(&b, "  PieceLength: %d bytes\n", i.PieceLength)
	fmt.Fprintf(&b, "  Pieces: %d\n", len(i.Pieces))
	if i.Length != nil {
		fmt.Fprintf(&b, "  Length: %d bytes\n", *i.Length)
	}
	if i.MD5Sum != nil {
		fmt.Fprintf(&b, "  MD5Sum: %s\n", *i.MD5Sum)
	}
	if len(i.Files) > 0 {
		fmt.Fprintln(&b, "  Files:")
		for _, f := range i.Files {
			fmt.Fprintf(&b, "    - %s (%d bytes)\n", strings.Join(f.Path, "/"), f.Length)
		}
	}

	return b.String()
}

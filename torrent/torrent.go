package torrent

import (
	"fmt"
	"strings"
)

// File represents a file in a multi-file torrent
type File struct {
	Length int64    `bencode:"length"`
	Path   []string `bencode:"path"`
	MD5Sum *string  `bencode:"md5sum,omitempty"`
}

// Info represents the info dictionary of a torrent
type Info struct {
	Name        string     `bencode:"name"`
	PieceLength int64      `bencode:"piece length"`
	Pieces      [][20]byte `bencode:"pieces"`
	Length      *int64     `bencode:"length,omitempty"`
	MD5Sum      *string    `bencode:"md5sum,omitempty"`
	Files       []File     `bencode:"files,omitempty"`
}

// Torrent represents a parsed torrent file
type Torrent struct {
	Announce     string     `bencode:"announce"`
	AnnounceList [][]string `bencode:"announce-list,omitempty"`
	Info         *Info      `bencode:"info"`
	Comment      *string    `bencode:"comment,omitempty"`
	CreatedBy    *string    `bencode:"created by,omitempty"`
	CreationDate *int64     `bencode:"creation date,omitempty"`

	// Calculated fields (not from bencode)
	// InfoHash    InfoHash `bencode:"-"`
	// rawInfoDict []byte   `bencode:"-"` // Store for hash calculation
}

func (t *Torrent) String() string {
	if t == nil {
		return "<nil>"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Announce: %s\n", t.Announce)
	if len(t.AnnounceList) > 0 {
		fmt.Fprintln(&b, "AnnounceList:")
		for i, tier := range t.AnnounceList {
			fmt.Fprintf(&b, "  [%d] %s\n", i, strings.Join(tier, ", "))
		}
	}
	if t.Comment != nil {
		fmt.Fprintf(&b, "Comment: %s\n", *t.Comment)
	}
	if t.CreatedBy != nil {
		fmt.Fprintf(&b, "CreatedBy: %s\n", *t.CreatedBy)
	}
	if t.CreationDate != nil {
		fmt.Fprintf(&b, "CreationDate: %d\n", *t.CreationDate)
	}

	if t.Info != nil {
		fmt.Fprint(&b, t.Info.String())
	}

	return b.String()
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

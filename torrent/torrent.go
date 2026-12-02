package torrent

import (
	"fmt"
	"strings"
)

// Torrent represents a parsed torrent file
type Torrent struct {
	Announce     string     `bencode:"announce"`
	AnnounceList [][]string `bencode:"announce-list,omitempty"`
	Info         *Info      `bencode:"info"`
	Comment      *string    `bencode:"comment,omitempty"`
	CreatedBy    *string    `bencode:"created by,omitempty"`
	CreationDate *int64     `bencode:"creation date,omitempty"`

	// Calculated fields (not from bencode)
	InfoHash InfoHash `bencode:"-"`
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

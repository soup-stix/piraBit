package bencode

import (
	"fmt"
	"os"

	bencodego "github.com/jackpal/bencode-go"

	"pirabit/torrent"
)

type rawInfo struct {
	Name        string         `bencode:"name"`
	PieceLength int64          `bencode:"piece length"`
	Pieces      string         `bencode:"pieces"`
	Length      *int64         `bencode:"length,omitempty"`
	MD5Sum      *string        `bencode:"md5sum,omitempty"`
	Files       []torrent.File `bencode:"files,omitempty"`
}

type rawTorrent struct {
	Announce     string     `bencode:"announce"`
	AnnounceList [][]string `bencode:"announce-list,omitempty"`
	Info         *rawInfo   `bencode:"info"`
	Comment      *string    `bencode:"comment,omitempty"`
	CreatedBy    *string    `bencode:"created by,omitempty"`
	CreationDate *int64     `bencode:"creation date,omitempty"`
}

// ReadFileAndParseBencode reads a .torrent file and parses it into a torrent.Torrent.
func ReadFileAndParseBencode(filePath string) (*torrent.Torrent, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	var raw rawTorrent
	if err := bencodego.Unmarshal(f, &raw); err != nil {
		return nil, fmt.Errorf("parsing bencode: %w", err)
	}

	var info *torrent.Info
	if raw.Info != nil {
		const hashLen = 20
		if len(raw.Info.Pieces)%hashLen != 0 {
			return nil, fmt.Errorf("invalid pieces length %d: must be a multiple of %d", len(raw.Info.Pieces), hashLen)
		}

		numPieces := len(raw.Info.Pieces) / hashLen
		pieces := make([][20]byte, numPieces)
		for i := 0; i < numPieces; i++ {
			copy(pieces[i][:], raw.Info.Pieces[i*hashLen:(i+1)*hashLen])
		}

		info = &torrent.Info{
			Name:        raw.Info.Name,
			PieceLength: raw.Info.PieceLength,
			Pieces:      pieces,
			Length:      raw.Info.Length,
			MD5Sum:      raw.Info.MD5Sum,
			Files:       raw.Info.Files,
		}
	}

	return &torrent.Torrent{
		Announce:     raw.Announce,
		AnnounceList: raw.AnnounceList,
		Info:         info,
		Comment:      raw.Comment,
		CreatedBy:    raw.CreatedBy,
		CreationDate: raw.CreationDate,
	}, nil
}

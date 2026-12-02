package torrent

// File represents a file in a multi-file torrent
type File struct {
	Length int64    `bencode:"length"`
	Path   []string `bencode:"path"`
	MD5Sum *string  `bencode:"md5sum,omitempty"`
}

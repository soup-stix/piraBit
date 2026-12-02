package tracker

import "net"

// Peer represents a single BitTorrent peer's network address.
type Peer struct {
	IP   net.IP
	Port uint16
}

// TrackerDetails holds the parsed response data from a tracker announce.
type TrackerDetails struct {
	Interval uint32
	Leechers uint32
	Seeders  uint32
	Peers    []Peer
	Err      error
}

package tracker

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	bencodego "github.com/jackpal/bencode-go"

	"pirabit/torrent"
)

const (
	udpConnectMagic   uint64 = 0x41727101980
	udpActionConnect  uint32 = 0
	udpActionAnnounce uint32 = 1
	udpActionError    uint32 = 3
	trackerTimeout           = 5 * time.Second
)

// GatherTrackerDetails queries all trackers in t.AnnounceList (or falls back to t.Announce
// if AnnounceList is empty) and returns a map keyed by tracker URL with each tracker's details.
func GatherTrackerDetails(t *torrent.Torrent, infoHash torrent.InfoHash, peerID [20]byte, port uint16) map[string]TrackerDetails {
	results := make(map[string]TrackerDetails)
	if t == nil {
		return results
	}

	urls := collectTrackerURLs(t)
	left := totalLength(t.Info)

	for _, trackerURL := range urls {
		details, err := announce(trackerURL, infoHash, peerID, left, port)
		if err != nil {
			details.Err = err
		}
		results[trackerURL] = details
	}

	return results
}

func collectTrackerURLs(t *torrent.Torrent) []string {
	var urls []string
	seen := make(map[string]struct{})

	add := func(u string) {
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		urls = append(urls, u)
	}

	if len(t.AnnounceList) > 0 {
		for _, tier := range t.AnnounceList {
			for _, u := range tier {
				add(u)
			}
		}
	} else {
		add(t.Announce)
	}

	return urls
}

func totalLength(info *torrent.Info) uint64 {
	if info == nil {
		return 0
	}
	if info.Length != nil {
		return uint64(*info.Length)
	}
	var sum int64
	for _, f := range info.Files {
		sum += f.Length
	}
	if sum < 0 {
		return 0
	}
	return uint64(sum)
}

func announce(trackerURL string, infoHash torrent.InfoHash, peerID [20]byte, left uint64, port uint16) (TrackerDetails, error) {
	u, err := url.Parse(trackerURL)
	if err != nil {
		return TrackerDetails{}, fmt.Errorf("invalid tracker URL: %w", err)
	}

	switch u.Scheme {
	case "udp":
		return announceUDP(u.Host, infoHash, peerID, left, port)
	case "http", "https":
		return announceHTTP(u, infoHash, peerID, left, port)
	default:
		return TrackerDetails{}, fmt.Errorf("unsupported tracker scheme %q", u.Scheme)
	}
}

func announceUDP(host string, infoHash torrent.InfoHash, peerID [20]byte, left uint64, port uint16) (TrackerDetails, error) {
	conn, err := net.DialTimeout("udp", host, trackerTimeout)
	if err != nil {
		return TrackerDetails{}, fmt.Errorf("udp dial: %w", err)
	}
	defer conn.Close()

	if err := conn.SetDeadline(time.Now().Add(trackerTimeout)); err != nil {
		return TrackerDetails{}, fmt.Errorf("set deadline: %w", err)
	}

	// Step 1: Connect
	txID, err := randomUint32()
	if err != nil {
		return TrackerDetails{}, err
	}

	connectReq := make([]byte, 16)
	binary.BigEndian.PutUint64(connectReq[0:8], udpConnectMagic)
	binary.BigEndian.PutUint32(connectReq[8:12], udpActionConnect)
	binary.BigEndian.PutUint32(connectReq[12:16], txID)

	if _, err := conn.Write(connectReq); err != nil {
		return TrackerDetails{}, fmt.Errorf("udp connect write: %w", err)
	}

	connectResp := make([]byte, 16)
	n, err := conn.Read(connectResp)
	if err != nil {
		return TrackerDetails{}, fmt.Errorf("udp connect read: %w", err)
	}
	if n < 16 {
		return TrackerDetails{}, fmt.Errorf("udp connect response too short: %d bytes", n)
	}
	if binary.BigEndian.Uint32(connectResp[0:4]) != udpActionConnect {
		return TrackerDetails{}, fmt.Errorf("unexpected connect action %d", binary.BigEndian.Uint32(connectResp[0:4]))
	}
	if binary.BigEndian.Uint32(connectResp[4:8]) != txID {
		return TrackerDetails{}, fmt.Errorf("connect transaction ID mismatch")
	}
	connID := binary.BigEndian.Uint64(connectResp[8:16])

	// Step 2: Announce
	txID, err = randomUint32()
	if err != nil {
		return TrackerDetails{}, err
	}
	key, err := randomUint32()
	if err != nil {
		return TrackerDetails{}, err
	}

	annReq := make([]byte, 98)
	binary.BigEndian.PutUint64(annReq[0:8], connID)
	binary.BigEndian.PutUint32(annReq[8:12], udpActionAnnounce)
	binary.BigEndian.PutUint32(annReq[12:16], txID)
	copy(annReq[16:36], infoHash[:])
	copy(annReq[36:56], peerID[:])
	binary.BigEndian.PutUint64(annReq[64:72], left)
	binary.BigEndian.PutUint32(annReq[80:84], 2) // event: started
	binary.BigEndian.PutUint32(annReq[88:92], key)
	binary.BigEndian.PutUint32(annReq[92:96], ^uint32(0)) // num_want: -1
	binary.BigEndian.PutUint16(annReq[96:98], port)

	if _, err := conn.Write(annReq); err != nil {
		return TrackerDetails{}, fmt.Errorf("udp announce write: %w", err)
	}

	buf := make([]byte, 4096)
	n, err = conn.Read(buf)
	if err != nil {
		return TrackerDetails{}, fmt.Errorf("udp announce read: %w", err)
	}

	return parseUDPAnnounceResponse(buf[:n], txID)
}

func parseUDPAnnounceResponse(buf []byte, expectedTxID uint32) (TrackerDetails, error) {
	if len(buf) < 8 {
		return TrackerDetails{}, fmt.Errorf("udp announce response too short: %d bytes", len(buf))
	}

	action := binary.BigEndian.Uint32(buf[0:4])
	txID := binary.BigEndian.Uint32(buf[4:8])
	if txID != expectedTxID {
		return TrackerDetails{}, fmt.Errorf("announce transaction ID mismatch")
	}
	if action == udpActionError {
		return TrackerDetails{}, fmt.Errorf("tracker error: %s", string(buf[8:]))
	}
	if action != udpActionAnnounce {
		return TrackerDetails{}, fmt.Errorf("unexpected announce action %d", action)
	}
	if len(buf) < 20 {
		return TrackerDetails{}, fmt.Errorf("udp announce header too short: %d bytes", len(buf))
	}

	peers, err := parseCompactPeers(buf[20:])
	if err != nil {
		return TrackerDetails{}, err
	}

	return TrackerDetails{
		Interval: binary.BigEndian.Uint32(buf[8:12]),
		Leechers: binary.BigEndian.Uint32(buf[12:16]),
		Seeders:  binary.BigEndian.Uint32(buf[16:20]),
		Peers:    peers,
	}, nil
}

type httpAnnounceResponse struct {
	FailureReason string `bencode:"failure reason"`
	Interval      uint32 `bencode:"interval"`
	Complete      uint32 `bencode:"complete"`
	Incomplete    uint32 `bencode:"incomplete"`
	Peers         string `bencode:"peers"`
}

func announceHTTP(base *url.URL, infoHash torrent.InfoHash, peerID [20]byte, left uint64, port uint16) (TrackerDetails, error) {
	q := base.Query()
	q.Set("info_hash", string(infoHash[:]))
	q.Set("peer_id", string(peerID[:]))
	q.Set("port", strconv.Itoa(int(port)))
	q.Set("uploaded", "0")
	q.Set("downloaded", "0")
	q.Set("left", strconv.FormatUint(left, 10))
	q.Set("compact", "1")
	q.Set("event", "started")

	reqURL := *base
	reqURL.RawQuery = q.Encode()

	client := &http.Client{Timeout: trackerTimeout}
	resp, err := client.Get(reqURL.String())
	if err != nil {
		return TrackerDetails{}, fmt.Errorf("http announce: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return TrackerDetails{}, fmt.Errorf("http status %d: %s", resp.StatusCode, string(body))
	}

	var raw httpAnnounceResponse
	if err := bencodego.Unmarshal(resp.Body, &raw); err != nil {
		return TrackerDetails{}, fmt.Errorf("decode http response: %w", err)
	}
	if raw.FailureReason != "" {
		return TrackerDetails{}, fmt.Errorf("tracker error: %s", raw.FailureReason)
	}

	peers, err := parseCompactPeers([]byte(raw.Peers))
	if err != nil {
		return TrackerDetails{}, err
	}

	return TrackerDetails{
		Interval: raw.Interval,
		Leechers: raw.Incomplete,
		Seeders:  raw.Complete,
		Peers:    peers,
	}, nil
}

func parseCompactPeers(data []byte) ([]Peer, error) {
	const peerSize = 6
	if len(data)%peerSize != 0 {
		return nil, fmt.Errorf("malformed compact peers payload: %d bytes", len(data))
	}

	peers := make([]Peer, 0, len(data)/peerSize)
	for i := 0; i < len(data); i += peerSize {
		ip := make(net.IP, 4)
		copy(ip, data[i:i+4])
		peers = append(peers, Peer{
			IP:   ip,
			Port: binary.BigEndian.Uint16(data[i+4 : i+6]),
		})
	}
	return peers, nil
}

func randomUint32() (uint32, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1<<32))
	if err != nil {
		return 0, fmt.Errorf("generate random uint32: %w", err)
	}
	return uint32(n.Uint64()), nil
}

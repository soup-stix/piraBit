package peer

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"pirabit/torrent"
	"pirabit/tracker"
)

const (
	protocolStr     = "BitTorrent protocol"
	handshakeLen    = 68
	dialTimeout     = 5 * time.Second
	messageTimeout  = 15 * time.Second
	blockSize       = 16384 // 16 KiB standard BEP 3 block
	maxPipeline     = 5
	msgChoke        byte = 0
	msgUnchoke      byte = 1
	msgInterested   byte = 2
	msgHave         byte = 4
	msgBitfield     byte = 5
	msgRequest      byte = 6
	msgPiece        byte = 7
)

type peerConn struct {
	addr     string
	conn     net.Conn
	choked   bool
	bitfield []byte
}

// Download initializes t's bitfield/queue and spawns one goroutine per peer from trackerResults.
// Each peer worker pulls pieces it owns from t.PieceQueue, downloads and verifies them, and writes them to destDir.
func Download(ctx context.Context, t *torrent.Torrent, trackerResults map[string]tracker.TrackerDetails, peerID [20]byte, destDir string) error {
	if t == nil || t.Info == nil {
		return fmt.Errorf("nil torrent info")
	}

	loaded := t.InitOrLoadBitfield(destDir)
	numPieces := len(t.Info.Pieces)
	if numPieces == 0 {
		return nil
	}
	if loaded > 0 {
		fmt.Printf("Resumed from bitfield: %d/%d pieces already completed\n", loaded, numPieces)
	}
	if t.RemainingPieces() == 0 {
		return nil
	}

	defer func() {
		_ = t.SaveBitfield(destDir)
	}()

	peers := collectUniquePeers(trackerResults)
	if len(peers) == 0 {
		return fmt.Errorf("no peers available from trackers")
	}

	var wg sync.WaitGroup
	for _, addr := range peers {
		wg.Add(1)
		go func(peerAddr string) {
			defer wg.Done()
			runPeerWorker(ctx, t, peerAddr, peerID, destDir)
		}(addr)
	}
	wg.Wait()

	rem := t.RemainingPieces()
	if rem > 0 {
		return fmt.Errorf("download incomplete: %d/%d pieces remaining", rem, numPieces)
	}
	return nil
}

func runPeerWorker(ctx context.Context, t *torrent.Torrent, addr string, peerID [20]byte, destDir string) {
	p, err := dialAndHandshake(ctx, addr, t.InfoHash, peerID, len(t.Info.Pieces))
	if err != nil {
		return
	}
	defer p.conn.Close()

	if bf, hasAny := t.BitfieldSnapshot(); hasAny {
		if err := p.sendBitfield(bf); err != nil {
			return
		}
	}

	if err := p.sendInterested(); err != nil {
		return
	}

	// Read initial bitfield/have/unchoke messages before pulling from the queue.
	if err := p.waitUntilUnchoked(ctx); err != nil {
		return
	}

	numPieces := len(t.Info.Pieces)
	missedStreak := 0

	for {
		select {
		case <-ctx.Done():
			return
		case pieceIdx, ok := <-t.PieceQueue:
			if !ok {
				return
			}

			if !torrent.HasPiece(p.bitfield, pieceIdx) {
				t.RequeuePiece(pieceIdx)
				missedStreak++
				if missedStreak >= numPieces {
					// Peer doesn't have any remaining pieces we need.
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			missedStreak = 0

			if p.choked {
				t.RequeuePiece(pieceIdx)
				if err := p.waitUntilUnchoked(ctx); err != nil {
					return
				}
				continue
			}

			data, err := p.downloadPiece(ctx, pieceIdx, t.PieceSize(pieceIdx))
			if err != nil {
				t.RequeuePiece(pieceIdx)
				if p.choked {
					if err := p.waitUntilUnchoked(ctx); err != nil {
						return
					}
					continue
				}
				return
			}

			sum := sha1.Sum(data)
			if sum != t.Info.Pieces[pieceIdx] {
				t.RequeuePiece(pieceIdx)
				return
			}

			if err := t.WritePiece(destDir, pieceIdx, data); err != nil {
				t.RequeuePiece(pieceIdx)
				return
			}

			completed, rem := t.MarkPieceDone(pieceIdx, p.addr)
			if completed {
				doneCount := numPieces - rem
				pct := float64(doneCount) / float64(numPieces) * 100
				fmt.Printf("[%5.1f%%] Piece %d/%d downloaded from %s\n", pct, doneCount, numPieces, p.addr)
				if doneCount%10 == 0 || rem == 0 {
					_ = t.SaveBitfield(destDir)
				}
			}
			if rem == 0 {
				return
			}
		}
	}
}

func dialAndHandshake(ctx context.Context, addr string, infoHash torrent.InfoHash, peerID [20]byte, numPieces int) (*peerConn, error) {
	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	if err := sendHandshake(conn, infoHash, peerID); err != nil {
		conn.Close()
		return nil, err
	}
	if err := readHandshake(conn, infoHash); err != nil {
		conn.Close()
		return nil, err
	}

	return &peerConn{
		addr:     addr,
		conn:     conn,
		choked:   true,
		bitfield: make([]byte, (numPieces+7)/8),
	}, nil
}

func (p *peerConn) waitUntilUnchoked(ctx context.Context) error {
	for p.choked {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = p.conn.SetReadDeadline(time.Now().Add(messageTimeout))
		msgID, payload, isKeepAlive, err := readMessage(p.conn)
		if err != nil {
			return err
		}
		if isKeepAlive {
			continue
		}
		p.handleStateMessage(msgID, payload)
	}
	return nil
}

func (p *peerConn) handleStateMessage(msgID byte, payload []byte) {
	switch msgID {
	case msgChoke:
		p.choked = true
	case msgUnchoke:
		p.choked = false
	case msgBitfield:
		copy(p.bitfield, payload)
	case msgHave:
		if len(payload) == 4 {
			idx := int(binary.BigEndian.Uint32(payload))
			torrent.SetPiece(p.bitfield, idx)
		}
	}
}

func (p *peerConn) downloadPiece(ctx context.Context, pieceIdx int, pieceSize int) ([]byte, error) {
	if pieceSize <= 0 {
		return nil, fmt.Errorf("invalid piece size %d", pieceSize)
	}

	buf := make([]byte, pieceSize)
	requested := 0
	downloaded := 0
	inFlight := 0

	for downloaded < pieceSize {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		for inFlight < maxPipeline && requested < pieceSize {
			if p.choked {
				return nil, fmt.Errorf("choked by peer")
			}
			reqLen := blockSize
			if pieceSize-requested < reqLen {
				reqLen = pieceSize - requested
			}
			_ = p.conn.SetWriteDeadline(time.Now().Add(messageTimeout))
			if err := p.sendRequest(pieceIdx, requested, reqLen); err != nil {
				return nil, err
			}
			inFlight++
			requested += reqLen
		}

		_ = p.conn.SetReadDeadline(time.Now().Add(messageTimeout))
		msgID, payload, isKeepAlive, err := readMessage(p.conn)
		if err != nil {
			return nil, err
		}
		if isKeepAlive {
			continue
		}

		if msgID == msgPiece {
			if len(payload) < 8 {
				return nil, fmt.Errorf("piece message too short")
			}
			respIdx := int(binary.BigEndian.Uint32(payload[0:4]))
			begin := int(binary.BigEndian.Uint32(payload[4:8]))
			block := payload[8:]

			if respIdx != pieceIdx {
				continue
			}
			if begin < 0 || begin+len(block) > pieceSize {
				return nil, fmt.Errorf("block out of bounds: begin=%d len=%d", begin, len(block))
			}

			copy(buf[begin:], block)
			downloaded += len(block)
			inFlight--
		} else {
			p.handleStateMessage(msgID, payload)
			if p.choked {
				return nil, fmt.Errorf("choked by peer")
			}
		}
	}

	return buf, nil
}

func (p *peerConn) sendBitfield(bf []byte) error {
	_ = p.conn.SetWriteDeadline(time.Now().Add(dialTimeout))
	msg := make([]byte, 5+len(bf))
	binary.BigEndian.PutUint32(msg[0:4], uint32(1+len(bf)))
	msg[4] = msgBitfield
	copy(msg[5:], bf)
	_, err := p.conn.Write(msg)
	return err
}

func (p *peerConn) sendInterested() error {
	_ = p.conn.SetWriteDeadline(time.Now().Add(dialTimeout))
	msg := [5]byte{0, 0, 0, 1, msgInterested}
	_, err := p.conn.Write(msg[:])
	return err
}

func (p *peerConn) sendRequest(index, begin, length int) error {
	var msg [17]byte
	binary.BigEndian.PutUint32(msg[0:4], 13)
	msg[4] = msgRequest
	binary.BigEndian.PutUint32(msg[5:9], uint32(index))
	binary.BigEndian.PutUint32(msg[9:13], uint32(begin))
	binary.BigEndian.PutUint32(msg[13:17], uint32(length))
	_, err := p.conn.Write(msg[:])
	return err
}

func collectUniquePeers(trackerResults map[string]tracker.TrackerDetails) []string {
	seen := make(map[string]struct{})
	var addrs []string

	for _, details := range trackerResults {
		if details.Err != nil {
			continue
		}
		for _, p := range details.Peers {
			addr := net.JoinHostPort(p.IP.String(), fmt.Sprintf("%d", p.Port))
			if _, ok := seen[addr]; ok {
				continue
			}
			seen[addr] = struct{}{}
			addrs = append(addrs, addr)
		}
	}

	return addrs
}

func sendHandshake(w io.Writer, infoHash torrent.InfoHash, peerID [20]byte) error {
	var hs [handshakeLen]byte
	hs[0] = byte(len(protocolStr))
	copy(hs[1:20], protocolStr)
	copy(hs[28:48], infoHash[:])
	copy(hs[48:68], peerID[:])

	_, err := w.Write(hs[:])
	return err
}

func readHandshake(r io.Reader, expectedInfoHash torrent.InfoHash) error {
	var hs [handshakeLen]byte
	if _, err := io.ReadFull(r, hs[:]); err != nil {
		return err
	}
	if int(hs[0]) != len(protocolStr) || string(hs[1:20]) != protocolStr {
		return fmt.Errorf("invalid protocol header")
	}
	if !bytes.Equal(hs[28:48], expectedInfoHash[:]) {
		return fmt.Errorf("info_hash mismatch")
	}
	return nil
}

func readMessage(r io.Reader) (msgID byte, payload []byte, isKeepAlive bool, err error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return 0, nil, false, err
	}
	length := binary.BigEndian.Uint32(lenBuf[:])
	if length == 0 {
		return 0, nil, true, nil
	}
	if length > 1<<20 {
		return 0, nil, false, fmt.Errorf("message too large: %d", length)
	}

	msgBuf := make([]byte, length)
	if _, err := io.ReadFull(r, msgBuf); err != nil {
		return 0, nil, false, err
	}
	return msgBuf[0], msgBuf[1:], false, nil
}

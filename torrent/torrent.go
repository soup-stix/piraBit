package torrent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// PieceStatus tracks whether a piece is downloaded and which peer is assigned to it.
type PieceStatus struct {
	Done bool
	Peer string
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
	InfoHash   InfoHash            `bencode:"-"`
	Bitfield   []byte              `bencode:"-"`
	PieceMap   map[int]PieceStatus `bencode:"-"`
	PieceQueue chan int            `bencode:"-"`

	mu          sync.Mutex
	remaining   int
	queueClosed bool
	// rawInfoDict []byte   `bencode:"-"` // Store for hash calculation
}

// BitfieldPath returns the path to the resume bitfield file in destDir.
func (t *Torrent) BitfieldPath(destDir string) string {
	return filepath.Join(destDir, t.InfoHash.String()+".bitfield")
}

// InitBitfield initializes an empty BEP 3 bitfield, PieceMap, and buffered PieceQueue
// for all pieces in the torrent.
func (t *Torrent) InitBitfield() {
	_ = t.InitOrLoadBitfield("")
}

// InitOrLoadBitfield initializes Bitfield, PieceMap, and PieceQueue, loading any saved
// .bitfield resume file from destDir when present so already-completed pieces are skipped.
func (t *Torrent) InitOrLoadBitfield(destDir string) (loadedPieces int) {
	if t == nil || t.Info == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	numPieces := len(t.Info.Pieces)
	bfLen := (numPieces + 7) / 8
	t.Bitfield = make([]byte, bfLen)
	if destDir != "" {
		if saved, err := os.ReadFile(t.BitfieldPath(destDir)); err == nil && len(saved) == bfLen {
			copy(t.Bitfield, saved)
		}
	}

	t.PieceMap = make(map[int]PieceStatus, numPieces)
	t.PieceQueue = make(chan int, numPieces)
	t.remaining = 0
	t.queueClosed = false

	for i := 0; i < numPieces; i++ {
		if HasPiece(t.Bitfield, i) {
			t.PieceMap[i] = PieceStatus{Done: true}
			loadedPieces++
		} else {
			t.PieceMap[i] = PieceStatus{}
			t.PieceQueue <- i
			t.remaining++
		}
	}
	if t.remaining == 0 {
		close(t.PieceQueue)
		t.queueClosed = true
	}
	return loadedPieces
}

// SaveBitfield atomically writes a snapshot of t.Bitfield to destDir/<InfoHash>.bitfield.
func (t *Torrent) SaveBitfield(destDir string) error {
	if t == nil || destDir == "" {
		return nil
	}
	t.mu.Lock()
	snapshot := make([]byte, len(t.Bitfield))
	copy(snapshot, t.Bitfield)
	t.mu.Unlock()

	path := t.BitfieldPath(destDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, snapshot, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// BitfieldSnapshot returns a thread-safe copy of t.Bitfield and whether any bit is set.
func (t *Torrent) BitfieldSnapshot() ([]byte, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snap := make([]byte, len(t.Bitfield))
	copy(snap, t.Bitfield)
	hasAny := false
	for _, b := range snap {
		if b != 0 {
			hasAny = true
			break
		}
	}
	return snap, hasAny
}

// MarkPieceDone marks a piece as downloaded and closes PieceQueue when all pieces finish.
func (t *Torrent) MarkPieceDone(index int, peerAddr string) (completed bool, remaining int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if st, ok := t.PieceMap[index]; ok && st.Done {
		return false, t.remaining
	}
	SetPiece(t.Bitfield, index)
	t.PieceMap[index] = PieceStatus{
		Done: true,
		Peer: peerAddr,
	}
	if t.remaining > 0 {
		t.remaining--
	}
	if t.remaining == 0 && !t.queueClosed && t.PieceQueue != nil {
		close(t.PieceQueue)
		t.queueClosed = true
	}
	return true, t.remaining
}

// RemainingPieces returns the number of pieces not yet downloaded.
func (t *Torrent) RemainingPieces() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.remaining
}

// RequeuePiece safely pushes an unfinished piece index back onto PieceQueue.
func (t *Torrent) RequeuePiece(index int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.queueClosed || t.PieceQueue == nil {
		return
	}
	t.PieceQueue <- index
}

// TotalLength returns the total byte size of all files in the torrent.
func (t *Torrent) TotalLength() int64 {
	if t == nil || t.Info == nil {
		return 0
	}
	if t.Info.Length != nil {
		return *t.Info.Length
	}
	var sum int64
	for _, f := range t.Info.Files {
		sum += f.Length
	}
	return sum
}

// PieceSize returns the exact byte length of the piece at index.
func (t *Torrent) PieceSize(index int) int {
	if t == nil || t.Info == nil || index < 0 || index >= len(t.Info.Pieces) {
		return 0
	}
	total := t.TotalLength()
	start := int64(index) * t.Info.PieceLength
	end := start + t.Info.PieceLength
	if end > total {
		end = total
	}
	if end <= start {
		return 0
	}
	return int(end - start)
}

// WritePiece writes a verified piece's bytes to the appropriate file(s) inside destDir.
func (t *Torrent) WritePiece(destDir string, index int, data []byte) error {
	if t == nil || t.Info == nil {
		return fmt.Errorf("nil torrent info")
	}

	pieceStart := int64(index) * t.Info.PieceLength
	pieceEnd := pieceStart + int64(len(data))

	// Single-file torrent
	if len(t.Info.Files) == 0 {
		targetPath := filepath.Join(destDir, t.Info.Name)
		return writeAtOffset(targetPath, pieceStart, data)
	}

	// Multi-file torrent: files are laid out contiguously under destDir/Info.Name
	baseDir := filepath.Join(destDir, t.Info.Name)
	var fileStart int64
	for _, f := range t.Info.Files {
		fileEnd := fileStart + f.Length
		if pieceEnd <= fileStart {
			break
		}
		if pieceStart < fileEnd {
			overlapStart := maxInt64(pieceStart, fileStart)
			overlapEnd := minInt64(pieceEnd, fileEnd)
			if overlapEnd > overlapStart {
				dataStart := overlapStart - pieceStart
				dataEnd := overlapEnd - pieceStart
				fileOffset := overlapStart - fileStart
				relPath := filepath.Join(f.Path...)
				targetPath := filepath.Join(baseDir, relPath)
				if err := writeAtOffset(targetPath, fileOffset, data[dataStart:dataEnd]); err != nil {
					return err
				}
			}
		}
		fileStart = fileEnd
	}
	return nil
}

func writeAtOffset(path string, offset int64, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	if _, err := f.WriteAt(data, offset); err != nil {
		return fmt.Errorf("write %s at %d: %w", path, offset, err)
	}
	return nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// HasPiece reports whether piece index is set in a BEP 3 MSB-first bitfield.
func HasPiece(bf []byte, index int) bool {
	byteIdx := index / 8
	if index < 0 || byteIdx >= len(bf) {
		return false
	}
	offset := index % 8
	return bf[byteIdx]&(1<<(7-offset)) != 0
}

// SetPiece marks piece index as available in a BEP 3 MSB-first bitfield.
func SetPiece(bf []byte, index int) {
	byteIdx := index / 8
	if index < 0 || byteIdx >= len(bf) {
		return
	}
	offset := index % 8
	bf[byteIdx] |= 1 << (7 - offset)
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

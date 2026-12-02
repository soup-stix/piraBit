package main

import (
	"crypto/rand"
	"fmt"
	"net"
	"os"

	"github.com/jackpal/bencode-go"
	"golang.org/x/net/proxy"

	pirabencode "pirabit/bencode"
	"pirabit/tracker"
)

func main() {
	_ = bencode.Marshal
	_ = net.Dial
	_ = proxy.Direct

	cmdArgs := os.Args[1:]

	if len(cmdArgs) == 0 || cmdArgs[0] == "help" {
		fmt.Println("piraBit command line Bit Torrent client \n")
		fmt.Println("Command: download")
		fmt.Println("Usage: piraBit download <torrent file path> <download folder path>\n")
		fmt.Println("Command: info")
		fmt.Println("Usage: piraBit info <torrent file path>\n")
	} else if cmdArgs[0] == "download" {
		if len(cmdArgs) < 2 {
			fmt.Println("Missing torrent file path")
			return
		}
		torrentFilePath := cmdArgs[1]
		parsedTorrent, err := pirabencode.ReadFileAndParseBencode(torrentFilePath)
		if err != nil {
			fmt.Println("Error:", err)
			return
		}
		fmt.Print(parsedTorrent)
		fmt.Printf("InfoHash: %s\n", parsedTorrent.InfoHash)

		peerID := generatePeerID()
		detailsMap := tracker.GatherTrackerDetails(parsedTorrent, parsedTorrent.InfoHash, peerID, 6881)
		fmt.Println("\nTracker Details:")
		for trackerURL, details := range detailsMap {
			fmt.Printf("  %s:\n", trackerURL)
			if details.Err != nil {
				fmt.Printf("    Error: %v\n", details.Err)
				continue
			}
			fmt.Printf("    Interval: %ds | Seeders: %d | Leechers: %d | Peers: %d\n",
				details.Interval, details.Seeders, details.Leechers, len(details.Peers))
			for _, p := range details.Peers {
				fmt.Printf("      - %s:%d\n", p.IP, p.Port)
			}
		}
	} else if cmdArgs[0] == "info" {
		if len(cmdArgs) < 2 {
			fmt.Println("Missing torrent file path")
			return
		}
		torrentFilePath := cmdArgs[1]
		parsedTorrent, err := pirabencode.ReadFileAndParseBencode(torrentFilePath)
		if err != nil {
			fmt.Println("Error:", err)
			return
		}
		fmt.Print(parsedTorrent.Info)
	} else {
		fmt.Println("Invalid command")
	}

}

func generatePeerID() [20]byte {
	var id [20]byte
	copy(id[:8], "-PB0001-")
	_, _ = rand.Read(id[8:])
	return id
}

package main

import (
	"fmt"
	"net"
	"os"

	"github.com/jackpal/bencode-go"
	"golang.org/x/net/proxy"

	pirabencode "pirabit/bencode"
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

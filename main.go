package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	pirabencode "pirabit/bencode"
	"pirabit/peer"
	"pirabit/torrent"
	"pirabit/tracker"
)

const (
	winDetachedProcess             = 0x00000008
	winCreateNewProcessGroup       = 0x00000200
	winProcessQueryLimitedInfo     = 0x1000
	winProcessStillActive      int = 259
)

func main() {
	cmdArgs := os.Args[1:]

	if len(cmdArgs) == 0 || cmdArgs[0] == "help" {
		printHelp()
		return
	}

	switch cmdArgs[0] {
	case "download":
		if len(cmdArgs) < 2 {
			fmt.Println("Missing torrent file path")
			return
		}
		destDir := "."
		if len(cmdArgs) >= 3 {
			destDir = cmdArgs[2]
		}
		startBackgroundDownload(cmdArgs[1], destDir)
	case "_worker":
		if len(cmdArgs) < 3 {
			fmt.Println("Missing worker arguments")
			return
		}
		runDownloadWorker(cmdArgs[1], cmdArgs[2])
	case "progress":
		if len(cmdArgs) < 2 {
			fmt.Println("Missing torrent file path")
			return
		}
		destDir := "."
		if len(cmdArgs) >= 3 {
			destDir = cmdArgs[2]
		}
		showProgress(cmdArgs[1], destDir)
	case "info":
		if len(cmdArgs) < 2 {
			fmt.Println("Missing torrent file path")
			return
		}
		parsedTorrent, err := pirabencode.ReadFileAndParseBencode(cmdArgs[1])
		if err != nil {
			fmt.Println("Error:", err)
			return
		}
		fmt.Print(parsedTorrent.Info)
	default:
		fmt.Println("Invalid command")
	}
}

func printHelp() {
	fmt.Println("piraBit command line BitTorrent client")
	fmt.Println()
	fmt.Println("Command: download")
	fmt.Println("Usage: piraBit download <torrent file path> [download folder path]")
	fmt.Println()
	fmt.Println("Command: progress")
	fmt.Println("Usage: piraBit progress <torrent file path> [download folder path]")
	fmt.Println()
	fmt.Println("Command: info")
	fmt.Println("Usage: piraBit info <torrent file path>")
}

func startBackgroundDownload(torrentPath, destDir string) {
	absTorrent, err := filepath.Abs(torrentPath)
	if err != nil {
		fmt.Println("Error resolving torrent path:", err)
		return
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		fmt.Println("Error resolving destination path:", err)
		return
	}

	parsedTorrent, err := pirabencode.ReadFileAndParseBencode(absTorrent)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}

	if err := os.MkdirAll(absDest, 0o755); err != nil {
		fmt.Println("Error creating destination directory:", err)
		return
	}

	logPath := filepath.Join(absDest, parsedTorrent.InfoHash.String()+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Println("Error opening log file:", err)
		return
	}
	defer logFile.Close()

	exePath, err := os.Executable()
	if err != nil {
		fmt.Println("Error locating executable:", err)
		return
	}

	cmd := exec.Command(exePath, "_worker", absTorrent, absDest)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winDetachedProcess | winCreateNewProcessGroup,
	}

	if err := cmd.Start(); err != nil {
		fmt.Println("Error starting background download:", err)
		return
	}

	fmt.Printf("Download started in background (PID: %d)\n", cmd.Process.Pid)
	fmt.Printf("Torrent:  %s\n", parsedTorrent.Info.Name)
	fmt.Printf("InfoHash: %s\n", parsedTorrent.InfoHash)
	fmt.Printf("Dest:     %s\n", absDest)
	fmt.Printf("Log:      %s\n", logPath)
	fmt.Printf("Check progress with: piraBit progress %q %q\n", torrentPath, destDir)
}

func runDownloadWorker(torrentPath, destDir string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	parsedTorrent, err := pirabencode.ReadFileAndParseBencode(torrentPath)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}

	pidPath := filepath.Join(destDir, parsedTorrent.InfoHash.String()+".pid")
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())), 0o644)
	defer os.Remove(pidPath)

	fmt.Print(parsedTorrent)
	fmt.Printf("InfoHash: %s\n", parsedTorrent.InfoHash)

	peerID := generatePeerID()
	detailsMap := tracker.GatherTrackerDetails(parsedTorrent, parsedTorrent.InfoHash, peerID, 6881)

	fmt.Printf("\nStarting download to %q...\n", destDir)
	if err := peer.Download(ctx, parsedTorrent, detailsMap, peerID, destDir); err != nil {
		if ctx.Err() != nil {
			fmt.Println("Download paused; bitfield saved for resume.")
			return
		}
		fmt.Println("Download error:", err)
		return
	}
	fmt.Println("Download complete!")
}

func showProgress(torrentPath, destDir string) {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		fmt.Println("Error resolving destination path:", err)
		return
	}

	parsedTorrent, err := pirabencode.ReadFileAndParseBencode(torrentPath)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}

	donePieces := parsedTorrent.InitOrLoadBitfield(absDest)
	totalPieces := len(parsedTorrent.Info.Pieces)
	pct := 0.0
	if totalPieces > 0 {
		pct = float64(donePieces) / float64(totalPieces) * 100
	}

	status := statusLabel(parsedTorrent, absDest, donePieces, totalPieces)
	bar := renderProgressBar(pct, 30)

	fmt.Printf("Torrent:  %s\n", parsedTorrent.Info.Name)
	fmt.Printf("InfoHash: %s\n", parsedTorrent.InfoHash)
	fmt.Printf("Status:   %s\n", status)
	fmt.Printf("Progress: %s %.1f%% (%d/%d pieces)\n", bar, pct, donePieces, totalPieces)
	fmt.Printf("Bitfield: %s\n", parsedTorrent.BitfieldPath(absDest))
}

func statusLabel(t *torrent.Torrent, destDir string, donePieces, totalPieces int) string {
	if totalPieces > 0 && donePieces == totalPieces {
		return "Completed"
	}

	pidPath := filepath.Join(destDir, t.InfoHash.String()+".pid")
	if pidBytes, err := os.ReadFile(pidPath); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes))); err == nil && isProcessRunning(pid) {
			return fmt.Sprintf("Downloading (PID %d)", pid)
		}
	}

	if _, err := os.Stat(t.BitfieldPath(destDir)); err == nil {
		return "Paused / Stopped"
	}
	return "Not Started"
}

func isProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(winProcessQueryLimitedInfo, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)

	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	return int(exitCode) == winProcessStillActive
}

func renderProgressBar(pct float64, width int) string {
	filled := int(pct / 100 * float64(width))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("#", filled) + strings.Repeat("-", width-filled) + "]"
}

func generatePeerID() [20]byte {
	var id [20]byte
	copy(id[:8], "-PB0001-")
	_, _ = rand.Read(id[8:])
	return id
}

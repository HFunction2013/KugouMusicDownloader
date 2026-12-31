package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

const version = "0.1.8"

type globalOptions struct {
	ConfigPath     string
	ConfigExplicit bool
	Debug          bool
	Timeout        time.Duration
	KggDB          string
}

type app struct {
	opts   globalOptions
	client *kugou.Client
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := run(ctx, os.Args[1:])
	os.Exit(code)
}

func run(ctx context.Context, args []string) int {
	gopts, rest, err := extractGlobalOptions(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	a := &app{opts: gopts}
	if len(rest) == 0 {
		printGlobalUsage(os.Stdout)
		return 0
	}
	switch rest[0] {
	case "help", "-h", "--help":
		printGlobalUsage(os.Stdout)
		return 0
	case "version", "--version", "-v":
		fmt.Printf("kmd %s\n", version)
		return 0
	}
	var cmdErr error
	switch rest[0] {
	case "login":
		cmdErr = a.cmdLogin(ctx, rest[1:])
	case "logout":
		cmdErr = a.cmdLogout(ctx)
	case "whoami", "user":
		cmdErr = a.cmdWhoami(ctx, rest[1:])
	case "vip":
		cmdErr = a.cmdVip(ctx, rest[1:])
	case "search":
		cmdErr = a.cmdSearch(ctx, rest[1:])
	case "hot":
		cmdErr = a.cmdHot(ctx, rest[1:])
	case "download", "dl":
		cmdErr = a.cmdDownload(ctx, rest[1:])
	case "download-playlist":
		cmdErr = a.cmdDownloadPlaylist(ctx, rest[1:])
	case "download-mv":
		cmdErr = a.cmdDownloadMV(ctx, rest[1:])
	case "lyric", "lyrics":
		cmdErr = a.cmdLyric(ctx, rest[1:])
	case "decrypt":
		cmdErr = a.cmdDecrypt(ctx, rest[1:])
	case "gui":
		cmdErr = a.cmdGUI(ctx, rest[1:])
	case "config":
		cmdErr = a.cmdConfig(ctx, rest[1:])
	case "portable":
		cmdErr = a.cmdPortable(ctx, rest[1:])
	case "settings":
		cmdErr = a.cmdSettings(ctx, rest[1:])
	case "threads":
		cmdErr = a.cmdThreads(ctx, rest[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", rest[0])
		printGlobalUsage(os.Stderr)
		return 2
	}
	if cmdErr != nil {
		if errors.Is(cmdErr, flag.ErrHelp) {
			return 0
		}
		if ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, "interrupted")
			return 130
		}
		fmt.Fprintln(os.Stderr, "error:", cmdErr)
		return 1
	}
	return 0
}

func extractGlobalOptions(args []string) (globalOptions, []string, error) {
	opts := globalOptions{Timeout: 30 * time.Second}
	out := make([]string, 0, len(args))
	afterDashDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if afterDashDash {
			out = append(out, a)
			continue
		}
		if a == "--" {
			afterDashDash = true
			out = append(out, a)
			continue
		}
		switch {
		case a == "--config":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--config requires a value")
			}
			opts.ConfigPath = args[i+1]
			opts.ConfigExplicit = true
			i++
		case strings.HasPrefix(a, "--config="):
			opts.ConfigPath = strings.TrimPrefix(a, "--config=")
			opts.ConfigExplicit = true
		case a == "--debug":
			opts.Debug = true
		case a == "--timeout":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--timeout requires seconds")
			}
			d, err := parseSeconds(args[i+1])
			if err != nil {
				return opts, nil, err
			}
			opts.Timeout = d
			i++
		case strings.HasPrefix(a, "--timeout="):
			d, err := parseSeconds(strings.TrimPrefix(a, "--timeout="))
			if err != nil {
				return opts, nil, err
			}
			opts.Timeout = d
		case a == "--kgg-db":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--kgg-db requires a path")
			}
			opts.KggDB = args[i+1]
			i++
		case strings.HasPrefix(a, "--kgg-db="):
			opts.KggDB = strings.TrimPrefix(a, "--kgg-db=")
		default:
			out = append(out, a)
		}
	}
	if !opts.ConfigExplicit {
		opts.ConfigPath = resolveConfigPath()
	}
	return opts, out, nil
}

func parseSeconds(s string) (time.Duration, error) {
	var sec float64
	if _, err := fmt.Sscanf(s, "%g", &sec); err != nil || sec <= 0 {
		return 0, fmt.Errorf("invalid timeout %q", s)
	}
	return time.Duration(sec * float64(time.Second)), nil
}

func (a *app) getClient() (*kugou.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	c, err := kugou.NewClient(a.opts.ConfigPath, a.opts.Debug)
	if err != nil {
		return nil, err
	}
	if a.opts.Timeout > 0 {
		c.HTTP.Timeout = a.opts.Timeout
	}
	a.client = c
	return c, nil
}

func printGlobalUsage(w io.Writer) {
	fmt.Fprintf(w, `KugouMusicDownloader (kmd) %s
Console CLI and local web GUI for Kugou Concept Edition (lite API): login, free VIP, search and downloads.

Usage:
  kmd [global flags] <command> [options]
  kmd                              Print this help

Global flags:
  --config <path>    Session/device config file (default: %s)
  --timeout <sec>    HTTP timeout for API requests (default: 30)
  --debug            Print HTTP debug logs to stderr
  --kgg-db <path>    KGG database for KGM crypto v5 decryption
  -h, --help         Show help
  -v, --version      Show version

Commands:
  login [qr]                      Login with QR code (default)
  login phone <mobile> [--code N] Login with SMS verification code
  login password <user> <pass>    Login with username and password
  login refresh                   Refresh token
  logout                          Clear local login session
  whoami [--json]                 Show local session and account info
  vip status [--json]             Show Concept VIP info
  vip auto [--day YYYY-MM-DD] [--force] [--json]  Auto-claim + upgrade daily VIP (runs on login/GUI startup too)
  vip claim [--day YYYY-MM-DD] [--upgrade]  Claim free daily VIP
  vip days [--json]               Show VIP days claimed this month
  search [flags] <keywords...>    Search songs/playlists/albums/artists/MVs/lyrics
  hot                             Show hot search keywords
  download [flags] <hash>         Download a song by hash
  download-playlist [flags] <id>  Download all songs in a playlist
  download-mv [flags] [hash]      Download an MV by hash or --song <album_audio_id>
  lyric search [flags] <keywords...>    Search lyric candidates (lyrics.kugou.com)
  lyric download [flags] <keywords...>  Download/decrypt lyrics (or use --id/--accesskey)
  lyric decrypt [flags] <path...>       Decrypt local .krc lyric files to .lrc
  decrypt [flags] <path...>       Decrypt local .kgm/.kgma/.vpr or .krc files
  gui [--addr 127.0.0.1:8765] [--out DIR] [--no-open]  Start local web GUI
  Note: download/download-playlist support --lyric to save lyrics with songs
  config                          Show config path and device identity
  portable [on|off|status]        Toggle portable mode (config + settings.ini next to executable)
  settings [show]                 Show settings.ini path, portable state, download threads and quality
  settings threads <N>            Set playlist download threads (1-64, default 4) in settings.ini
  settings quality <value>        Set default download quality (auto, 128, 320, flac, high, super, viper_clear, viper_tape, viper_atmos, multitrack)
  threads [N]                     Alias for "settings threads"

Run "kmd <command> -h" for command-specific options.
`, version, resolveConfigPath())
}

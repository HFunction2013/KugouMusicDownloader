package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// parseInterspersed parses flags mixed with positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	pos := []string{}
	for {
		if len(args) > 0 && args[0] == "--" {
			pos = append(pos, args[1:]...)
			return pos, nil
		}
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

func printJSON(w io.Writer, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, "error: encode json:", err)
		return
	}
	w.Write(buf.Bytes())
}

func requireLogin(c *kugou.Client) error {
	if !c.Session.LoggedIn() {
		return fmt.Errorf("not logged in: run `kmd login qr` or `kmd login phone <mobile>` first")
	}
	return nil
}

func formatDuration(seconds int64) string {
	if seconds <= 0 {
		return "-"
	}
	if seconds > 10000 { // milliseconds
		seconds /= 1000
	}
	m := seconds / 60
	s := seconds % 60
	if m >= 60 {
		return fmt.Sprintf("%d:%02d:%02d", m/60, m%60, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func maskToken(tok string) string {
	if tok == "" {
		return ""
	}
	if len(tok) <= 8 {
		return "***"
	}
	return tok[:4] + "..." + tok[len(tok)-4:]
}

func printMapLines(w io.Writer, m map[string]any, indent string) {
	if len(m) == 0 {
		fmt.Fprintf(w, "%s(empty)\n", indent)
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		switch t := v.(type) {
		case map[string]any:
			if len(t) == 0 {
				fmt.Fprintf(w, "%s%s: {}\n", indent, k)
				continue
			}
			fmt.Fprintf(w, "%s%s:\n", indent, k)
			printMapLines(w, t, indent+"  ")
		case []any:
			fmt.Fprintf(w, "%s%s: %s\n", indent, k, compactJSON(t))
		default:
			fmt.Fprintf(w, "%s%s: %s\n", indent, k, kugou.AsString(v))
		}
	}
}

func compactJSON(v any) string {
	b, err := kugou.JSONMarshalCompact(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func printAPIErrorHints(err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	if strings.Contains(msg, "20028") || strings.Contains(msg, "需要验证") || strings.Contains(msg, "verification") {
		fmt.Fprintln(os.Stderr, "hint: Kugou requested anti-bot verification (errcode 20028). Try logging in with the Concept Edition account, waiting a while, or using another network; also make sure the device dfid was obtained.")
	}
	if strings.Contains(msg, "152") {
		fmt.Fprintln(os.Stderr, "hint: errcode 152 usually means login is required: run `kmd login qr` or `kmd login phone <mobile>`.")
	}
}

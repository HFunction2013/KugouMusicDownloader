package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/HFunction2013/KugouMusicDownloader/internal/decrypt"
	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func normalizeLyricFormat(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "krc"
	}
	if s == "txt" {
		return "lrc"
	}
	return s
}

func isValidLyricFormat(f string) bool {
	return f == "krc" || f == "lrc"
}

func stripKnownLyricExt(name string) string {
	lower := strings.ToLower(name)
	for _, ext := range []string{".krc", ".lrc"} {
		if strings.HasSuffix(lower, ext) {
			return name[:len(name)-len(ext)]
		}
	}
	return name
}

func lyricDefaultBase(c *kugou.LyricCandidate) string {
	if c == nil {
		return "lyric"
	}
	if c.Singer != "" && c.Song != "" {
		return c.Singer + " - " + c.Song
	}
	if c.Song != "" {
		return c.Song
	}
	if c.ID != "" {
		return "lyric-" + c.ID
	}
	return "lyric"
}

func (a *app) cmdLyric(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: kmd lyric <search|download|decrypt> [flags] ...")
	}
	switch args[0] {
	case "search":
		return a.cmdLyricSearch(ctx, args[1:])
	case "download", "get":
		return a.cmdLyricDownload(ctx, args[1:])
	case "decrypt":
		return a.cmdLyricDecrypt(ctx, args[1:])
	case "help", "-h", "--help":
		fmt.Println("Usage: kmd lyric <search|download|decrypt> [flags] ...")
		fmt.Println("  search   search lyric candidates via lyrics.kugou.com")
		fmt.Println("  download download a lyric (KRC decrypted to LRC by default)")
		fmt.Println("  decrypt  decrypt local .krc lyric files")
		return nil
	default:
		return fmt.Errorf("unknown lyric subcommand: %s (expected search, download, decrypt)", args[0])
	}
}

func (a *app) cmdLyricSearch(ctx context.Context, args []string) error {
	fs := newFlagSet("lyric search")
	hash := fs.String("hash", "", "song hash (optional)")
	albumAudioID := fs.Int64("album-audio-id", 0, "album_audio_id / MixSongID (optional)")
	audioID := fs.Int64("audio-id", 0, "alias of --album-audio-id")
	duration := fs.Int64("duration", 0, "song duration in milliseconds (optional)")
	jsonOut := fs.Bool("json", false, "output raw JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if *albumAudioID == 0 {
		*albumAudioID = *audioID
	}
	keyword := strings.TrimSpace(strings.Join(pos, " "))
	if keyword == "" && *hash == "" && *albumAudioID == 0 {
		return fmt.Errorf("usage: kmd lyric search [--hash H] [--album-audio-id ID] [--duration MS] <keywords...>")
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	resp, err := c.LyricSearch(ctx, kugou.LyricSearchParams{
		Keyword:      keyword,
		Hash:         strings.TrimSpace(*hash),
		AlbumAudioID: *albumAudioID,
		Duration:     *duration,
	})
	if err != nil {
		printAPIErrorHints(err)
		return fmt.Errorf("lyric search: %w", err)
	}
	if *jsonOut {
		printJSON(os.Stdout, resp.Body)
		return nil
	}
	res := kugou.ParseLyricSearch(resp)
	fmt.Printf("Keyword: %s\n", res.Keyword)
	if res.Proposal != "" {
		fmt.Printf("Proposal: %s\n", res.Proposal)
	}
	printCandidates := func(title string, list []kugou.LyricCandidate) {
		if len(list) == 0 {
			return
		}
		fmt.Printf("%s (%d):\n", title, len(list))
		for i, cand := range list {
			fmt.Printf("%d. %s - %s\n", i+1, cand.Singer, cand.Song)
			fmt.Printf("   id: %s | accesskey: %s | duration: %s | krctype: %d | contenttype: %d | language: %s | from: %s | score: %d\n",
				cand.ID, cand.AccessKey, formatDuration(cand.Duration/1000), cand.KRCType, cand.ContentType,
				cand.Language, cand.ProductFrom, cand.Score)
		}
	}
	printCandidates("Official candidates", res.Candidates)
	printCandidates("UGC candidates", res.UGCCandidates)
	if len(res.Candidates) == 0 && len(res.UGCCandidates) == 0 {
		fmt.Println("No lyric candidates found.")
		return nil
	}
	fmt.Println("\nDownload a lyric with: kmd lyric download --id <id> --accesskey <accesskey> --out <dir>")
	return nil
}

// lyricLookup describes the metadata used to find a matching lyric candidate.
type lyricLookup struct {
	Keyword      string
	Song         string
	Singer       string
	Hash         string
	AlbumAudioID int64
	Duration     int64 // milliseconds
	ID           string
	AccessKey    string
	StrictMatch  bool
}

// resolveLyricCandidate returns a candidate either from direct credentials or
// from a lyric search using keyword/hash/album_audio_id.
func resolveLyricCandidate(ctx context.Context, c *kugou.Client, keyword, hash string, albumAudioID, duration int64, id, accessKey string) (*kugou.LyricCandidate, error) {
	return resolveLyricLookup(ctx, c, lyricLookup{
		Keyword: keyword, Hash: hash, AlbumAudioID: albumAudioID, Duration: duration, ID: id, AccessKey: accessKey,
	})
}

// resolveLyricCandidateForSong finds a lyric candidate and verifies that it
// belongs to the requested song. It retries with progressively looser search
// parameters because upstream occasionally returns zero or unrelated results
// when a hash/album_audio_id/duration combination is not indexed exactly.
func resolveLyricCandidateForSong(ctx context.Context, c *kugou.Client, q lyricLookup) (*kugou.LyricCandidate, error) {
	q.StrictMatch = strings.TrimSpace(q.Song) != ""
	if strings.TrimSpace(q.Keyword) == "" {
		switch {
		case q.Singer != "" && q.Song != "":
			q.Keyword = q.Singer + " - " + q.Song
		case q.Song != "":
			q.Keyword = q.Song
		}
	}
	return resolveLyricLookup(ctx, c, q)
}

func resolveLyricLookup(ctx context.Context, c *kugou.Client, q lyricLookup) (*kugou.LyricCandidate, error) {
	q.Keyword = strings.TrimSpace(q.Keyword)
	q.Song = strings.TrimSpace(q.Song)
	q.Singer = strings.TrimSpace(q.Singer)
	q.Hash = strings.TrimSpace(q.Hash)
	if q.ID != "" && q.AccessKey != "" {
		return &kugou.LyricCandidate{ID: q.ID, AccessKey: q.AccessKey}, nil
	}
	if q.Keyword == "" && q.Hash == "" && q.AlbumAudioID == 0 {
		return nil, errors.New("missing lyric search keywords/hash or --id/--accesskey")
	}

	type attempt struct {
		keyword      string
		hash         string
		albumAudioID int64
		duration     int64
	}
	attempts := []attempt{}
	seen := map[string]bool{}
	add := func(keyword, hash string, albumAudioID, duration int64) {
		if keyword == "" && hash == "" && albumAudioID == 0 {
			return
		}
		key := fmt.Sprintf("%s\x00%s\x00%d\x00%d", keyword, hash, albumAudioID, duration)
		if seen[key] {
			return
		}
		seen[key] = true
		attempts = append(attempts, attempt{keyword, hash, albumAudioID, duration})
	}
	if q.Hash != "" || q.AlbumAudioID != 0 {
		add(q.Keyword, q.Hash, q.AlbumAudioID, q.Duration)
		if q.Hash != "" && q.AlbumAudioID != 0 {
			add(q.Keyword, q.Hash, 0, q.Duration)
		}
		if q.AlbumAudioID != 0 {
			add(q.Keyword, "", q.AlbumAudioID, q.Duration)
		}
		if q.Keyword != "" {
			add(q.Keyword, "", 0, q.Duration)
			add(q.Keyword, "", 0, 0)
		}
	} else {
		add(q.Keyword, "", 0, q.Duration)
		if q.Keyword != "" && q.Duration != 0 {
			add(q.Keyword, "", 0, 0)
		}
	}

	sawCandidates := false
	var lastErr error
	for _, a := range attempts {
		resp, err := c.LyricSearch(ctx, kugou.LyricSearchParams{
			Keyword: a.keyword, Hash: a.hash, AlbumAudioID: a.albumAudioID, Duration: a.duration,
		})
		if err != nil {
			lastErr = err
			continue
		}
		parsed := kugou.ParseLyricSearch(resp)
		if len(parsed.Candidates)+len(parsed.UGCCandidates) > 0 {
			sawCandidates = true
		}
		var cand *kugou.LyricCandidate
		if q.StrictMatch {
			cand = pickMatchingLyricCandidate(parsed, q)
		} else {
			cand = kugou.PickLyricCandidate(parsed, q.ID)
		}
		if cand == nil {
			continue
		}
		if cand.AccessKey == "" {
			lastErr = fmt.Errorf("lyric candidate %s has no accesskey", cand.ID)
			continue
		}
		return cand, nil
	}
	if q.ID != "" && !sawCandidates && lastErr == nil {
		return nil, fmt.Errorf("lyric candidate id %s not found", q.ID)
	}
	if lastErr != nil && !sawCandidates {
		return nil, fmt.Errorf("lyric search: %w", lastErr)
	}
	if sawCandidates && q.StrictMatch {
		return nil, fmt.Errorf("no lyric candidate matched song %q (unrelated candidates ignored)", q.Song)
	}
	return nil, errors.New("no lyric candidates found")
}

func normalizeLyricMatchText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// lyricTitleCore drops bracketed version/alias suffixes such as
// "(Album Version)" or "(钢琴版)" so those still match the base song title.
func lyricTitleCore(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(', '（', '[', '【', '〔':
			depth++
			continue
		case ')', '）', ']', '】', '〕':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func lyricTitleVariants(s string) []string {
	out := []string{}
	add := func(v string) {
		v = normalizeLyricMatchText(v)
		if v == "" {
			return
		}
		for _, existing := range out {
			if existing == v {
				return
			}
		}
		out = append(out, v)
	}
	add(s)
	add(lyricTitleCore(s))
	// Include aliases/translations inside brackets, e.g. "風のとおり道 (风之通道)".
	for _, open := range []string{"(", "（", "[", "【", "〔"} {
		rest := s
		for {
			i := strings.Index(rest, open)
			if i < 0 {
				break
			}
			closeChar := map[string]string{"(": ")", "（": "）", "[": "]", "【": "】", "〔": "〕"}[open]
			j := strings.Index(rest[i+len(open):], closeChar)
			if j < 0 {
				break
			}
			inner := rest[i+len(open) : i+len(open)+j]
			if len(normalizeLyricMatchText(inner)) >= 2 {
				add(inner)
			}
			rest = rest[i+len(open)+j+len(closeChar):]
		}
	}
	return out
}

func lyricTitleMatches(expected, got string) (bool, int) {
	ev := lyricTitleVariants(expected)
	gv := lyricTitleVariants(got)
	if len(ev) == 0 || len(gv) == 0 {
		return false, 0
	}
	best := 0
	consider := func(match bool, score int) {
		if match && score > best {
			best = score
		}
	}
	for i, a := range ev {
		for j, b := range gv {
			switch {
			case i == 0 && j == 0 && a == b:
				consider(true, 60)
			case i < 2 && j < 2 && a == b:
				consider(true, 50)
			case i < 2 && j < 2 && (strings.Contains(a, b) || strings.Contains(b, a)):
				consider(true, 32)
			case a == b:
				consider(true, 45)
			case strings.Contains(a, b) || strings.Contains(b, a):
				consider(true, 28)
			}
		}
	}
	return best > 0, best
}

func lyricSingerMatches(expected, got string) (bool, int) {
	ex := normalizeLyricMatchText(expected)
	gx := normalizeLyricMatchText(got)
	if ex == "" {
		return true, 0
	}
	if gx == "" {
		return true, 0
	}
	if ex == gx {
		return true, 35
	}
	if strings.Contains(ex, gx) || strings.Contains(gx, ex) {
		return true, 28
	}
	splitSinger := func(s string) []string {
		parts := strings.FieldsFunc(s, func(r rune) bool {
			switch r {
			case '、', ',', '，', '&', '/', ';', '；', '|', '+':
				return true
			}
			return false
		})
		out := []string{}
		for _, p := range parts {
			if n := normalizeLyricMatchText(p); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	for _, a := range splitSinger(expected) {
		for _, b := range splitSinger(got) {
			if a == b {
				return true, 28
			}
			if len(a) >= 2 && len(b) >= 2 && (strings.Contains(a, b) || strings.Contains(b, a)) {
				return true, 22
			}
		}
	}
	return false, 0
}

func pickMatchingLyricCandidate(res *kugou.LyricSearchResult, q lyricLookup) *kugou.LyricCandidate {
	if res == nil {
		return nil
	}
	type scored struct {
		cand  *kugou.LyricCandidate
		score int
	}
	items := []scored{}
	consider := func(cands []kugou.LyricCandidate, official bool) {
		for i := range cands {
			c := &cands[i]
			if q.ID != "" && c.ID == q.ID {
				items = append(items, scored{c, 10000})
				continue
			}
			tok, ts := lyricTitleMatches(q.Song, c.Song)
			if q.ID == "" && !tok {
				continue
			}
			sok, ss := lyricSingerMatches(q.Singer, c.Singer)
			if q.ID == "" && q.Singer != "" && c.Singer != "" && !sok {
				continue
			}
			score := ts + ss
			if c.ID == res.Proposal {
				score += 3
			}
			if official {
				score += 2
			}
			if q.Duration > 0 && c.Duration > 0 {
				diff := q.Duration - c.Duration
				if diff < 0 {
					diff = -diff
				}
				switch {
				case diff <= 1500:
					score += 20
				case diff <= 5000:
					score += 12
				case diff <= 10000:
					score += 5
				}
			}
			items = append(items, scored{c, score})
		}
	}
	consider(res.Candidates, true)
	consider(res.UGCCandidates, false)
	if len(items) == 0 {
		return nil
	}
	best := items[0]
	for _, it := range items[1:] {
		if it.score > best.score {
			best = it
		}
	}
	return best.cand
}

// writeLyricContent saves decoded lyric text (or raw KRC when raw is true).
func writeLyricContent(lc *kugou.LyricContent, outDir, base string, raw bool) (string, bool, error) {
	if lc == nil {
		return "", false, errors.New("nil lyric content")
	}
	if outDir == "" {
		outDir = "."
	}
	base = sanitizeFileName(stripKnownLyricExt(stripKnownMediaExt(base)))
	data := lc.Text
	ext := ".lrc"
	decrypted := lc.Decrypted
	if raw && lc.Decrypted {
		data = lc.Raw
		ext = ".krc"
		decrypted = false
	}
	if len(data) == 0 {
		return "", false, errors.New("lyric content is empty")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", false, err
	}
	dst := uniqueOutputPath(outDir, base+ext)
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", false, err
	}
	_ = os.Chmod(dst, 0o644)
	return dst, decrypted, nil
}

func fetchLyricContent(ctx context.Context, c *kugou.Client, id, accessKey, format string) (*kugou.LyricContent, error) {
	resp, err := c.LyricDownload(ctx, id, accessKey, format)
	if err != nil {
		return nil, err
	}
	return kugou.ParseLyricDownload(resp, format)
}

func (a *app) cmdLyricDownload(ctx context.Context, args []string) error {
	fs := newFlagSet("lyric download")
	id := fs.String("id", "", "lyric candidate id")
	accessKey := fs.String("accesskey", "", "lyric candidate accesskey")
	hash := fs.String("hash", "", "song hash for lyric search")
	albumAudioID := fs.Int64("album-audio-id", 0, "album_audio_id for lyric search")
	audioID := fs.Int64("audio-id", 0, "alias of --album-audio-id")
	duration := fs.Int64("duration", 0, "song duration in milliseconds (optional)")
	format := fs.String("format", "krc", "lyric format to request: krc or lrc")
	outDir := fs.String("out", ".", "output directory")
	fs.StringVar(outDir, "o", ".", "alias of --out")
	name := fs.String("name", "", "output filename base (default: Singer - Song)")
	raw := fs.Bool("raw", false, "keep raw downloaded content (do not decrypt KRC; saves .krc)")
	toStdout := fs.Bool("stdout", false, "print lyric text to stdout instead of writing a file")
	jsonOut := fs.Bool("json", false, "output JSON summary")
	quiet := fs.Bool("quiet", false, "suppress progress messages")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if *albumAudioID == 0 {
		*albumAudioID = *audioID
	}
	*format = normalizeLyricFormat(*format)
	if !isValidLyricFormat(*format) {
		return fmt.Errorf("invalid --format %q (expected krc or lrc)", *format)
	}
	if *id == "" && *accessKey != "" {
		return errors.New("--accesskey requires --id (or omit both to search)")
	}
	if *toStdout && *jsonOut {
		return errors.New("--stdout and --json cannot be used together")
	}
	keyword := strings.TrimSpace(strings.Join(pos, " "))
	if *id == "" && *accessKey == "" && keyword == "" && *hash == "" && *albumAudioID == 0 {
		return fmt.Errorf("usage: kmd lyric download [flags] <keywords...>  OR  kmd lyric download --id ID --accesskey KEY [--out DIR]")
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	msgW := os.Stdout
	if *jsonOut || *quiet || *toStdout {
		msgW = os.Stderr
	}
	cand, err := resolveLyricCandidate(ctx, c, keyword, strings.TrimSpace(*hash), *albumAudioID, *duration, *id, *accessKey)
	if err != nil {
		printAPIErrorHints(err)
		return err
	}
	lc, err := fetchLyricContent(ctx, c, cand.ID, cand.AccessKey, *format)
	if err != nil {
		printAPIErrorHints(err)
		return fmt.Errorf("lyric download: %w", err)
	}
	if *toStdout {
		if *raw && lc.Decrypted {
			_, err = os.Stdout.Write(lc.Raw)
		} else {
			_, err = os.Stdout.Write(lc.Text)
		}
		return err
	}
	base := strings.TrimSpace(*name)
	if base == "" {
		base = lyricDefaultBase(cand)
	}
	dst, decrypted, err := writeLyricContent(lc, *outDir, base, *raw)
	if err != nil {
		return err
	}
	st, statErr := os.Stat(dst)
	var size int64
	if statErr == nil {
		size = st.Size()
	}
	if *jsonOut {
		out := map[string]any{
			"path":             dst,
			"size":             size,
			"requested_format": *format,
			"format":           lc.Format,
			"content_type":     lc.ContentType,
			"raw":              *raw,
			"decrypted":        decrypted,
			"candidate": map[string]any{
				"id":       cand.ID,
				"song":     cand.Song,
				"singer":   cand.Singer,
				"duration": cand.Duration,
			},
		}
		printJSON(os.Stdout, out)
		return nil
	}
	note := ""
	if lc.Decrypted && !*raw {
		note = ", KRC decrypted"
	} else if *raw && lc.Decrypted {
		note = ", kept raw encrypted KRC"
	}
	fmt.Fprintf(msgW, "Saved lyric: %s (format=%s%s, size=%s)\n", dst, strings.ToLower(lc.Format), note, formatBytes(size))
	return nil
}

// decryptKRCFileTo decrypts one KRC file and writes a uniquely named .lrc file.
func decryptKRCFileTo(src, outDir string) (string, error) {
	data, err := decrypt.DecryptKRCFile(src)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("decrypted lyric is empty")
	}
	if outDir == "" {
		outDir = filepath.Dir(src)
	}
	base := strings.TrimSpace(stripKnownLyricExt(filepath.Base(src)))
	if base == "" {
		base = "lyric"
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	dst := uniqueOutputPath(outDir, base+".lrc")
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	_ = os.Chmod(dst, 0o644)
	return dst, nil
}

func (a *app) cmdLyricDecrypt(ctx context.Context, args []string) error {
	flags := newFlagSet("lyric decrypt")
	outDir := flags.String("out", "", "output directory (default: same directory as source)")
	flags.StringVar(outDir, "o", "", "alias of --out")
	removeSource := flags.Bool("remove-source", false, "delete the encrypted .krc source file after success")
	jsonOut := flags.Bool("json", false, "output JSON summary")
	pos, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("usage: kmd lyric decrypt [--out dir] [--remove-source] <file-or-dir...>")
	}
	files := []string{}
	explicitFiles := map[string]bool{}
	failed := 0
	for _, p := range pos {
		info, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %s: %v\n", p, err)
			failed++
			continue
		}
		if info.IsDir() {
			werr := filepath.WalkDir(p, func(path string, d fs.DirEntry, werr error) error {
				if werr != nil {
					return werr
				}
				if d.IsDir() {
					return nil
				}
				if strings.EqualFold(filepath.Ext(path), ".krc") || decrypt.IsKRCFile(path) {
					files = append(files, path)
				}
				return nil
			})
			if werr != nil {
				fmt.Fprintf(os.Stderr, "error: walk %s: %v\n", p, werr)
				failed++
			}
			continue
		}
		explicitFiles[p] = true
		files = append(files, p)
	}
	items := []decryptItem{}
	okCount, failCount, skipCount := 0, failed, 0
	for _, src := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dst, derr := decryptKRCFileTo(src, *outDir)
		if derr != nil {
			if errors.Is(derr, decrypt.ErrNotKRC) {
				skipCount++
				if explicitFiles[src] {
					fmt.Fprintf(os.Stderr, "skipped (not a KRC file): %s\n", src)
				}
				items = append(items, decryptItem{Source: src, Error: "not a KRC file"})
				continue
			}
			failCount++
			fmt.Fprintf(os.Stderr, "FAILED: %s: %v\n", src, derr)
			items = append(items, decryptItem{Source: src, Error: derr.Error()})
			continue
		}
		okCount++
		if *jsonOut {
			fmt.Fprintf(os.Stderr, "OK: %s -> %s\n", src, dst)
		} else {
			fmt.Printf("OK: %s -> %s\n", src, dst)
		}
		items = append(items, decryptItem{Source: src, Output: dst})
		if *removeSource {
			if rerr := os.Remove(src); rerr != nil {
				fmt.Fprintf(os.Stderr, "warning: remove %s: %v\n", src, rerr)
			}
		}
	}
	if *jsonOut {
		printJSON(os.Stdout, map[string]any{
			"decrypted": okCount,
			"failed":    failCount,
			"skipped":   skipCount,
			"items":     items,
		})
	} else {
		fmt.Printf("Done. decrypted=%d failed=%d skipped=%d\n", okCount, failCount, skipCount)
	}
	if failCount > 0 {
		return fmt.Errorf("%d file(s) failed", failCount)
	}
	return nil
}

func resolveSongFields(name, singer, songName, hash string) (song, artist string) {
	song = strings.TrimSpace(songName)
	artist = strings.TrimSpace(singer)
	name = strings.TrimSpace(name)
	if song == "" && name != "" && !strings.EqualFold(name, strings.TrimSpace(hash)) {
		switch {
		case artist != "" && strings.HasPrefix(name, artist+" - "):
			song = strings.TrimSpace(strings.TrimPrefix(name, artist+" - "))
		default:
			if idx := strings.Index(name, " - "); idx > 0 {
				if artist == "" {
					artist = strings.TrimSpace(name[:idx])
				}
				song = strings.TrimSpace(name[idx+3:])
			} else {
				song = name
			}
		}
	}
	return song, artist
}

// attachLyricToDownload downloads lyrics for a downloaded song when --lyric is set.
func attachLyricToDownload(ctx context.Context, c *kugou.Client, meta songMeta, opts downloadOptions, base string, res *downloadResult) {
	if !opts.Lyric || res == nil {
		return
	}
	format := normalizeLyricFormat(opts.LyricFormat)
	if !isValidLyricFormat(format) {
		format = "krc"
	}
	keyword := strings.TrimSpace(meta.Name)
	if keyword == "" {
		keyword = base
	}
	songName, singer := resolveSongFields(meta.Name, meta.Singer, meta.SongName, meta.Hash)
	if songName == "" && base != "" && !strings.EqualFold(base, meta.Hash) {
		songName, singer = resolveSongFields(base, meta.Singer, meta.SongName, meta.Hash)
	}
	albumAudioID, _ := strconv.ParseInt(strings.TrimSpace(meta.AlbumAudioID), 10, 64)
	cand, err := resolveLyricCandidateForSong(ctx, c, lyricLookup{
		Keyword: keyword, Song: songName, Singer: singer,
		Hash: meta.Hash, AlbumAudioID: albumAudioID, Duration: meta.Duration,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: lyric for %s: %v\n", base, err)
		res.Note = joinNotes(res.Note, "lyric failed: "+err.Error())
		return
	}
	lc, err := fetchLyricContent(ctx, c, cand.ID, cand.AccessKey, format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: lyric download for %s: %v\n", base, err)
		res.Note = joinNotes(res.Note, "lyric failed: "+err.Error())
		return
	}
	dst, _, err := writeLyricContent(lc, opts.OutDir, base, opts.LyricRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: save lyric for %s: %v\n", base, err)
		res.Note = joinNotes(res.Note, "lyric save failed: "+err.Error())
		return
	}
	res.LyricPath = dst
	if !opts.Quiet && opts.Msg != nil {
		fmt.Fprintf(opts.Msg, "  lyric: %s\n", dst)
	}
}

func joinNotes(old, add string) string {
	if old == "" {
		return add
	}
	return old + "; " + add
}

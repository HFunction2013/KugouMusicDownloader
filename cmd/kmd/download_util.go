package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/decrypt"
	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

var qualityOrderAsc = []string{"128", "320", "flac", "high", "super", "viper_clear", "viper_tape", "viper_atmos", "multitrack"}

type songMeta struct {
	Hash         string
	AlbumID      string
	AlbumAudioID string
	Name         string // base filename, e.g. "BEYOND - 海阔天空"
	SongName     string // song title without singer/version suffix, used for lyric matching
	Singer       string
	Duration     int64 // milliseconds
}

type downloadOptions struct {
	Quality     string
	OutDir      string
	Name        string
	KggDB       string
	KeepKGM     bool
	Overwrite   bool
	FreePart    bool
	Strict      bool
	JSONOut     bool
	Quiet       bool
	Msg         io.Writer
	Lyric       bool
	LyricFormat string
	LyricRaw    bool
}

type downloadResult struct {
	Path             string `json:"path"`
	Quality          string `json:"quality,omitempty"`
	BitRate          int64  `json:"bitrate,omitempty"`
	Size             int64  `json:"size"`
	Source           string `json:"source,omitempty"`
	RequestedQuality string `json:"requested_quality,omitempty"`
	Fallback         bool   `json:"fallback,omitempty"`
	Skipped          bool   `json:"skipped,omitempty"`
	DecryptedFrom    string `json:"decrypted_from,omitempty"`
	LyricPath        string `json:"lyric_path,omitempty"`
	Note             string `json:"note,omitempty"`
}

func normalizeQuality(q string) string {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return "auto"
	}
	switch q {
	case "standard", "std":
		return "128"
	case "hq":
		return "320"
	case "sq", "lossless":
		return "flac"
	}
	return q
}

func isValidQuality(q string) bool {
	if q == "auto" {
		return true
	}
	for _, v := range qualityOrderAsc {
		if v == q {
			return true
		}
	}
	return false
}

func qualityRank(q string) int {
	for i, v := range qualityOrderAsc {
		if v == q {
			return i
		}
	}
	return len(qualityOrderAsc)
}

func sortQualitiesDesc(qs []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, q := range qs {
		if q != "" && !seen[q] {
			seen[q] = true
			out = append(out, q)
		}
	}
	// insertion sort by rank desc (tiny list)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && qualityRank(out[j]) > qualityRank(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func accountHasVip(c *kugou.Client) bool {
	return c.Session.LoggedIn() && (c.Session.VipType > 0 || c.Session.VipToken != "")
}

// autoCandidates picks download quality candidates (best first) given a
// privilege-lite result and the account VIP state.
func autoCandidates(c *kugou.Client, info *kugou.PrivilegeInfo) []string {
	vip := accountHasVip(c)
	if info == nil {
		if vip {
			return []string{"flac", "320", "128"}
		}
		return []string{"320", "128"}
	}
	type cand struct {
		q     string
		level int64
	}
	allowed := []cand{}
	for _, qv := range info.Qualities {
		if !qv.Exists {
			continue
		}
		ok := qv.Obtainable
		if !ok && vip && qv.NeedVip && qv.RequireVipType == "concept" {
			ok = true
		}
		if ok {
			allowed = append(allowed, cand{q: qv.Quality, level: qv.Level})
		}
	}
	if len(allowed) == 0 {
		return []string{"128"}
	}
	// sort ascending by level then rank, take highest at the end
	for i := 1; i < len(allowed); i++ {
		for j := i; j > 0; j-- {
			a, b := allowed[j-1], allowed[j]
			if a.level > b.level || (a.level == b.level && qualityRank(a.q) > qualityRank(b.q)) {
				allowed[j-1], allowed[j] = b, a
			}
		}
	}
	best := allowed[len(allowed)-1]
	bestRank := qualityRank(best.q)
	out := []string{best.q}
	// add fallback qualities at or below best rank that exist or are universal
	existsSet := map[string]bool{"128": true, "320": true}
	for _, qv := range info.Qualities {
		if qv.Exists {
			existsSet[qv.Quality] = true
		}
	}
	below := []string{}
	for _, q := range qualityOrderAsc {
		if qualityRank(q) < bestRank && existsSet[q] {
			below = append(below, q)
		}
	}
	out = append(out, sortQualitiesDesc(below)...)
	if !contains(out, "128") {
		out = append(out, "128")
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func buildCandidates(c *kugou.Client, requested string, info *kugou.PrivilegeInfo, strict bool) []string {
	requested = normalizeQuality(requested)
	auto := autoCandidates(c, info)
	if requested == "auto" {
		return auto
	}
	if strict {
		return []string{requested}
	}
	cands := []string{requested}
	cands = append(cands, auto...)
	if !contains(cands, "320") {
		cands = append(cands, "320")
	}
	if !contains(cands, "128") {
		cands = append(cands, "128")
	}
	// dedupe preserving order
	return sortByInsertionKeepOrder(cands)
}

func sortByInsertionKeepOrder(qs []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, q := range qs {
		if q != "" && !seen[q] {
			seen[q] = true
			out = append(out, q)
		}
	}
	return out
}

func fetchSongURL(ctx context.Context, c *kugou.Client, meta songMeta, quality string, freePart bool) (*kugou.SongURLResult, string, error) {
	var errs []string
	if c.Session.LoggedIn() {
		res, err := c.SongURLAuthMerge(ctx, meta.Hash, meta.AlbumID, meta.AlbumAudioID, quality)
		if err == nil {
			return res, "auth", nil
		}
		errs = append(errs, "auth: "+err.Error())
	}
	resp, err := c.SongURL(ctx, meta.Hash, meta.AlbumID, meta.AlbumAudioID, quality, freePart)
	if err != nil {
		errs = append(errs, "v5: "+err.Error())
		return nil, "", fmt.Errorf("quality %s: %s", quality, strings.Join(errs, "; "))
	}
	res, err := kugou.ExtractSongURL(resp)
	if err != nil {
		errs = append(errs, "v5: "+err.Error())
		return nil, "", fmt.Errorf("quality %s: %s", quality, strings.Join(errs, "; "))
	}
	return res, "v5", nil
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 || u == "TB" {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func sanitizeFileName(name string) string {
	name = strings.TrimSpace(name)
	var sb strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			sb.WriteRune('_')
		case r < 0x20 || r == 0x7f:
			sb.WriteRune('_')
		default:
			sb.WriteRune(r)
		}
	}
	out := strings.Trim(sb.String(), " .")
	if out == "" {
		out = "download"
	}
	// limit to 120 runes
	runes := []rune(out)
	if len(runes) > 120 {
		out = string(runes[:120])
	}
	upper := strings.ToUpper(out)
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		out = "_" + out
	}
	return out
}

var mediaExts = map[string]bool{
	".mp3": true, ".flac": true, ".ogg": true, ".m4a": true, ".wav": true, ".aac": true, ".ape": true, ".mp4": true, ".mkv": true, ".kgm": true,
}

func extFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(u.Path))
	if ext == ".kgm" || ext == ".kgma" || ext == ".vpr" {
		return ext
	}
	if mediaExts[ext] {
		return ext
	}
	return ""
}

func extFromContentType(ct string) string {
	ct = strings.ToLower(ct)
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch ct {
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return ".m4a"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "video/mp4":
		return ".mp4"
	case "video/x-matroska":
		return ".mkv"
	}
	return ""
}

func stripKnownMediaExt(name string) string {
	lower := strings.ToLower(name)
	for ext := range mediaExts {
		if strings.HasSuffix(lower, ext) {
			return name[:len(name)-len(ext)]
		}
	}
	return name
}

func findExistingDownload(outDir, base string) string {
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return ""
	}
	lowerBase := strings.ToLower(base)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := strings.ToLower(e.Name())
		if !strings.HasPrefix(n, lowerBase+".") {
			continue
		}
		ext := filepath.Ext(n)
		if mediaExts[ext] || ext == ".part" {
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				return filepath.Join(outDir, e.Name())
			}
		}
	}
	return ""
}

func uniqueOutputPath(dir, name string) string {
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
	}
}

var downloadHTTPClient = &http.Client{
	Timeout: 0,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 45 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	},
}

func downloadURLToFile(ctx context.Context, rawURL, outDir, base string, preferredExt string, msgW io.Writer, quiet bool) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", kugou.DefaultUserAgent)
	req.Header.Set("Referer", "https://www.kugou.com/")
	resp, err := downloadHTTPClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	ext := ""
	if preferredExt != "" {
		pe := strings.ToLower(preferredExt)
		if !strings.HasPrefix(pe, ".") {
			pe = "." + pe
		}
		if mediaExts[pe] {
			ext = pe
		}
	}
	if ext == "" {
		ext = extFromURL(rawURL)
	}
	if ext == "" {
		ext = extFromContentType(resp.Header.Get("Content-Type"))
	}
	if ext == "" {
		ext = ".mp3"
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", 0, err
	}
	size := resp.ContentLength
	if !quiet {
		if size > 0 {
			fmt.Fprintf(msgW, "Downloading %s (%s)...\n", base+ext, formatBytes(size))
		} else {
			fmt.Fprintf(msgW, "Downloading %s...\n", base+ext)
		}
	}

	tmp, err := os.CreateTemp(outDir, ".kmd-download-*.part")
	if err != nil {
		return "", 0, err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}

	isTTY := false
	if st, err := os.Stderr.Stat(); err == nil {
		isTTY = (st.Mode() & os.ModeCharDevice) != 0
	}
	start := time.Now()
	last := time.Time{}
	var written int64
	buf := make([]byte, 128*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				cleanup()
				return "", 0, werr
			}
			written += int64(n)
			if !quiet && isTTY {
				now := time.Now()
				if now.Sub(last) > 200*time.Millisecond {
					last = now
					elapsed := now.Sub(start).Seconds()
					speed := float64(written) / elapsed
					if size > 0 {
						fmt.Fprintf(os.Stderr, "\r  %5.1f%%  %s / %s  %s/s", float64(written)/float64(size)*100, formatBytes(written), formatBytes(size), formatBytes(int64(speed)))
					} else {
						fmt.Fprintf(os.Stderr, "\r  %s  %s/s", formatBytes(written), formatBytes(int64(speed)))
					}
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			return "", 0, rerr
		}
	}
	if !quiet && isTTY {
		fmt.Fprintf(os.Stderr, "\r  %5.1f%%  %s  done                    \n", 100.0, formatBytes(written))
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", 0, err
	}
	finalPath := uniqueOutputPath(outDir, base+ext)
	if err := os.Rename(tmpName, finalPath); err != nil {
		os.Remove(tmpName)
		return "", 0, err
	}
	_ = os.Chmod(finalPath, 0o644)
	return finalPath, written, nil
}

func downloadOne(ctx context.Context, c *kugou.Client, meta songMeta, opts downloadOptions, info *kugou.PrivilegeInfo) (*downloadResult, error) {
	if meta.Hash == "" {
		return nil, errors.New("missing song hash")
	}
	if opts.OutDir == "" {
		opts.OutDir = "."
	}
	if opts.Msg == nil {
		opts.Msg = os.Stdout
	}
	candidates := buildCandidates(c, opts.Quality, info, opts.Strict)

	base := strings.TrimSpace(opts.Name)
	if base == "" {
		base = meta.Name
	}
	if base == "" {
		base = meta.Hash
	}
	base = sanitizeFileName(stripKnownMediaExt(base))
	if existing := findExistingDownload(opts.OutDir, base); existing != "" && !opts.Overwrite {
		out := &downloadResult{Path: existing, Skipped: true, Quality: "existing", Note: "file already exists"}
		attachLyricToDownload(ctx, c, meta, opts, base, out)
		return out, nil
	}

	var errs []string
	for i, q := range candidates {
		res, source, err := fetchSongURL(ctx, c, meta, q, opts.FreePart)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if res.SuspectedTrial && q != "128" {
			errs = append(errs, fmt.Sprintf("quality %s: returned a short trial snippet (%d bytes)", q, res.FileSize))
			continue
		}
		urls := append([]string{res.URL}, res.BackupURLs...)
		var (
			finalPath string
			written   int64
			dlErr     error
		)
		for _, u := range urls {
			finalPath, written, dlErr = downloadURLToFile(ctx, u, opts.OutDir, base, res.ExtName, opts.Msg, opts.Quiet)
			if dlErr == nil {
				break
			}
			errs = append(errs, fmt.Sprintf("quality %s download: %v", q, dlErr))
		}
		if dlErr != nil {
			continue
		}
		out := &downloadResult{
			Path:             finalPath,
			Quality:          q,
			BitRate:          res.BitRate,
			Size:             written,
			Source:           source,
			RequestedQuality: normalizeQuality(opts.Quality),
			Fallback:         i > 0,
		}
		if res.Quality != "" && res.Quality != q {
			out.Note = fmt.Sprintf("server returned quality %s", res.Quality)
		}
		if res.NeedsPurchase {
			if out.Note != "" {
				out.Note += "; "
			}
			out.Note += "server flagged fail_process buy/pkg"
		}
		if decrypt.IsKGMFile(finalPath) {
			if !opts.Quiet && opts.Msg != nil {
				fmt.Fprintf(opts.Msg, "Detected KGM encryption, decrypting with unlock-music...\n")
			}
			decPath, derr := decrypt.DecryptKGM(finalPath, opts.OutDir, opts.KggDB)
			if derr != nil {
				if out.Note != "" {
					out.Note += "; "
				}
				out.Note += "KGM decrypt failed: " + derr.Error()
				fmt.Fprintf(os.Stderr, "warning: KGM decrypt failed: %v (encrypted file kept at %s)\n", derr, finalPath)
			} else {
				out.DecryptedFrom = finalPath
				if !opts.KeepKGM {
					_ = os.Remove(finalPath)
				}
				if st, err := os.Stat(decPath); err == nil {
					out.Path = decPath
					out.Size = st.Size()
				} else {
					out.Path = decPath
				}
				if out.DecryptedFrom != "" {
					out.DecryptedFrom = filepath.Clean(out.DecryptedFrom)
				}
			}
		}
		attachLyricToDownload(ctx, c, meta, opts, base, out)
		return out, nil
	}
	if len(errs) == 0 {
		return nil, fmt.Errorf("no quality candidates available")
	}
	joined := strings.Join(errs, "; ")
	if strings.Contains(joined, "20028") {
		joined += " [Kugou anti-bot verification required]"
	}
	return nil, fmt.Errorf("download failed: %s", joined)
}

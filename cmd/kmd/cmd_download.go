package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (a *app) cmdDownload(ctx context.Context, args []string) error {
	fs := newFlagSet("download")
	quality := fs.String("quality", "", "quality: auto, 128, 320, flac, high, super, viper_clear, viper_tape, viper_atmos, multitrack (default: settings.ini quality, initially auto)")
	albumID := fs.String("album-id", "", "album id")
	albumAudioID := fs.String("album-audio-id", "", "album_audio_id (MixSongID)")
	audioID := fs.String("audio-id", "", "alias of --album-audio-id")
	name := fs.String("name", "", "output filename base, e.g. \"Singer - Song\"")
	outDir := fs.String("out", ".", "output directory")
	fs.StringVar(outDir, "o", ".", "alias of --out")
	keepKGM := fs.Bool("keep-kgm", false, "keep encrypted .kgm file after decryption")
	overwrite := fs.Bool("overwrite", false, "overwrite existing file instead of skipping")
	freePart := fs.Bool("free-part", false, "set IsFreePart=1")
	strict := fs.Bool("strict", false, "do not fall back to other qualities")
	jsonOut := fs.Bool("json", false, "output JSON result")
	quiet := fs.Bool("quiet", false, "suppress download messages")
	lyric := fs.Bool("lyric", false, "also download and decrypt lyrics alongside the song")
	lyricFormat := fs.String("lyric-format", "lrc", "lyric format to request: lrc (standard) or krc (decrypted KRC text)")
	lyricRaw := fs.Bool("lyric-raw", false, "with --lyric: keep raw KRC instead of decrypting to LRC")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return fmt.Errorf("usage: kmd download [flags] <hash>")
	}
	qualityValue := strings.TrimSpace(*quality)
	if qualityValue == "" {
		qualityValue = loadSettingsForConfig(a.opts.ConfigPath).Quality
	}
	q := normalizeQuality(qualityValue)
	if !isValidQuality(q) {
		return fmt.Errorf("invalid --quality %q", *quality)
	}
	*lyricFormat = normalizeLyricFormat(*lyricFormat)
	if !isValidLyricFormat(*lyricFormat) {
		return fmt.Errorf("invalid --lyric-format %q (expected krc or lrc)", *lyricFormat)
	}
	hash := strings.ToLower(strings.TrimSpace(pos[0]))
	if hash == "" {
		return fmt.Errorf("empty hash")
	}
	if *albumAudioID == "" {
		*albumAudioID = *audioID
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	maybeAutoClaimVip(ctx, c)
	msgW := os.Stdout
	if *jsonOut {
		msgW = os.Stderr
	}
	if *quiet && !*jsonOut {
		msgW = os.Stderr
	}

	// Query privilege-lite for metadata and quality selection.
	var info *kugou.PrivilegeInfo
	if q == "auto" || *albumID == "" || *albumAudioID == "" || *name == "" {
		infos, _, perr := c.PrivilegeLite(ctx, []string{hash}, []string{*albumID}, "")
		if perr != nil {
			fmt.Fprintln(os.Stderr, "warning: privilege lite failed:", perr)
			printAPIErrorHints(perr)
		} else if len(infos) > 0 {
			info = &infos[0]
		}
	}
	meta := songMeta{Hash: hash, AlbumID: strings.TrimSpace(*albumID), AlbumAudioID: strings.TrimSpace(*albumAudioID), Name: strings.TrimSpace(*name)}
	if info != nil {
		if meta.AlbumID == "" {
			meta.AlbumID = info.AlbumID
		}
		if meta.AlbumAudioID == "" {
			meta.AlbumAudioID = info.AlbumAudioID
		}
		if meta.SongName == "" {
			meta.SongName = info.Name
		}
		if meta.Singer == "" {
			meta.Singer = info.SingerName
		}
		if meta.Name == "" {
			if info.Name != "" {
				meta.Name = info.Name
			} else if info.SingerName != "" {
				meta.Name = info.SingerName
			}
		}
	}
	opts := downloadOptions{
		Quality: q, OutDir: *outDir, Name: *name, KggDB: a.opts.KggDB,
		KeepKGM: *keepKGM, Overwrite: *overwrite, FreePart: *freePart, Strict: *strict,
		JSONOut: *jsonOut, Quiet: *quiet, Msg: msgW,
		Lyric: *lyric, LyricFormat: *lyricFormat, LyricRaw: *lyricRaw,
	}
	res, err := downloadOne(ctx, c, meta, opts, info)
	if err != nil {
		printAPIErrorHints(err)
		return err
	}
	if *jsonOut {
		printJSON(os.Stdout, res)
		return nil
	}
	if res.Skipped {
		fmt.Fprintf(msgW, "Already exists: %s\n", res.Path)
		return nil
	}
	if res.Note != "" {
		fmt.Fprintf(msgW, "Note: %s\n", res.Note)
	}
	fmt.Fprintf(msgW, "Saved: %s (quality=%s, size=%s)\n", res.Path, res.Quality, formatBytes(res.Size))
	return nil
}

var collectionIDRe = regexp.MustCompile(`collection_\d+_\d+_\d+(?:_\d+)?`)

func extractPlaylistID(input string) string {
	input = strings.TrimSpace(input)
	if m := collectionIDRe.FindString(input); m != "" {
		return m
	}
	return input
}

func (a *app) cmdDownloadPlaylist(ctx context.Context, args []string) error {
	fs := newFlagSet("download-playlist")
	quality := fs.String("quality", "", "quality: auto, 128, 320, flac, high, super, viper_clear, viper_tape, viper_atmos, multitrack (default: settings.ini quality, initially auto)")
	outRoot := fs.String("out", ".", "output root directory")
	fs.StringVar(outRoot, "o", ".", "alias of --out")
	pageSize := fs.Int("page-size", 100, "tracks fetched per request")
	start := fs.Int("start", 1, "first track index (1-based)")
	end := fs.Int("end", 0, "last track index (0 = all)")
	limit := fs.Int("limit", 0, "max tracks to process (0 = all)")
	listOnly := fs.Bool("list", false, "list tracks without downloading")
	flat := fs.Bool("flat", false, "do not create a subdirectory named after the playlist")
	overwrite := fs.Bool("overwrite", false, "overwrite existing files")
	keepKGM := fs.Bool("keep-kgm", false, "keep encrypted .kgm files after decryption")
	strict := fs.Bool("strict", false, "do not fall back to other qualities")
	jsonOut := fs.Bool("json", false, "output JSON summary")
	m3u := fs.Bool("m3u", false, "also write a player-compatible .m3u8 playlist file")
	threadsFlag := fs.Int("threads", 0, "parallel download workers (0 = use settings.ini, default 4)")
	lyric := fs.Bool("lyric", false, "also download and decrypt lyrics for each song")
	lyricFormat := fs.String("lyric-format", "lrc", "lyric format to request: lrc (standard) or krc (decrypted KRC text)")
	lyricRaw := fs.Bool("lyric-raw", false, "with --lyric: keep raw KRC instead of decrypting to LRC")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return fmt.Errorf("usage: kmd download-playlist [flags] <global_collection_id|share_text>")
	}
	id := resolvePlaylistID(ctx, pos[0])
	if id == "" {
		return fmt.Errorf("could not resolve playlist id from %q", pos[0])
	}
	if *threadsFlag < 0 || (*threadsFlag > 0 && *threadsFlag < minDownloadThreads) || *threadsFlag > maxDownloadThreads {
		return fmt.Errorf("invalid --threads %d (expected %d-%d)", *threadsFlag, minDownloadThreads, maxDownloadThreads)
	}
	qualityValue := strings.TrimSpace(*quality)
	if qualityValue == "" {
		qualityValue = loadSettingsForConfig(a.opts.ConfigPath).Quality
	}
	q := normalizeQuality(qualityValue)
	if !isValidQuality(q) {
		return fmt.Errorf("invalid --quality %q", *quality)
	}
	*lyricFormat = normalizeLyricFormat(*lyricFormat)
	if !isValidLyricFormat(*lyricFormat) {
		return fmt.Errorf("invalid --lyric-format %q (expected krc or lrc)", *lyricFormat)
	}
	if *pageSize <= 0 || *pageSize > 300 {
		*pageSize = 100
	}
	if *start < 1 {
		*start = 1
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	maybeAutoClaimVip(ctx, c)
	msgW := os.Stdout
	if *jsonOut {
		msgW = os.Stderr
	}

	var pinfo *kugou.PlaylistInfo
	if resp, derr := c.PlaylistDetail(ctx, []string{id}); derr == nil {
		pinfo = kugou.ParsePlaylistDetail(resp)
	} else {
		printAPIErrorHints(derr)
		fmt.Fprintf(os.Stderr, "warning: playlist detail failed: %v\n", derr)
	}
	playlistName := id
	if pinfo != nil && pinfo.Name != "" {
		playlistName = pinfo.Name
	}
	outDir := *outRoot
	if !*flat {
		outDir = filepath.Join(*outRoot, sanitizeFileName(playlistName))
	}
	fmt.Fprintf(msgW, "Playlist: %s\n  id: %s\n", playlistName, id)
	if pinfo != nil {
		fmt.Fprintf(msgW, "  creator: %s | count: %d | plays: %d\n", pinfo.Creator, pinfo.Count, pinfo.PlayCount)
	}

	var all []kugou.PlaylistTrack
	page := 1
	processedRaw := 0
	for {
		resp, err := c.PlaylistTracks(ctx, id, page, *pageSize)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("fetch playlist tracks page %d: %w", page, err)
		}
		pt := kugou.ParsePlaylistTracks(resp)
		rawSongs := kugou.AsSlice(pt.Raw["songs"])
		if len(rawSongs) == 0 {
			break
		}
		processedRaw += len(rawSongs)
		all = append(all, pt.Tracks...)
		if pt.Total > 0 && int64(processedRaw) >= pt.Total {
			break
		}
		if len(rawSongs) < *pageSize {
			break
		}
		page++
		if page > 500 {
			break
		}
	}

	// apply range and limit on valid tracks
	selected := []kugou.PlaylistTrack{}
	for i, t := range all {
		idx := i + 1
		if idx < *start {
			continue
		}
		if *end > 0 && idx > *end {
			break
		}
		if *limit > 0 && len(selected) >= *limit {
			break
		}
		selected = append(selected, t)
	}
	if len(selected) == 0 {
		fmt.Fprintln(msgW, "No tracks selected.")
		if *jsonOut {
			printJSON(os.Stdout, map[string]any{"playlist": playlistName, "id": id, "tracks": []any{}})
		}
		return nil
	}
	if *listOnly {
		if *jsonOut {
			out := []map[string]any{}
			for i, t := range selected {
				out = append(out, map[string]any{
					"index": *start + i, "name": t.Name, "singer": t.Singer, "song": t.SongName,
					"hash": t.Hash, "album_id": t.AlbumID, "album_audio_id": t.AudioID, "mv_hash": t.MVHash,
				})
			}
			printJSON(os.Stdout, map[string]any{"playlist": playlistName, "id": id, "tracks": out})
			return nil
		}
		for i, t := range selected {
			fmt.Printf("%d. %s", *start+i, t.Name)
			if t.MVHash != "" {
				fmt.Printf(" [MV]")
			}
			fmt.Printf("\n   hash: %s | album_id: %s | album_audio_id: %s\n", t.Hash, t.AlbumID, t.AudioID)
		}
		return nil
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	// Batch privilege queries (10 songs per request).
	privMap := map[string]*kugou.PrivilegeInfo{}
	for i := 0; i < len(selected); i += 10 {
		j := i + 10
		if j > len(selected) {
			j = len(selected)
		}
		hashes := []string{}
		albums := []string{}
		for _, t := range selected[i:j] {
			hashes = append(hashes, t.Hash)
			albums = append(albums, t.AlbumID)
		}
		infos, _, perr := c.PrivilegeLite(ctx, hashes, []string{strings.Join(albums, ",")}, "")
		if perr != nil {
			fmt.Fprintf(os.Stderr, "warning: privilege lite batch failed: %v\n", perr)
			continue
		}
		for idx := range infos {
			inf := infos[idx]
			privMap[inf.Hash] = &inf
		}
	}

	type trackFailure struct {
		Track string `json:"track"`
		Hash  string `json:"hash"`
		Error string `json:"error"`
	}
	type trackSkip struct {
		Track string `json:"track"`
		Path  string `json:"path"`
	}
	threads := *threadsFlag
	if threads == 0 {
		threads = loadSettingsForConfig(a.opts.ConfigPath).Threads
	}
	if threads < minDownloadThreads || threads > maxDownloadThreads {
		threads = defaultDownloadThreads
	}
	if threads > len(selected) {
		threads = len(selected)
	}
	outWriter := &lockedWriter{w: msgW}
	fmt.Fprintf(outWriter, "Downloading with %d thread(s)\n", threads)

	results := []*downloadResult{}
	failures := []trackFailure{}
	skipped := []trackSkip{}
	m3uEntries := []m3uEntry{}
	failed := 0

	type trackOutcome struct {
		track       kugou.PlaylistTrack
		displayName string
		res         *downloadResult
		err         error
	}
	outcomes := make([]trackOutcome, len(selected))
	var nextIndex atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < threads; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(nextIndex.Add(1)) - 1
				if i >= len(selected) {
					return
				}
				t := selected[i]
				displayName := t.Name
				if displayName == "" {
					displayName = t.SongName
				}
				if displayName == "" && t.Singer != "" && t.SongName != "" {
					displayName = t.Singer + " - " + t.SongName
				}
				if displayName == "" {
					displayName = t.Hash
				}
				outcomes[i].track = t
				outcomes[i].displayName = displayName
				if ctx.Err() != nil {
					outcomes[i].err = ctx.Err()
					continue
				}
				fmt.Fprintf(outWriter, "[%d/%d] %s\n", i+1, len(selected), displayName)
				meta := songMeta{
					Hash: t.Hash, AlbumID: t.AlbumID, AlbumAudioID: t.AudioID, Name: displayName,
					SongName: t.SongName, Singer: t.Singer, Duration: t.Duration,
				}
				opts := downloadOptions{
					Quality: q, OutDir: outDir, KggDB: a.opts.KggDB,
					KeepKGM: *keepKGM, Overwrite: *overwrite, Strict: *strict,
					JSONOut: *jsonOut, Msg: outWriter,
					Lyric: *lyric, LyricFormat: *lyricFormat, LyricRaw: *lyricRaw,
				}
				res, derr := downloadOne(ctx, c, meta, opts, privMap[t.Hash])
				outcomes[i].res = res
				outcomes[i].err = derr
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Collect outcomes in playlist order so summaries and M3U8 entries are stable.
	for i := range outcomes {
		o := &outcomes[i]
		displayName := o.displayName
		t := o.track
		if o.err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "  failed [%s]: %v\n", displayName, o.err)
			failures = append(failures, trackFailure{Track: displayName, Hash: t.Hash, Error: o.err.Error()})
			continue
		}
		res := o.res
		if res == nil {
			failed++
			failures = append(failures, trackFailure{Track: displayName, Hash: t.Hash, Error: "empty download result"})
			continue
		}
		if res.Skipped {
			fmt.Fprintf(outWriter, "  already exists: %s\n", res.Path)
			skipped = append(skipped, trackSkip{Track: displayName, Path: res.Path})
			m3uEntries = append(m3uEntries, m3uEntry{Path: res.Path, Title: displayName, Duration: normalizeTrackDurationSeconds(t.Duration)})
			continue
		}
		results = append(results, res)
		m3uEntries = append(m3uEntries, m3uEntry{Path: res.Path, Title: displayName, Duration: normalizeTrackDurationSeconds(t.Duration)})
		if res.Fallback && res.RequestedQuality != "" && res.RequestedQuality != "auto" && res.Quality != res.RequestedQuality {
			fmt.Fprintf(outWriter, "  saved (fallback): %s\n", res.Path)
		} else {
			fmt.Fprintf(outWriter, "  saved: %s\n", res.Path)
		}
	}
	m3uPath := ""
	if *m3u && len(m3uEntries) > 0 {
		m3uPath = filepath.Join(outDir, sanitizeFileName(playlistName)+".m3u8")
		if err := writeM3U8File(m3uPath, playlistName, m3uEntries); err != nil {
			fmt.Fprintf(os.Stderr, "warning: write playlist file failed: %v\n", err)
			m3uPath = ""
		} else {
			fmt.Fprintf(msgW, "Playlist file: %s\n", m3uPath)
		}
	}
	summary := map[string]any{
		"downloaded": len(results),
		"skipped":    len(skipped),
		"failed":     failed,
	}
	fmt.Fprintf(msgW, "Done. downloaded=%d skipped=%d failed=%d -> %s\n", len(results), len(skipped), failed, outDir)
	if *jsonOut {
		out := map[string]any{
			"playlist": map[string]any{"name": playlistName, "id": id},
			"out_dir":  outDir,
			"results":  results,
			"skipped":  skipped,
			"failures": failures,
			"summary":  summary,
		}
		if m3uPath != "" {
			out["playlist_file"] = m3uPath
		}
		printJSON(os.Stdout, out)
	}
	if failed > 0 {
		return fmt.Errorf("%d track(s) failed", failed)
	}
	return nil
}

func (a *app) cmdDownloadMV(ctx context.Context, args []string) error {
	fs := newFlagSet("download-mv")
	song := fs.String("song", "", "resolve MV for this album_audio_id (MixSongID)")
	index := fs.Int("index", -1, "with --song: pick the Nth MV item instead of the best match")
	resolution := fs.String("resolution", "", "preferred resolution name, e.g. 1080p, 720p, 480p")
	name := fs.String("name", "", "output filename base")
	outDir := fs.String("out", ".", "output directory")
	fs.StringVar(outDir, "o", ".", "alias of --out")
	jsonOut := fs.Bool("json", false, "output JSON result")
	quiet := fs.Bool("quiet", false, "suppress messages")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	maybeAutoClaimVip(ctx, c)
	msgW := os.Stdout
	if *jsonOut {
		msgW = os.Stderr
	}
	if *quiet && !*jsonOut {
		msgW = os.Stderr
	}

	var (
		hash          string
		defaultName   string
		resName       string
		videoID       string
		selectedLabel string
	)
	if *song != "" {
		resp, err := c.AudioMV(ctx, strings.TrimSpace(*song), "")
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("audio mv: %w", err)
		}
		items := kugou.ParseAudioMVItems(resp)
		if len(items) == 0 {
			return fmt.Errorf("no MV found for album_audio_id %s", *song)
		}
		var item *kugou.AudioMVItem
		if *index >= 0 {
			if *index >= len(items) {
				return fmt.Errorf("--index %d out of range (found %d MVs)", *index, len(items))
			}
			item = &items[*index]
		} else {
			item = kugou.BestAudioMV(items)
			if item == nil {
				return fmt.Errorf("no MP4 MV available for album_audio_id %s", *song)
			}
		}
		if !item.HaveMP4 {
			return fmt.Errorf("MV video_id=%s has no MP4 stream", item.VideoID)
		}
		videoID = item.VideoID
		dResp, err := c.VideoDetail(ctx, item.VideoID)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("video detail: %w", err)
		}
		detail := kugou.ParseVideoDetail(dResp)
		if detail == nil {
			return fmt.Errorf("empty video detail for video_id %s", item.VideoID)
		}
		resolutions := detail.BestMVResolutions()
		if len(resolutions) == 0 {
			return fmt.Errorf("no downloadable MV resolution for video_id %s", item.VideoID)
		}
		var chosen *kugou.MVResolution
		if *resolution == "" {
			chosen = &resolutions[0]
		} else {
			for i := range resolutions {
				if strings.EqualFold(resolutions[i].Name, *resolution) || strings.EqualFold(resolutions[i].Hash, *resolution) {
					chosen = &resolutions[i]
					break
				}
			}
			if chosen == nil {
				names := []string{}
				for _, r := range resolutions {
					names = append(names, r.Name)
				}
				return fmt.Errorf("resolution %q not available (choices: %s)", *resolution, strings.Join(names, ", "))
			}
		}
		hash = chosen.Hash
		resName = chosen.Name
		defaultName = ""
		if item.Singer != "" && item.Name != "" {
			defaultName = item.Singer + " - " + item.Name
		} else if detail.Singer != "" && detail.Name != "" {
			defaultName = detail.Singer + " - " + detail.Name
		} else if item.Name != "" {
			defaultName = item.Name
		} else {
			defaultName = "mv-" + item.VideoID
		}
		selectedLabel = fmt.Sprintf("%s (video_id=%s, resolution=%s, hash=%s)", defaultName, item.VideoID, resName, hash)
		if !*quiet && !*jsonOut {
			fmt.Fprintf(msgW, "Selected MV: %s\n", selectedLabel)
		}
	} else {
		if len(pos) < 1 {
			return fmt.Errorf("usage: kmd download-mv [flags] <mv_hash>  OR  kmd download-mv --song <album_audio_id> [--resolution 720p]")
		}
		hash = strings.TrimSpace(pos[0])
		defaultName = hash
	}

	resp, err := c.VideoURL(ctx, hash)
	if err != nil {
		printAPIErrorHints(err)
		return fmt.Errorf("video url: %w", err)
	}
	vu, err := kugou.ExtractVideoURL(resp, hash)
	if err != nil {
		return err
	}
	base := *name
	if base == "" {
		base = defaultName
	}
	base = sanitizeFileName(stripKnownMediaExt(base))
	urls := append([]string{vu.URL}, vu.BackupURLs...)
	var (
		finalPath string
		written   int64
		lastErr   error
	)
	for _, u := range urls {
		finalPath, written, lastErr = downloadURLToFile(ctx, u, *outDir, base, ".mp4", msgW, *quiet && !*jsonOut)
		if lastErr == nil {
			break
		}
	}
	if lastErr != nil {
		return fmt.Errorf("MV download failed: %w", lastErr)
	}
	out := map[string]any{
		"path": finalPath,
		"size": written,
		"hash": hash,
	}
	if videoID != "" {
		out["video_id"] = videoID
	}
	if resName != "" {
		out["resolution"] = resName
	}
	if *jsonOut {
		printJSON(os.Stdout, out)
		return nil
	}
	fmt.Fprintf(msgW, "Saved: %s (%s)\n", finalPath, formatBytes(written))
	return nil
}

var _ = flag.ErrHelp

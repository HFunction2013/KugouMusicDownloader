package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

type guiPlaylistDownloadRequest struct {
	PlaylistID           string `json:"playlist_id"`
	PlaylistName         string `json:"playlist_name"`
	Quality              string `json:"quality"`
	Lyric                *bool  `json:"lyric"`
	GeneratePlaylistFile *bool  `json:"generate_playlist_file"`
}

type m3uEntry struct {
	Path     string
	Title    string
	Duration int64
}

func writeM3U8File(path, playlistName string, entries []m3uEntry) error {
	var b strings.Builder
	b.WriteString("\ufeff#EXTM3U\n")
	b.WriteString("#PLAYLIST:" + playlistName + "\n")
	for _, e := range entries {
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = filepath.Base(e.Path)
		}
		b.WriteString(fmt.Sprintf("#EXTINF:%d,%s\n", e.Duration, title))
		b.WriteString(filepath.ToSlash(filepath.Base(e.Path)) + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func normalizeTrackDurationSeconds(ms int64) int64 {
	if ms <= 0 {
		return 0
	}
	if ms > 10000 {
		return ms / 1000
	}
	return ms
}

func (s *guiServer) handlePlaylistSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("missing query"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := s.c.Search(ctx, kugou.SearchParams{Keywords: q, Type: "special", Page: 1, PageSize: 30})
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("search playlists: %w", err))
		return
	}
	items := kugou.ParsePlaylistSearchItems(resp)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		id := it.GlobalID
		if id == "" {
			id = it.SpecialID
		}
		if id == "" {
			continue
		}
		out = append(out, map[string]any{
			"id":          id,
			"name":        it.Name,
			"creator":     it.Creator,
			"song_count":  it.SongCount,
			"play_count":  it.PlayCount,
			"special_id":  it.SpecialID,
			"update_time": it.UpdateTime,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "items": out})
}

func (s *guiServer) handlePlaylistDetail(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("id"))
	if raw == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("missing playlist id"))
		return
	}
	page := 1
	if v, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page"))); err == nil && v > 0 {
		page = v
	}
	pageSize := 100
	if v, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page_size"))); err == nil && v > 0 {
		pageSize = v
	}
	if pageSize > 300 {
		pageSize = 300
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	id := resolvePlaylistID(ctx, raw)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("无法从歌单链接解析出歌单 ID"))
		return
	}

	var info *kugou.PlaylistInfo
	if resp, derr := s.c.PlaylistDetail(ctx, []string{id}); derr == nil {
		info = kugou.ParsePlaylistDetail(resp)
	}
	resp, err := s.c.PlaylistTracks(ctx, id, page, pageSize)
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("fetch playlist tracks: %w", err))
		return
	}
	pt := kugou.ParsePlaylistTracks(resp)
	rawSongs := kugou.AsSlice(pt.Raw["songs"])
	name := ""
	creator := ""
	var count int64
	var playCount int64
	var intro, pic string
	if info != nil {
		name = info.Name
		creator = info.Creator
		count = info.Count
		playCount = info.PlayCount
		intro = info.Intro
		pic = info.Pic
	}
	if name == "" {
		name = id
	}
	if count == 0 {
		count = pt.Total
	}
	if count == 0 {
		count = int64((page-1)*pageSize + len(pt.Tracks))
	}
	offset := (page - 1) * pageSize
	tracks := make([]map[string]any, 0, len(pt.Tracks))
	for i, t := range pt.Tracks {
		title := t.Name
		if title == "" && t.Singer != "" && t.SongName != "" {
			title = t.Singer + " - " + t.SongName
		}
		if title == "" {
			title = t.Hash
		}
		tracks = append(tracks, map[string]any{
			"index":          offset + i + 1,
			"name":           title,
			"singer":         t.Singer,
			"song":           t.SongName,
			"hash":           t.Hash,
			"album_id":       t.AlbumID,
			"album_audio_id": t.AudioID,
			"duration":       normalizeTrackDurationSeconds(t.Duration),
			"mv_hash":        t.MVHash,
		})
	}
	totalKnown := pt.Total
	if totalKnown == 0 && info != nil {
		totalKnown = info.Count
	}
	hasMore := false
	if len(rawSongs) >= pageSize {
		if totalKnown > 0 {
			hasMore = int64(offset+len(rawSongs)) < totalKnown
		} else {
			hasMore = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         id,
		"name":       name,
		"creator":    creator,
		"count":      count,
		"total":      count,
		"play_count": playCount,
		"intro":      intro,
		"pic":        pic,
		"tracks":     tracks,
		"page":       page,
		"page_size":  pageSize,
		"has_more":   hasMore,
	})
}

func (s *guiServer) handlePlaylistDownload(w http.ResponseWriter, r *http.Request) {
	var in guiPlaylistDownloadRequest
	if err := decodeJSONBody(r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	resolveCtx, resolveCancel := context.WithTimeout(r.Context(), 20*time.Second)
	id := resolvePlaylistID(resolveCtx, in.PlaylistID)
	resolveCancel()
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("无法从歌单链接解析出歌单 ID"))
		return
	}
	q := normalizeQuality(in.Quality)
	if !isValidQuality(q) {
		writeJSONError(w, http.StatusBadRequest, fmt.Errorf("invalid quality %q", q))
		return
	}
	if q == "" {
		q = "auto"
	}
	lyric := true
	if in.Lyric != nil {
		lyric = *in.Lyric
	}
	generatePlaylistFile := false
	if in.GeneratePlaylistFile != nil {
		generatePlaylistFile = *in.GeneratePlaylistFile
	}
	req := guiDownloadRequest{
		Type:                 "playlist",
		PlaylistID:           id,
		PlaylistName:         strings.TrimSpace(in.PlaylistName),
		Quality:              q,
		Song:                 true,
		Lyric:                lyric,
		GeneratePlaylistFile: generatePlaylistFile,
	}
	s.mu.Lock()
	s.jobSeq++
	jobID := fmt.Sprintf("job-%d-%s", s.jobSeq, randomRequestID())
	now := time.Now().Format(time.RFC3339)
	job := &guiJob{
		ID: jobID, Status: "queued", CreatedAt: now, UpdatedAt: now,
		Request: req, Logs: []string{},
	}
	s.jobs[jobID] = job
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		s.runPlaylistDownloadJob(ctx, job, req)
	}()
	snap, _ := s.jobSnapshot(jobID)
	writeJSON(w, http.StatusAccepted, snap)
}

func (s *guiServer) runPlaylistDownloadJob(ctx context.Context, job *guiJob, req guiDownloadRequest) {
	defer func() {
		if rec := recover(); rec != nil {
			s.appendJobLog(job, fmt.Sprintf("internal error: %v", rec))
			s.setJobState(job, "error", nil, fmt.Sprintf("panic: %v", rec))
		}
	}()
	s.setJobState(job, "running", nil, "")
	id := resolvePlaylistID(ctx, req.PlaylistID)
	if id == "" {
		s.setJobState(job, "error", nil, "could not resolve playlist id")
		return
	}
	logger := &guiJobLogger{s: s, job: job}

	var info *kugou.PlaylistInfo
	if resp, err := s.c.PlaylistDetail(ctx, []string{id}); err == nil {
		info = kugou.ParsePlaylistDetail(resp)
	} else {
		s.appendJobLog(job, "warning: playlist detail failed: "+err.Error())
	}
	playlistName := req.PlaylistName
	if info != nil && info.Name != "" {
		playlistName = info.Name
	}
	if playlistName == "" {
		playlistName = id
	}
	dirName := sanitizeFileName(playlistName)
	outDir := filepath.Join(s.outDir, dirName)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		s.setJobState(job, "error", map[string]any{
			"playlist": map[string]any{"id": id, "name": playlistName},
		}, "create output directory: "+err.Error())
		return
	}
	s.appendJobLog(job, fmt.Sprintf("Playlist: %s (id=%s)", playlistName, id))
	s.appendJobLog(job, "Output directory: "+outDir)
	if info != nil {
		s.appendJobLog(job, fmt.Sprintf("Creator: %s | Songs: %d | Plays: %d", info.Creator, info.Count, info.PlayCount))
	}

	// Fetch all tracks page by page.
	const pageSize = 100
	var all []kugou.PlaylistTrack
	processedRaw := 0
	for page := 1; page <= 500; page++ {
		resp, err := s.c.PlaylistTracks(ctx, id, page, pageSize)
		if err != nil {
			printAPIErrorHints(err)
			s.setJobState(job, "error", map[string]any{
				"playlist": map[string]any{"id": id, "name": playlistName},
				"out_dir":  outDir,
			}, fmt.Sprintf("fetch playlist tracks page %d: %v", page, err))
			return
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
		if len(rawSongs) < pageSize {
			break
		}
	}
	if len(all) == 0 {
		s.setJobState(job, "error", map[string]any{
			"playlist": map[string]any{"id": id, "name": playlistName},
			"out_dir":  outDir,
		}, "playlist has no downloadable tracks")
		return
	}
	s.appendJobLog(job, fmt.Sprintf("Tracks: %d", len(all)))

	// Batch privilege queries (10 songs per request) to choose the best available quality.
	privMap := map[string]*kugou.PrivilegeInfo{}
	for i := 0; i < len(all); i += 10 {
		j := i + 10
		if j > len(all) {
			j = len(all)
		}
		hashes := make([]string, 0, j-i)
		albums := make([]string, 0, j-i)
		for _, t := range all[i:j] {
			hashes = append(hashes, t.Hash)
			albums = append(albums, t.AlbumID)
		}
		infos, _, perr := s.c.PrivilegeLite(ctx, hashes, []string{strings.Join(albums, ",")}, "")
		if perr != nil {
			s.appendJobLog(job, "warning: privilege lookup failed: "+perr.Error())
			continue
		}
		for idx := range infos {
			inf := infos[idx]
			privMap[inf.Hash] = &inf
		}
	}

	threads := loadSettingsForConfig(s.c.ConfigPath).Threads
	if threads < minDownloadThreads || threads > maxDownloadThreads {
		threads = defaultDownloadThreads
	}
	workers := threads
	if workers > len(all) {
		workers = len(all)
	}
	s.appendJobLog(job, fmt.Sprintf("Using %d download thread(s)", workers))

	type trackOutcome struct {
		track       kugou.PlaylistTrack
		displayName string
		res         *downloadResult
		err         error
	}
	outcomes := make([]trackOutcome, len(all))
	var nextIndex atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(nextIndex.Add(1)) - 1
				if i >= len(all) {
					return
				}
				t := all[i]
				displayName := t.Name
				if displayName == "" && t.Singer != "" && t.SongName != "" {
					displayName = t.Singer + " - " + t.SongName
				}
				if displayName == "" {
					displayName = t.SongName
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
				s.appendJobLog(job, fmt.Sprintf("[%d/%d] %s", i+1, len(all), displayName))
				meta := songMeta{
					Hash: t.Hash, AlbumID: t.AlbumID, AlbumAudioID: t.AudioID, Name: displayName,
					SongName: t.SongName, Singer: t.Singer, Duration: t.Duration,
				}
				opts := downloadOptions{
					Quality: req.Quality, OutDir: outDir, KggDB: s.a.opts.KggDB,
					Lyric: req.Lyric, LyricFormat: "lrc", Msg: logger,
				}
				res, err := downloadOne(ctx, s.c, meta, opts, privMap[t.Hash])
				outcomes[i].res = res
				outcomes[i].err = err
			}
		}()
	}
	wg.Wait()

	downloaded := 0
	skipped := 0
	failed := 0
	type trackFailure struct {
		Track string `json:"track"`
		Hash  string `json:"hash"`
		Error string `json:"error"`
	}
	failures := make([]trackFailure, 0)
	m3uEntries := make([]m3uEntry, 0)
	for i := range outcomes {
		o := &outcomes[i]
		displayName := o.displayName
		t := o.track
		if o.err != nil {
			failed++
			s.appendJobLog(job, fmt.Sprintf(" failed [%s]: %v", displayName, o.err))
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
			skipped++
			m3uEntries = append(m3uEntries, m3uEntry{Path: res.Path, Title: displayName, Duration: normalizeTrackDurationSeconds(t.Duration)})
			s.appendJobLog(job, " already exists: "+res.Path)
			continue
		}
		downloaded++
		m3uEntries = append(m3uEntries, m3uEntry{Path: res.Path, Title: displayName, Duration: normalizeTrackDurationSeconds(t.Duration)})
		s.appendJobLog(job, fmt.Sprintf(" saved: %s (quality=%s, size=%s)", res.Path, res.Quality, formatBytes(res.Size)))
		if req.Lyric && res.LyricPath == "" && res.Note != "" {
			s.appendJobLog(job, " lyric note: "+res.Note)
		}
	}
	result := map[string]any{
		"playlist":   map[string]any{"id": id, "name": playlistName},
		"out_dir":    outDir,
		"downloaded": downloaded,
		"skipped":    skipped,
		"failed":     failed,
		"failures":   failures,
		"total":      len(all),
		"threads":    workers,
	}
	playlistFileErr := ""
	if req.GeneratePlaylistFile && len(m3uEntries) > 0 {
		m3uPath := filepath.Join(outDir, sanitizeFileName(playlistName)+".m3u8")
		if err := writeM3U8File(m3uPath, playlistName, m3uEntries); err != nil {
			playlistFileErr = err.Error()
			s.appendJobLog(job, "Playlist file failed: "+err.Error())
		} else {
			result["playlist_file"] = m3uPath
			result["playlist_file_entries"] = len(m3uEntries)
			s.appendJobLog(job, "Saved playlist file: "+m3uPath)
		}
	}
	s.appendJobLog(job, fmt.Sprintf("Done. downloaded=%d skipped=%d failed=%d -> %s", downloaded, skipped, failed, outDir))
	status := "done"
	errMsg := ""
	if failed > 0 || ctx.Err() != nil || playlistFileErr != "" {
		status = "partial"
		if downloaded == 0 && skipped == 0 {
			status = "error"
		}
		switch {
		case failed > 0:
			errMsg = fmt.Sprintf("%d track(s) failed", failed)
		case ctx.Err() != nil:
			errMsg = ctx.Err().Error()
		case playlistFileErr != "":
			errMsg = "playlist file: " + playlistFileErr
		}
	}
	s.setJobState(job, status, result, errMsg)
}

package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
	"rsc.io/qr"
)

//go:embed gui.html
var guiAssets embed.FS

func (a *app) cmdGUI(ctx context.Context, args []string) error {
	fs := newFlagSet("gui")
	addr := fs.String("addr", "127.0.0.1:8765", "HTTP listen address")
	outDir := fs.String("out", "./downloads", "download output directory")
	fs.StringVar(outDir, "o", "./downloads", "alias of --out")
	noOpen := fs.Bool("no-open", false, "do not open the browser automatically")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("gui takes no positional arguments")
	}
	srv, err := newGUIServer(a, *outDir)
	if err != nil {
		return err
	}
	srv.triggerAutoVip()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *addr, err)
	}
	httpSrv := &http.Server{Addr: ln.Addr().String(), Handler: srv.routes()}
	url := "http://" + ln.Addr().String()
	if host, port, splitErr := net.SplitHostPort(ln.Addr().String()); splitErr == nil {
		if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
			url = "http://127.0.0.1:" + port
		}
	}
	fmt.Printf("KugouMusicDownloader GUI: %s\n", url)
	fmt.Printf("Downloads: %s\n", srv.outDir)
	fmt.Println("Press Ctrl+C to stop.")
	if !*noOpen {
		go openBrowser(url)
	}
	errCh := make(chan error, 1)
	go func() {
		if e := httpSrv.Serve(ln); e != nil && !errors.Is(e, http.ErrServerClosed) {
			errCh <- e
		}
		close(errCh)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return nil
	case e := <-errCh:
		return e
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

type guiServer struct {
	a      *app
	c      *kugou.Client
	outDir string

	mu     sync.Mutex
	jobs   map[string]*guiJob
	jobSeq int64

	vipMu         sync.Mutex
	vipAttemptDay string
	vipInFlight   bool
	vipAutoClaim  *kugou.DailyVipClaimResult
	vipAutoError  string
}

func newGUIServer(a *app, outDir string) (*guiServer, error) {
	c, err := a.getClient()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(outDir) == "" {
		outDir = "./downloads"
	}
	abs, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &guiServer{a: a, c: c, outDir: abs, jobs: map[string]*guiJob{}}, nil
}

type guiDownloadRequest struct {
	Type                 string `json:"type,omitempty"`
	Hash                 string `json:"hash"`
	AlbumID              string `json:"album_id"`
	AlbumAudioID         string `json:"album_audio_id"`
	Name                 string `json:"name"`
	Singer               string `json:"singer"`
	SongName             string `json:"song_name"`
	Quality              string `json:"quality"`
	Song                 bool   `json:"song"`
	Lyric                bool   `json:"lyric"`
	MV                   bool   `json:"mv"`
	PlaylistID           string `json:"playlist_id,omitempty"`
	PlaylistName         string `json:"playlist_name,omitempty"`
	GeneratePlaylistFile bool   `json:"generate_playlist_file,omitempty"`
	Duration             int64  `json:"duration_ms,omitempty"`
}

type guiJob struct {
	ID        string             `json:"id"`
	Status    string             `json:"status"`
	CreatedAt string             `json:"created_at"`
	UpdatedAt string             `json:"updated_at"`
	Request   guiDownloadRequest `json:"request"`
	Logs      []string           `json:"logs"`
	Result    map[string]any     `json:"result,omitempty"`
	Error     string             `json:"error,omitempty"`
}

type guiJobLogger struct {
	s   *guiServer
	job *guiJob
}

func (l *guiJobLogger) Write(p []byte) (int, error) {
	text := strings.TrimRight(string(p), "\r\n")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			l.s.appendJobLog(l.job, line)
		}
	}
	return len(p), nil
}

func (s *guiServer) appendJobLog(job *guiJob, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.Logs = append(job.Logs, line)
	if len(job.Logs) > 500 {
		job.Logs = job.Logs[len(job.Logs)-500:]
	}
	job.UpdatedAt = time.Now().Format(time.RFC3339)
}

func (s *guiServer) setJobState(job *guiJob, status string, result map[string]any, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.Status = status
	job.Result = result
	job.Error = errMsg
	job.UpdatedAt = time.Now().Format(time.RFC3339)
}

func (s *guiServer) jobSnapshot(id string) (*guiJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return nil, false
	}
	cp := *job
	cp.Logs = append([]string{}, job.Logs...)
	return &cp, true
}

func (s *guiServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, err := guiAssets.ReadFile("gui.html")
		if err != nil {
			http.Error(w, "gui asset missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/login/qr-key", s.handleLoginQRKey)
	mux.HandleFunc("GET /api/login/qr-check", s.handleLoginQRCheck)
	mux.HandleFunc("POST /api/login/phone/code", s.handleLoginPhoneCode)
	mux.HandleFunc("POST /api/login/phone", s.handleLoginPhone)
	mux.HandleFunc("POST /api/login/password", s.handleLoginPassword)
	mux.HandleFunc("GET /api/settings", s.handleSettings)
	mux.HandleFunc("POST /api/settings", s.handleSettings)
	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/playlists/search", s.handlePlaylistSearch)
	mux.HandleFunc("GET /api/playlist", s.handlePlaylistDetail)
	mux.HandleFunc("POST /api/playlist/download", s.handlePlaylistDownload)
	mux.HandleFunc("GET /api/stream", s.handleStream)
	mux.HandleFunc("POST /api/download", s.handleDownload)
	mux.HandleFunc("GET /api/jobs/{id}", s.handleJob)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func (s *guiServer) ensureDfid() string {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return s.c.EnsureDfid(ctx)
}

// triggerAutoVip claims and upgrades today's free Concept VIP once per day in
// the background. Failures are recorded for /api/status without blocking the
// caller or retrying within the same process/day.
func (s *guiServer) triggerAutoVip() {
	if !s.c.Session.LoggedIn() {
		return
	}
	day := kugou.TodayVipDay(time.Now())
	s.vipMu.Lock()
	if s.vipInFlight || s.vipAttemptDay == day {
		s.vipMu.Unlock()
		return
	}
	s.vipAttemptDay = day
	s.vipInFlight = true
	s.vipMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := s.c.AutoClaimDailyVip(ctx, day, false)
		s.vipMu.Lock()
		s.vipInFlight = false
		s.vipAutoClaim = res
		if err != nil {
			s.vipAutoError = err.Error()
		} else {
			s.vipAutoError = ""
		}
		s.vipMu.Unlock()
		if err != nil {
			fmt.Fprintf(os.Stderr, "auto daily VIP: %v\n", err)
			printAPIErrorHints(err)
		} else if res != nil && !res.Skipped {
			fmt.Printf("VIP: %s\n", formatDailyVipResult(res))
		}
	}()
}

func (s *guiServer) vipAutoStatus() map[string]any {
	s.vipMu.Lock()
	defer s.vipMu.Unlock()
	out := map[string]any{"in_progress": s.vipInFlight}
	if s.vipAutoClaim != nil {
		out["result"] = s.vipAutoClaim
	}
	if s.vipAutoError != "" {
		out["error"] = s.vipAutoError
	}
	return out
}

func (s *guiServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if s.c.Session.LoggedIn() {
		s.triggerAutoVip()
	}
	info := map[string]any{
		"logged_in":      s.c.Session.LoggedIn(),
		"userid":         s.c.Session.UserID,
		"vip_type":       s.c.Session.VipType,
		"config_path":    s.c.ConfigPath,
		"out_dir":        s.outDir,
		"vip_auto_claim": s.vipAutoStatus(),
	}
	if s.c.Session.LoggedIn() {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if resp, err := s.c.UserDetail(ctx); err == nil {
			account := resp.DataMap()
			info["nickname"] = kugou.MapString(account, "nickname", "username")
			info["account"] = account
		}
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *guiServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.c.Logout(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func qrPNGDataURL(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const scale = 8
	const margin = 4
	dim := (code.Size + margin*2) * scale
	img := image.NewRGBA(image.Rect(0, 0, dim, dim))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	black := color.RGBA{0, 0, 0, 255}
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if !code.Black(x, y) {
				continue
			}
			x0 := (x + margin) * scale
			y0 := (y + margin) * scale
			for py := y0; py < y0+scale; py++ {
				for px := x0; px < x0+scale; px++ {
					img.SetRGBA(px, py, black)
				}
			}
		}
	}
	var buf strings.Builder
	enc := base64.NewEncoder(base64.StdEncoding, &buf)
	if err := png.Encode(enc, img); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return "data:image/png;base64," + buf.String(), nil
}

func randomRequestID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}

func (s *guiServer) handleLoginQRKey(w http.ResponseWriter, r *http.Request) {
	qrKey, err := s.c.LoginQRKey(r.Context())
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("qr key: %w", err))
		return
	}
	dataURL, err := qrPNGDataURL(qrKey.URL)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Errorf("render QR: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":         qrKey.Key,
		"url":         qrKey.URL,
		"qr_data_url": dataURL,
	})
}

func (s *guiServer) handleLoginQRCheck(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("missing key"))
		return
	}
	res, err := s.c.LoginQRCheck(r.Context(), key)
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("qr check: %w", err))
		return
	}
	message := map[int]string{
		0: "二维码已过期，请刷新",
		1: "等待扫码",
		2: "已扫码，请在手机上确认",
		4: "登录成功",
	}[res.Status]
	if message == "" {
		message = fmt.Sprintf("状态 %d", res.Status)
	}
	dfid := ""
	if res.Status == 4 {
		dfid = s.ensureDfid()
		s.triggerAutoVip()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    res.Status,
		"message":   message,
		"logged_in": res.Status == 4 && s.c.Session.LoggedIn(),
		"userid":    s.c.Session.UserID,
		"dfid":      dfid,
	})
}

type guiPhoneCodeRequest struct {
	Mobile string `json:"mobile"`
}

type guiPhoneLoginRequest struct {
	Mobile string `json:"mobile"`
	Code   string `json:"code"`
}

type guiPasswordLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *guiServer) handleLoginPhoneCode(w http.ResponseWriter, r *http.Request) {
	var req guiPhoneCodeRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	mobile := strings.TrimSpace(req.Mobile)
	if len(mobile) < 6 {
		writeJSONError(w, http.StatusBadRequest, errors.New("请输入正确的手机号"))
		return
	}
	if _, err := s.c.SendCaptcha(r.Context(), mobile); err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("send code: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "验证码已发送"})
}

func (s *guiServer) handleLoginPhone(w http.ResponseWriter, r *http.Request) {
	var req guiPhoneLoginRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	mobile := strings.TrimSpace(req.Mobile)
	code := strings.TrimSpace(req.Code)
	if mobile == "" || code == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("手机号和验证码不能为空"))
		return
	}
	_, data, err := s.c.LoginCellphone(r.Context(), mobile, code, 0)
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("phone login: %w", err))
		return
	}
	dfid := s.ensureDfid()
	s.triggerAutoVip()
	if nick := kugou.MapString(data, "nickname", "username"); nick != "" {
		data["nickname"] = nick
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "logged_in": s.c.Session.LoggedIn(), "userid": s.c.Session.UserID,
		"nickname": kugou.MapString(data, "nickname", "username"), "dfid": dfid,
	})
}

func (s *guiServer) handleLoginPassword(w http.ResponseWriter, r *http.Request) {
	var req guiPasswordLoginRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	password := req.Password
	if username == "" || password == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("账号和密码不能为空"))
		return
	}
	_, data, err := s.c.LoginPassword(r.Context(), username, password)
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("password login: %w", err))
		return
	}
	dfid := s.ensureDfid()
	s.triggerAutoVip()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "logged_in": s.c.Session.LoggedIn(), "userid": s.c.Session.UserID,
		"nickname": kugou.MapString(data, "nickname", "username"), "dfid": dfid,
	})
}

func (s *guiServer) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("请输入歌曲名或关键词"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	resp, err := s.c.Search(ctx, kugou.SearchParams{Keywords: q, Type: "song", Page: 1, PageSize: 30})
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("search: %w", err))
		return
	}
	items := kugou.ParseSongSearchItems(resp)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{
			"name":           it.Name,
			"singer":         it.Singer,
			"album":          it.Album,
			"hash":           it.Hash,
			"hq_hash":        it.HQHash,
			"sq_hash":        it.SQHash,
			"album_id":       it.AlbumID,
			"album_audio_id": it.MixSongID,
			"duration":       it.Duration,
			"privilege":      it.Privilege,
			"pay_type":       it.PayType,
			"ext_name":       it.ExtName,
			"mv_hash":        it.MvHash,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "items": out})
}

func (s *guiServer) handleStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	hash := strings.ToLower(strings.TrimSpace(q.Get("hash")))
	if hash == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("missing hash"))
		return
	}
	quality := normalizeQuality(q.Get("quality"))
	if quality == "auto" || !isValidQuality(quality) {
		quality = "128"
	}
	meta := songMeta{
		Hash:         hash,
		AlbumID:      strings.TrimSpace(q.Get("album_id")),
		AlbumAudioID: strings.TrimSpace(q.Get("album_audio_id")),
		Name:         strings.TrimSpace(q.Get("name")),
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, _, err := fetchSongURL(ctx, s.c, meta, quality, false)
	if err != nil {
		printAPIErrorHints(err)
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("get audio url: %w", err))
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, res.URL, nil)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err)
		return
	}
	req.Header.Set("User-Agent", kugou.DefaultUserAgent)
	req.Header.Set("Referer", "https://www.kugou.com/")
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := downloadHTTPClient.Do(req)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("fetch audio: %w", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		writeJSONError(w, http.StatusBadGateway, fmt.Errorf("upstream audio HTTP %d", resp.StatusCode))
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "audio/mpeg")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *guiServer) resolveDownloadQuality(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return loadSettingsForConfig(s.c.ConfigPath).Quality, nil
	}
	q := normalizeQuality(raw)
	if !isValidQuality(q) {
		return "", fmt.Errorf("invalid quality %q", raw)
	}
	return q, nil
}

func (s *guiServer) handleDownload(w http.ResponseWriter, r *http.Request) {
	var req guiDownloadRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.Hash = strings.ToLower(strings.TrimSpace(req.Hash))
	req.AlbumID = strings.TrimSpace(req.AlbumID)
	req.AlbumAudioID = strings.TrimSpace(req.AlbumAudioID)
	if !req.Song && !req.Lyric && !req.MV {
		writeJSONError(w, http.StatusBadRequest, errors.New("请至少选择歌曲、歌词或 MV 中的一项"))
		return
	}
	if req.MV && req.AlbumAudioID == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("该歌曲缺少 album_audio_id，无法解析 MV"))
		return
	}
	if (req.Song || req.Lyric) && req.Hash == "" {
		writeJSONError(w, http.StatusBadRequest, errors.New("missing song hash"))
		return
	}
	q, err := s.resolveDownloadQuality(req.Quality)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.Quality = q
	s.mu.Lock()
	s.jobSeq++
	id := fmt.Sprintf("job-%d-%s", s.jobSeq, randomRequestID())
	now := time.Now().Format(time.RFC3339)
	job := &guiJob{
		ID: id, Status: "queued", CreatedAt: now, UpdatedAt: now,
		Request: req, Logs: []string{},
	}
	s.jobs[id] = job
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		s.runDownloadJob(ctx, job, req)
	}()
	snap, _ := s.jobSnapshot(id)
	writeJSON(w, http.StatusAccepted, snap)
}

func (s *guiServer) handleJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, ok := s.jobSnapshot(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, errors.New("job not found"))
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func guiBaseName(req guiDownloadRequest) string {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		switch {
		case req.Singer != "" && req.SongName != "":
			name = req.Singer + " - " + req.SongName
		case req.SongName != "":
			name = req.SongName
		default:
			name = req.Hash
		}
	}
	if name == "" {
		name = "download"
	}
	return sanitizeFileName(stripKnownMediaExt(name))
}

func (s *guiServer) runDownloadJob(ctx context.Context, job *guiJob, req guiDownloadRequest) {
	defer func() {
		if rec := recover(); rec != nil {
			s.appendJobLog(job, fmt.Sprintf("internal error: %v", rec))
			s.setJobState(job, "error", nil, fmt.Sprintf("panic: %v", rec))
		}
	}()
	s.setJobState(job, "running", nil, "")
	base := guiBaseName(req)
	logger := &guiJobLogger{s: s, job: job}
	result := map[string]any{}
	var errs []string

	if req.Song {
		meta := songMeta{
			Hash: req.Hash, AlbumID: req.AlbumID, AlbumAudioID: req.AlbumAudioID, Name: base,
			SongName: req.SongName, Singer: req.Singer, Duration: req.Duration,
		}
		opts := downloadOptions{
			Quality: req.Quality, OutDir: s.outDir, KggDB: s.a.opts.KggDB,
			Lyric: req.Lyric, LyricFormat: "lrc", Msg: logger,
		}
		res, err := downloadOne(ctx, s.c, meta, opts, nil)
		if err != nil {
			errs = append(errs, "song: "+err.Error())
			s.appendJobLog(job, "Song failed: "+err.Error())
		} else {
			result["song"] = res
			if res.Skipped {
				s.appendJobLog(job, "Song already exists: "+res.Path)
			} else {
				s.appendJobLog(job, fmt.Sprintf("Saved song: %s (quality=%s, size=%s)", res.Path, res.Quality, formatBytes(res.Size)))
			}
			if req.Lyric {
				if res.LyricPath != "" {
					s.appendJobLog(job, "Saved lyric: "+res.LyricPath)
				} else {
					msg := "lyric failed"
					if res.Note != "" {
						msg += " (" + res.Note + ")"
					}
					errs = append(errs, msg)
					s.appendJobLog(job, "Lyric failed: "+res.Note)
				}
			}
		}
	} else if req.Lyric {
		audioID, _ := strconv.ParseInt(req.AlbumAudioID, 10, 64)
		songName, singer := resolveSongFields(req.Name, req.Singer, req.SongName, req.Hash)
		cand, err := resolveLyricCandidateForSong(ctx, s.c, lyricLookup{
			Keyword: base, Song: songName, Singer: singer,
			Hash: req.Hash, AlbumAudioID: audioID, Duration: req.Duration,
		})
		if err != nil {
			errs = append(errs, "lyric: "+err.Error())
			s.appendJobLog(job, "Lyric search failed: "+err.Error())
		} else {
			lc, err := fetchLyricContent(ctx, s.c, cand.ID, cand.AccessKey, "lrc")
			if err != nil {
				errs = append(errs, "lyric: "+err.Error())
				s.appendJobLog(job, "Lyric download failed: "+err.Error())
			} else {
				dst, _, werr := writeLyricContent(lc, s.outDir, base, false)
				if werr != nil {
					errs = append(errs, "lyric: "+werr.Error())
					s.appendJobLog(job, "Lyric save failed: "+werr.Error())
				} else {
					result["lyric"] = map[string]any{"path": dst}
					s.appendJobLog(job, "Saved lyric: "+dst)
				}
			}
		}
	}

	if req.MV {
		mvRes, err := downloadMVForGUI(ctx, s.c, req.AlbumAudioID, base, s.outDir, logger)
		if err != nil {
			errs = append(errs, "mv: "+err.Error())
			result["mv_error"] = err.Error()
			s.appendJobLog(job, "MV failed: "+err.Error())
		} else {
			result["mv"] = mvRes
			s.appendJobLog(job, fmt.Sprintf("Saved MV: %v (%v, %v)", mvRes["path"], mvRes["resolution"], formatBytes(kugou.AsInt64(mvRes["size"]))))
		}
	}

	status := "done"
	if len(errs) > 0 {
		status = "partial"
		if len(result) == 0 {
			status = "error"
		}
	}
	s.setJobState(job, status, result, strings.Join(errs, "; "))
}

func downloadMVForGUI(ctx context.Context, c *kugou.Client, albumAudioID, base, outDir string, logW io.Writer) (map[string]any, error) {
	resp, err := c.AudioMV(ctx, strings.TrimSpace(albumAudioID), "")
	if err != nil {
		return nil, fmt.Errorf("audio mv: %w", err)
	}
	items := kugou.ParseAudioMVItems(resp)
	item := kugou.BestAudioMV(items)
	if item == nil {
		return nil, errors.New("no MP4 MV available for this song")
	}
	dResp, err := c.VideoDetail(ctx, item.VideoID)
	if err != nil {
		return nil, fmt.Errorf("video detail: %w", err)
	}
	detail := kugou.ParseVideoDetail(dResp)
	if detail == nil {
		return nil, fmt.Errorf("empty video detail for video_id %s", item.VideoID)
	}
	resolutions := detail.BestMVResolutions()
	if len(resolutions) == 0 {
		return nil, fmt.Errorf("no downloadable MV resolution for video_id %s", item.VideoID)
	}
	chosen := resolutions[0]
	vResp, err := c.VideoURL(ctx, chosen.Hash)
	if err != nil {
		return nil, fmt.Errorf("video url: %w", err)
	}
	vu, err := kugou.ExtractVideoURL(vResp, chosen.Hash)
	if err != nil {
		return nil, err
	}
	mvBase := strings.TrimSpace(base)
	if mvBase == "" {
		switch {
		case item.Singer != "" && item.Name != "":
			mvBase = item.Singer + " - " + item.Name
		case detail.Singer != "" && detail.Name != "":
			mvBase = detail.Singer + " - " + detail.Name
		case item.Name != "":
			mvBase = item.Name
		default:
			mvBase = "mv-" + item.VideoID
		}
	}
	mvBase = sanitizeFileName(stripKnownMediaExt(mvBase))
	urls := append([]string{vu.URL}, vu.BackupURLs...)
	var (
		finalPath string
		written   int64
		lastErr   error
	)
	for _, u := range urls {
		finalPath, written, lastErr = downloadURLToFile(ctx, u, outDir, mvBase, ".mp4", logW, false)
		if lastErr == nil {
			break
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return map[string]any{
		"path":       finalPath,
		"size":       written,
		"video_id":   item.VideoID,
		"resolution": chosen.Name,
		"hash":       chosen.Hash,
	}, nil
}

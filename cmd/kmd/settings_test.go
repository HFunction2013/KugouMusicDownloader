package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func TestResolvePlaylistIDShortLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/4OOGR93G8V2" {
			http.Redirect(w, r, "https://activity.kugou.com/share/v-a00a45b0/index.html?u=1&global_specialid=collection_3_2169438500_4_0&cType=0", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	got := resolvePlaylistID(context.Background(), srv.URL+"/4OOGR93G8V2")
	if got != "collection_3_2169438500_4_0" {
		t.Fatalf("resolved id = %q", got)
	}
	if got := resolvePlaylistID(context.Background(), "分享歌单 collection_3_123_4_0 给你"); got != "collection_3_123_4_0" {
		t.Fatalf("share text id = %q", got)
	}
	if got := resolvePlaylistID(context.Background(), "https://example.invalid/no-id"); got != "" {
		t.Fatalf("invalid link should resolve empty, got %q", got)
	}
}

func TestPortableToggleMovesLoginAndSettings(t *testing.T) {
	nonPortableDir := t.TempDir()
	portableDir := t.TempDir()
	nonPortableCfg := filepath.Join(nonPortableDir, "config.json")
	portableCfg := filepath.Join(portableDir, "config.json")
	sess := &kugou.Session{Platform: "lite", GUID: "GUID123", Token: "TOKEN123", UserID: 42, Dfid: "dfid123"}
	if err := kugou.SaveSession(nonPortableCfg, sess); err != nil {
		t.Fatal(err)
	}
	if err := saveThreadsForConfig(nonPortableCfg, 7); err != nil {
		t.Fatal(err)
	}
	if err := saveQualityForConfig(nonPortableCfg, "flac"); err != nil {
		t.Fatal(err)
	}

	movedCfg, movedSettings, err := enablePortableMode(nonPortableCfg, portableCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !movedCfg || !movedSettings {
		t.Fatalf("expected config and settings moved: cfg=%v settings=%v", movedCfg, movedSettings)
	}
	if fileExists(nonPortableCfg) || fileExists(settingsPathForConfig(nonPortableCfg)) {
		t.Fatalf("source config/settings still present after enabling portable")
	}
	loaded, err := kugou.LoadOrCreateSession(portableCfg)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Token != "TOKEN123" || loaded.UserID != 42 {
		t.Fatalf("login session not preserved: %+v", loaded)
	}
	if got := loadSettingsForConfig(portableCfg); got.Threads != 7 || got.Quality != "flac" {
		t.Fatalf("settings not moved: %+v", got)
	}
	if _, err := os.Stat(settingsPathForConfig(portableCfg)); err != nil {
		t.Fatalf("portable settings.ini missing: %v", err)
	}

	movedCfg, movedSettings, err = disablePortableMode(nonPortableCfg, portableCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !movedCfg || !movedSettings {
		t.Fatalf("expected config and settings moved back: cfg=%v settings=%v", movedCfg, movedSettings)
	}
	if fileExists(portableCfg) || fileExists(settingsPathForConfig(portableCfg)) {
		t.Fatalf("portable config/settings still present after disabling")
	}
	loaded, err = kugou.LoadOrCreateSession(nonPortableCfg)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Token != "TOKEN123" || loaded.UserID != 42 {
		t.Fatalf("login session lost on disable: %+v", loaded)
	}
	if got := loadSettingsForConfig(nonPortableCfg); got.Threads != 7 || got.Quality != "flac" {
		t.Fatalf("settings lost on disable: %+v", got)
	}
}

func TestSettingsFileAndGUIAPI(t *testing.T) {
	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := newGUITestServer(t, c.ConfigPath, t.TempDir(), c)
	handler := srv.routes()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != 200 {
		t.Fatalf("GET settings code=%d body=%s", rec.Code, rec.Body.String())
	}
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["threads"] != float64(4) || info["quality"] != "auto" || info["settings_path"] != filepath.Join(filepath.Dir(c.ConfigPath), "settings.ini") {
		t.Fatalf("unexpected default settings: %v", info)
	}
	options, _ := info["quality_options"].([]any)
	if len(options) != 10 || options[0] != "auto" {
		t.Fatalf("unexpected quality options: %v", info["quality_options"])
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"threads":6}`)))
	if rec.Code != 200 {
		t.Fatalf("POST settings code=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := loadSettingsForConfig(c.ConfigPath).Threads; got != 6 {
		t.Fatalf("threads after POST = %d", got)
	}
	raw, err := os.ReadFile(settingsPathForConfig(c.ConfigPath))
	if err != nil || !strings.Contains(string(raw), "threads = 6") || !strings.Contains(string(raw), "quality = auto") {
		t.Fatalf("settings.ini content: %q err=%v", string(raw), err)
	}

	// Updating quality alone must preserve threads.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"quality":"flac"}`)))
	if rec.Code != 200 {
		t.Fatalf("POST quality code=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := loadSettingsForConfig(c.ConfigPath); got.Threads != 6 || got.Quality != "flac" {
		t.Fatalf("settings after quality POST: %+v", got)
	}

	// Updating both fields together works and persists to settings.ini.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"threads":8,"quality":"320"}`)))
	if rec.Code != 200 {
		t.Fatalf("POST both settings code=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := loadSettingsForConfig(c.ConfigPath); got.Threads != 8 || got.Quality != "320" {
		t.Fatalf("settings after combined POST: %+v", got)
	}
	raw, err = os.ReadFile(settingsPathForConfig(c.ConfigPath))
	if err != nil || !strings.Contains(string(raw), "quality = 320") || !strings.Contains(string(raw), "threads = 8") {
		t.Fatalf("settings.ini content after combined POST: %q err=%v", string(raw), err)
	}
	for _, body := range []string{`{}`, `{"threads":0}`, `{"threads":65}`, `{"threads":"x"}`, `{"quality":"bad"}`, `{"quality":""}`, `{"quality":123}`} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s expected 400 got %d", body, rec.Code)
		}
	}
	if got := loadSettingsForConfig(c.ConfigPath); got.Threads != 8 || got.Quality != "320" {
		t.Fatalf("settings changed after invalid POST: %+v", got)
	}
}

func TestCLISettingsQuality(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := run(context.Background(), []string{"--config", cfg, "settings", "quality", "flac"})
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	if code != 0 || !strings.Contains(string(out), "set to flac") {
		t.Fatalf("settings quality code=%d out=%q", code, string(out))
	}
	if got := loadSettingsForConfig(cfg); got.Quality != "flac" || got.Threads != defaultDownloadThreads {
		t.Fatalf("settings after quality set: %+v", got)
	}
	// Updating threads must keep the configured quality.
	if err := saveThreadsForConfig(cfg, 9); err != nil {
		t.Fatal(err)
	}
	if got := loadSettingsForConfig(cfg); got.Quality != "flac" || got.Threads != 9 {
		t.Fatalf("settings after thread update: %+v", got)
	}
	// Invalid quality should fail without changing settings.
	if code := run(context.Background(), []string{"--config", cfg, "settings", "quality", "bad"}); code == 0 {
		t.Fatal("expected non-zero exit for invalid quality")
	}
	if got := loadSettingsForConfig(cfg); got.Quality != "flac" {
		t.Fatalf("quality changed after invalid input: %+v", got)
	}
}

func TestCLISettingsThreads(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := run(context.Background(), []string{"--config", cfg, "settings", "threads", "8"})
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	if code != 0 || !strings.Contains(string(out), "set to 8") {
		t.Fatalf("settings threads code=%d out=%q", code, string(out))
	}
	if got := loadSettingsForConfig(cfg).Threads; got != 8 {
		t.Fatalf("threads = %d", got)
	}
	// Invalid thread count should fail without changing settings.
	if code := run(context.Background(), []string{"--config", cfg, "threads", "0"}); code == 0 {
		t.Fatal("expected non-zero exit for invalid threads")
	}
	if got := loadSettingsForConfig(cfg).Threads; got != 8 {
		t.Fatalf("threads changed after invalid input: %d", got)
	}
}

func TestGUIPlaylistParallelDownload(t *testing.T) {
	audioBytes := []byte("fake-mp3-parallel")
	lrcText := "[00:00.00]test\n"
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audioBytes)
	}))
	defer media.Close()

	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	c.Session.Dfid = "dfid123"
	if err := saveThreadsForConfig(c.ConfigPath, 3); err != nil {
		t.Fatal(err)
	}
	songs := []string{
		`{"hash":"AAA111","name":"歌手A - 歌曲A","singername":"歌手A","album_id":"1","audio_id":"11","timelen":180000}`,
		`{"hash":"BBB222","name":"歌手B - 歌曲B","singername":"歌手B","album_id":"2","audio_id":"22","timelen":200000}`,
		`{"hash":"CCC333","name":"歌手C - 歌曲C","singername":"歌手C","album_id":"3","audio_id":"33","timelen":220000}`,
	}
	c.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		body := `{}`
		switch {
		case req.URL.Path == "/pubsongs/v2/get_other_list_file_nofilt":
			body = `{"status":1,"data":{"count":3,"begin_idx":0,"songs":[` + strings.Join(songs, ",") + `]}}`
		case req.URL.Path == "/v3/get_list_info":
			body = `{"status":1,"data":[{"global_collection_id":"collection_3_1_2_0","name":"并行歌单","list_create_username":"tester","count":3}]}`
		case req.URL.Path == "/v2/get_res_privilege/lite":
			body = `{"status":1,"data":[]}`
		case req.URL.Path == "/v5/url":
			payload, _ := json.Marshal(map[string]any{
				"status": 1, "data": map[string]any{
					"url": media.URL + "/song.mp3", "fileSize": len(audioBytes), "bitRate": 128,
					"extName": "mp3", "quality": "128",
				},
			})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(payload)), Request: req}, nil
		case req.URL.Host == "lyrics.kugou.com" && req.URL.Path == "/v1/search":
			kw := req.URL.Query().Get("keyword")
			singer, song := "y", kw
			if parts := strings.SplitN(kw, " - ", 2); len(parts) == 2 {
				singer, song = parts[0], parts[1]
			}
			payload, _ := json.Marshal(map[string]any{
				"status": 200, "errcode": 200, "keyword": kw, "proposal": "1",
				"candidates": []any{map[string]any{
					"id": "1", "accesskey": "K", "song": song, "singer": singer, "duration": 100000, "contenttype": 1,
				}},
			})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(payload)), Request: req}, nil
		case req.URL.Host == "lyrics.kugou.com" && req.URL.Path == "/download":
			payload, _ := json.Marshal(map[string]any{
				"status": 200, "error_code": 0, "fmt": "lrc", "contenttype": 1, "id": "1",
				"content": base64.StdEncoding.EncodeToString([]byte(lrcText)),
			})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(payload)), Request: req}, nil
		default:
			t.Errorf("unexpected upstream call: %s %s", req.URL.Host, req.URL.Path)
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
	outDir := t.TempDir()
	srv := newGUITestServer(t, c.ConfigPath, outDir, c)
	handler := srv.routes()

	reqBody := `{"playlist_id":"collection_3_1_2_0","quality":"128","lyric":true,"generate_playlist_file":true}`
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/playlist/download", strings.NewReader(reqBody)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create code=%d body=%s", rec.Code, rec.Body.String())
	}
	var job guiJob
	json.Unmarshal(rec.Body.Bytes(), &job)
	var final *guiJob
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/jobs/"+job.ID, nil))
		var j guiJob
		json.Unmarshal(rec.Body.Bytes(), &j)
		if j.Status == "done" || j.Status == "partial" || j.Status == "error" {
			final = &j
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if final == nil {
		t.Fatal("job did not finish")
	}
	if final.Status != "done" || final.Error != "" {
		t.Fatalf("job status=%s error=%q logs=%v", final.Status, final.Error, final.Logs)
	}
	if final.Result["downloaded"] != float64(3) || final.Result["threads"] != float64(3) {
		t.Fatalf("unexpected result: %+v", final.Result)
	}
	m3uRaw, err := os.ReadFile(filepath.Join(outDir, "并行歌单", "并行歌单.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	m3u := string(m3uRaw)
	orderA := strings.Index(m3u, "歌手A - 歌曲A.mp3")
	orderB := strings.Index(m3u, "歌手B - 歌曲B.mp3")
	orderC := strings.Index(m3u, "歌手C - 歌曲C.mp3")
	if orderA < 0 || orderB < 0 || orderC < 0 || !(orderA < orderB && orderB < orderC) {
		t.Fatalf("m3u entries not in playlist order: %q", m3u)
	}
}

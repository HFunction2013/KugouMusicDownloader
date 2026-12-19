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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func TestGUIPlaylistSearchDetailAndDownload(t *testing.T) {
	audioBytes := []byte("fake-mp3-bytes-for-playlist")
	lrcText := "[00:00.00]海阔天空\n"
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/song.mp3" {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(audioBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer media.Close()

	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	c.Session.Dfid = "dfid123"
	c.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		body := `{}`
		switch {
		case req.URL.Path == "/v1/search/special":
			if req.URL.Query().Get("keyword") != "粤语" {
				t.Errorf("unexpected playlist search query: %s", req.URL.RawQuery)
			}
			body = `{"status":1,"data":{"lists":[{"specialname":"粤语老歌","gid":"collection_3_1532356915_1145_0","song_count":1,"play_count":12345,"nickname":"tester","specialid":"1145"}]}}`
		case req.URL.Path == "/v3/get_list_info":
			body = `{"status":1,"data":[{"global_collection_id":"collection_3_1532356915_1145_0","name":"粤语老歌","list_create_username":"tester","count":1,"play_count":12345}]}`
		case req.URL.Path == "/pubsongs/v2/get_other_list_file_nofilt":
			if req.URL.Query().Get("pagesize") == "1" {
				if req.URL.Query().Get("begin_idx") == "0" {
					body = `{"status":1,"data":{"count":2,"begin_idx":0,"songs":[{"hash":"ABC123","name":"BEYOND - 海阔天空","singername":"BEYOND","album_id":"973001","audio_id":"32155307","timelen":324000}]}}`
				} else {
					body = `{"status":1,"data":{"count":2,"begin_idx":1,"songs":[{"hash":"DEF456","name":"BEYOND - 光辉岁月","singername":"BEYOND","album_id":"973002","audio_id":"32155308","timelen":300000}]}}`
				}
			} else {
				body = `{"status":1,"data":{"count":1,"begin_idx":0,"songs":[{"hash":"ABC123","name":"BEYOND - 海阔天空","singername":"BEYOND","album_id":"973001","audio_id":"32155307","timelen":324000}]}}`
			}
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
			body = `{"status":200,"errcode":200,"keyword":"BEYOND - 海阔天空","proposal":"111","candidates":[{"id":"111","accesskey":"KEY111","song":"海阔天空","singer":"BEYOND","duration":324858,"contenttype":1}]}`
		case req.URL.Host == "lyrics.kugou.com" && req.URL.Path == "/download":
			payload, _ := json.Marshal(map[string]any{
				"status": 200, "error_code": 0, "fmt": "lrc", "contenttype": 1, "id": "111",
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

	// Embedded page contains playlist UI.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	html := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(html, "歌单下载") || !strings.Contains(html, "/api/playlist/download") ||
		!strings.Contains(html, "试听歌单") || !strings.Contains(html, "track-song") || !strings.Contains(html, "playlistM3U") {
		t.Fatalf("index missing playlist UI: code=%d", rec.Code)
	}

	// Search playlists.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/playlists/search?q=%E7%B2%A4%E8%AF%AD", nil))
	if rec.Code != 200 {
		t.Fatalf("playlist search code=%d body=%s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp); err != nil {
		t.Fatal(err)
	}
	if len(searchResp.Items) != 1 || searchResp.Items[0]["id"] != "collection_3_1532356915_1145_0" || searchResp.Items[0]["name"] != "粤语老歌" {
		t.Fatalf("unexpected playlist search: %+v", searchResp)
	}

	// Load playlist detail and preview tracks.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/playlist?id=collection_3_1532356915_1145_0", nil))
	if rec.Code != 200 {
		t.Fatalf("playlist detail code=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail struct {
		ID     string           `json:"id"`
		Name   string           `json:"name"`
		Count  int64            `json:"count"`
		Tracks []map[string]any `json:"tracks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != "collection_3_1532356915_1145_0" || detail.Name != "粤语老歌" || detail.Count != 1 || len(detail.Tracks) != 1 ||
		detail.Tracks[0]["hash"] != "abc123" || detail.Tracks[0]["album_audio_id"] != "32155307" {
		t.Fatalf("unexpected playlist detail: %+v", detail)
	}
	// Pagination: page 1 and page 2 with page_size=1.
	type pageResp struct {
		Page     int              `json:"page"`
		PageSize int              `json:"page_size"`
		HasMore  bool             `json:"has_more"`
		Tracks   []map[string]any `json:"tracks"`
	}
	for _, tc := range []struct {
		page      int
		hasMore   bool
		hash      string
		index     float64
		duration  float64
		beginJSON string
	}{
		{1, true, "abc123", 1, 324, ""},
		{2, false, "def456", 2, 300, ""},
	} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/playlist?id=collection_3_1532356915_1145_0&page="+strconv.Itoa(tc.page)+"&page_size=1", nil))
		if rec.Code != 200 {
			t.Fatalf("playlist page %d code=%d body=%s", tc.page, rec.Code, rec.Body.String())
		}
		var pr pageResp
		if err := json.Unmarshal(rec.Body.Bytes(), &pr); err != nil {
			t.Fatal(err)
		}
		if pr.Page != tc.page || pr.PageSize != 1 || pr.HasMore != tc.hasMore || len(pr.Tracks) != 1 ||
			pr.Tracks[0]["hash"] != tc.hash || pr.Tracks[0]["index"] != tc.index || pr.Tracks[0]["duration"] != tc.duration {
			t.Fatalf("unexpected playlist page %d: %+v", tc.page, pr)
		}
	}

	// Validation errors.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/playlists/search?q=", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty playlist search expected 400, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/playlist", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty playlist id expected 400, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/playlist/download", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty playlist download expected 400, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/playlist/download", strings.NewReader(`{"playlist_id":"collection_1","quality":"bad"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad quality expected 400, got %d", rec.Code)
	}

	// Start playlist download job (lyric omitted defaults to true).
	reqBody := `{"playlist_id":"https://www.kugou.com/share/collection_3_1532356915_1145_0","quality":"128","generate_playlist_file":true}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/playlist/download", strings.NewReader(reqBody)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("playlist download create code=%d body=%s", rec.Code, rec.Body.String())
	}
	var job guiJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil || job.ID == "" {
		t.Fatalf("decode playlist job: %v %s", err, rec.Body.String())
	}
	if job.Request.Type != "playlist" || job.Request.PlaylistID != "collection_3_1532356915_1145_0" || !job.Request.Lyric || !job.Request.GeneratePlaylistFile {
		t.Fatalf("unexpected job request: %+v", job.Request)
	}
	var final *guiJob
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/jobs/"+job.ID, nil))
		if rec.Code == 200 {
			var j guiJob
			json.Unmarshal(rec.Body.Bytes(), &j)
			if j.Status == "done" || j.Status == "partial" || j.Status == "error" {
				final = &j
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if final == nil {
		t.Fatal("playlist job did not finish in time")
	}
	if final.Status != "done" || final.Error != "" {
		t.Fatalf("playlist job status=%s error=%q logs=%v", final.Status, final.Error, final.Logs)
	}
	if final.Result["downloaded"] != float64(1) || final.Result["failed"] != float64(0) {
		t.Fatalf("unexpected playlist result: %+v", final.Result)
	}
	playlistDir := filepath.Join(outDir, "粤语老歌")
	for _, name := range []string{"BEYOND - 海阔天空.mp3", "BEYOND - 海阔天空.lrc"} {
		p := filepath.Join(playlistDir, name)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s: %v (result=%v)", p, err, final.Result)
		}
	}
	lrc, _ := os.ReadFile(filepath.Join(playlistDir, "BEYOND - 海阔天空.lrc"))
	if string(lrc) != lrcText {
		t.Fatalf("unexpected playlist lrc: %q", lrc)
	}
	audio, _ := os.ReadFile(filepath.Join(playlistDir, "BEYOND - 海阔天空.mp3"))
	if !bytes.Equal(audio, audioBytes) {
		t.Fatalf("unexpected playlist audio: %q", audio)
	}
	m3uPath := filepath.Join(playlistDir, "粤语老歌.m3u8")
	m3uData, err := os.ReadFile(m3uPath)
	if err != nil {
		t.Fatalf("expected m3u8 playlist file: %v", err)
	}
	m3uText := string(m3uData)
	if !strings.Contains(m3uText, "#EXTM3U") || !strings.Contains(m3uText, "#EXTINF:324,BEYOND - 海阔天空") || !strings.Contains(m3uText, "BEYOND - 海阔天空.mp3") {
		t.Fatalf("unexpected m3u8 content: %q", m3uText)
	}
	if final.Result["playlist_file"] != m3uPath {
		t.Fatalf("expected playlist_file in result, got %v", final.Result["playlist_file"])
	}
}

func TestNoArgsPrintsHelp(t *testing.T) {
	// Capture stdout from run() by temporarily redirecting os.Stdout.
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := run(context.Background(), nil)
	_ = w.Close()
	os.Stdout = old
	data, _ := io.ReadAll(r)
	_ = r.Close()
	if code != 0 || !strings.Contains(string(data), "Usage:") || !strings.Contains(string(data), "download-playlist") {
		t.Fatalf("no-arg run code=%d output=%q", code, string(data))
	}
}

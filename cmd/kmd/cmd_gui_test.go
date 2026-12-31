package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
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

func TestQRPNGDataURL(t *testing.T) {
	url := "https://h5.kugou.com/apps/loginQRCode/html/index.html?qrcode=KEY123"
	dataURL, err := qrPNGDataURL(url)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		t.Fatalf("unexpected data URL prefix: %q", dataURL[:min(len(dataURL), 40)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() < 100 || img.Bounds().Dy() < 100 {
		t.Fatalf("QR image too small: %v", img.Bounds())
	}
}

func newGUITestServer(t *testing.T, cfgPath string, outDir string, c *kugou.Client) *guiServer {
	t.Helper()
	a := &app{opts: globalOptions{ConfigPath: cfgPath}, client: c}
	srv, err := newGUIServer(a, outDir)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestGUIStatusSearchAndLoginQR(t *testing.T) {
	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	c.Session.Dfid = "dfid123"
	c.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		body := `{}`
		switch req.URL.Path {
		case "/v2/search/song":
			if req.URL.Query().Get("keyword") != "海阔天空" {
				t.Errorf("unexpected search query: %s", req.URL.RawQuery)
			}
			body = `{"status":1,"data":{"lists":[{"SongName":"海阔天空","SingerName":"BEYOND","AlbumName":"乐与怒","FileHash":"ABCDEF","AlbumID":"973001","MixSongID":"32155307","Duration":324,"Privilege":0,"ExtName":"mp3"}]}}`
		case "/v2/qrcode":
			body = `{"status":1,"data":{"qrcode":"KEY999"}}`
		case "/v2/get_userinfo_qrcode":
			body = `{"status":1,"data":{"status":4,"token":"QRTOKEN","userid":777}}`
		case "/v3/get_my_info":
			body = `{"status":1,"data":{"nickname":"tester","userid":777}}`
		case "/youth/v1/recharge/receive_vip_listen_song":
			body = `{"status":1,"data":{"award_vip_hour":24}}`
		case "/youth/v1/listen_song/upgrade_vip_reward":
			body = `{"status":1,"data":{"vip_type":5}}`
		default:
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
	outDir := t.TempDir()
	srv := newGUITestServer(t, c.ConfigPath, outDir, c)
	handler := srv.routes()

	// Status before login.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rec.Code != 200 {
		t.Fatalf("status code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var st map[string]any
	json.Unmarshal(rec.Body.Bytes(), &st)
	if st["logged_in"] != false || st["out_dir"] != outDir {
		t.Fatalf("unexpected status: %v", st)
	}

	// Search.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/search?q=%E6%B5%B7%E9%98%94%E5%A4%A9%E7%A9%BA", nil))
	if rec.Code != 200 {
		t.Fatalf("search code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var sr struct {
		Items []map[string]any `json:"items"`
	}
	json.Unmarshal(rec.Body.Bytes(), &sr)
	if len(sr.Items) != 1 || sr.Items[0]["name"] != "海阔天空" || sr.Items[0]["singer"] != "BEYOND" ||
		sr.Items[0]["hash"] != "abcdef" || sr.Items[0]["album_audio_id"] != "32155307" {
		t.Fatalf("unexpected search response: %+v", sr)
	}

	// QR key returns PNG data URL.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/login/qr-key", nil))
	if rec.Code != 200 {
		t.Fatalf("qr-key code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var qrResp map[string]any
	json.Unmarshal(rec.Body.Bytes(), &qrResp)
	if qrResp["key"] != "KEY999" || !strings.HasPrefix(kugou.AsString(qrResp["qr_data_url"]), "data:image/png;base64,") {
		t.Fatalf("unexpected qr key response: %v", qrResp)
	}

	// QR check completes login and saves session.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/login/qr-check?key=KEY999", nil))
	if rec.Code != 200 {
		t.Fatalf("qr-check code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var qc map[string]any
	json.Unmarshal(rec.Body.Bytes(), &qc)
	if qc["status"] != float64(4) || qc["logged_in"] != true {
		t.Fatalf("unexpected qr check response: %v", qc)
	}
	if c.Session.Token != "QRTOKEN" || c.Session.UserID != 777 {
		t.Fatalf("session not updated: %+v", c.Session)
	}
	reloaded, _ := kugou.LoadOrCreateSession(c.ConfigPath)
	if reloaded.Token != "QRTOKEN" || reloaded.UserID != 777 {
		t.Fatalf("session not persisted: %+v", reloaded)
	}
	deadline := time.Now().Add(3 * time.Second)
	for c.Session.LastVipClaimDay == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.Session.LastVipClaimDay != kugou.TodayVipDay(time.Now()) {
		t.Fatalf("auto daily VIP did not run: %q", c.Session.LastVipClaimDay)
	}

	// Status after login includes nickname.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	json.Unmarshal(rec.Body.Bytes(), &st)
	if st["logged_in"] != true || st["nickname"] != "tester" {
		t.Fatalf("unexpected logged-in status: %v", st)
	}
	vac, _ := st["vip_auto_claim"].(map[string]any)
	vres, _ := vac["result"].(map[string]any)
	if vres == nil || vres["claimed"] != true || vres["upgraded"] != true {
		t.Fatalf("unexpected vip_auto_claim status: %v", st["vip_auto_claim"])
	}

	// Index serves embedded HTML.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "KugouMusicDownloader") || !strings.Contains(rec.Body.String(), "/api/search") {
		t.Fatalf("unexpected index response: code=%d len=%d", rec.Code, rec.Body.Len())
	}
}

func TestGUIDownloadJobAllThreeAndStream(t *testing.T) {
	audioBytes := []byte("ID3-fake-audio-bytes-for-gui-job")
	mvBytes := []byte("fake-mp4-bytes")
	lrcText := "[ti:海阔天空]\n[00:00.00]今天我\n"
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/song.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write(audioBytes)
		case "/mv.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(mvBytes)
		default:
			http.NotFound(w, r)
		}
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
		case req.URL.Host == "lyrics.kugou.com" && req.URL.Path == "/v1/search":
			body = `{"status":200,"errcode":200,"keyword":"BEYOND - 海阔天空","proposal":"111","candidates":[{"id":"111","accesskey":"KEY111","song":"海阔天空","singer":"BEYOND","duration":324858,"contenttype":1}]}`
		case req.URL.Host == "lyrics.kugou.com" && req.URL.Path == "/download":
			payload, _ := json.Marshal(map[string]any{
				"status": 200, "error_code": 0, "fmt": "lrc", "contenttype": 1, "id": "111",
				"content": base64.StdEncoding.EncodeToString([]byte(lrcText)),
			})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(payload)), Request: req}, nil
		case req.URL.Path == "/v5/url":
			payload, _ := json.Marshal(map[string]any{
				"status": 1, "data": map[string]any{
					"url": media.URL + "/song.mp3", "fileSize": len(audioBytes), "bitRate": 128,
					"extName": "mp3", "quality": "128",
				},
			})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(payload)), Request: req}, nil
		case req.URL.Path == "/kmr/v1/audio/mv":
			body = `{"status":1,"data":[{"video_id":"60479","album_audio_id":"32155307","mv_name":"海阔天空","singer":"BEYOND","have_mp4":1,"duration":326000}]}`
		case req.URL.Path == "/v1/video":
			body = `{"status":1,"data":[{"video_id":"60479","video_name":"海阔天空","author_name":"BEYOND","ld_hash":"LDHASH","ld_filesize":14}]}`
		case req.URL.Path == "/v2/interface/index":
			payload, _ := json.Marshal(map[string]any{
				"status": 1, "data": map[string]any{
					"ldhash": map[string]any{"downurl": media.URL + "/mv.mp4", "filesize": len(mvBytes)},
				},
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

	// Stream proxy.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stream?hash=ABC123&album_id=973001&album_audio_id=32155307&quality=128", nil))
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), audioBytes) {
		t.Fatalf("stream failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("unexpected stream content-type: %q", ct)
	}

	// Create a job downloading song + lyric + MV.
	reqBody := `{"hash":"ABC123","album_id":"973001","album_audio_id":"32155307","name":"BEYOND - 海阔天空","quality":"128","song":true,"lyric":true,"mv":true}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/download", strings.NewReader(reqBody)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("download create code=%d body=%s", rec.Code, rec.Body.String())
	}
	var job guiJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil || job.ID == "" {
		t.Fatalf("decode job: %v %s", err, rec.Body.String())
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
		t.Fatal("job did not finish in time")
	}
	if final.Status != "done" || final.Error != "" {
		t.Fatalf("job status=%s error=%q logs=%v", final.Status, final.Error, final.Logs)
	}
	for _, name := range []string{"BEYOND - 海阔天空.mp3", "BEYOND - 海阔天空.lrc", "BEYOND - 海阔天空.mp4"} {
		p := filepath.Join(outDir, name)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s: %v (result=%v)", p, err, final.Result)
		}
	}
	lrc, _ := os.ReadFile(filepath.Join(outDir, "BEYOND - 海阔天空.lrc"))
	if string(lrc) != lrcText {
		t.Fatalf("unexpected lrc: %q", lrc)
	}
	mvData, _ := os.ReadFile(filepath.Join(outDir, "BEYOND - 海阔天空.mp4"))
	if !bytes.Equal(mvData, mvBytes) {
		t.Fatalf("unexpected mv bytes: %q", mvData)
	}
}

func TestGUIDownloadValidation(t *testing.T) {
	c, _ := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	srv := newGUITestServer(t, c.ConfigPath, t.TempDir(), c)
	handler := srv.routes()
	for _, body := range []string{
		`{}`,
		`{"hash":"abc","song":true,"mv":true}`,
		`{"hash":"abc","mv":true}`,
		`{"hash":"abc","quality":"bad","song":true}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/download", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: expected 400 got %d (%s)", body, rec.Code, rec.Body.String())
		}
	}
}

func TestGUITabbedPagesQualitySelectorAndSettingsDefault(t *testing.T) {
	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveQualityForConfig(c.ConfigPath, "flac"); err != nil {
		t.Fatal(err)
	}
	srv := newGUITestServer(t, c.ConfigPath, t.TempDir(), c)
	handler := srv.routes()

	// The GUI serves embedded tabs rather than stacked page sections.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 200 {
		t.Fatalf("index code=%d", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		`class="page-tabs"`, `id="page-search"`, `id="page-playlist"`, `id="page-jobs"`, `id="page-settings"`,
		`role="tabpanel"`, `id="qualitySelect"`, `data-page="search"`, `data-page="playlist"`, `data-page="jobs"`, `data-page="settings"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("GUI HTML missing %q", want)
		}
	}
	if strings.Contains(html, "prompt(") {
		t.Fatal("GUI HTML must not prompt for quality")
	}

	// Missing quality on a download request falls back to the saved setting.
	if got, err := srv.resolveDownloadQuality(""); err != nil || got != "flac" {
		t.Fatalf("default quality = %q, err=%v", got, err)
	}
	if got, err := srv.resolveDownloadQuality("320"); err != nil || got != "320" {
		t.Fatalf("explicit quality = %q, err=%v", got, err)
	}
	if _, err := srv.resolveDownloadQuality("bad"); err == nil {
		t.Fatal("expected invalid explicit quality error")
	}

	// Playlist jobs also inherit the saved setting when quality is omitted.
	c.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
	})}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/playlist/download", strings.NewReader(`{"playlist_id":"collection_3_1_2_0"}`)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("playlist download code=%d body=%s", rec.Code, rec.Body.String())
	}
	var job guiJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.Request.Quality != "flac" {
		t.Fatalf("playlist job quality = %q, want flac", job.Request.Quality)
	}
}

package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func encodeTestKRCForCLI(t *testing.T, plain []byte) []byte {
	t.Helper()
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	key := []byte{64, 71, 97, 119, 94, 50, 116, 71, 81, 54, 49, 45, 206, 210, 110, 105}
	out := append([]byte("krc1"), zbuf.Bytes()...)
	for i := 4; i < len(out); i++ {
		out[i] ^= key[(i-4)%len(key)]
	}
	return out
}

type cliRoundTrip func(*http.Request) (*http.Response, error)

func (f cliRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newLyricMockClient(t *testing.T, format string, krcPlain, lrcPlain []byte) (*kugou.Client, *[]string) {
	t.Helper()
	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{}
	enc := encodeTestKRCForCLI(t, krcPlain)
	c.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		seen = append(seen, req.URL.Host+req.URL.Path+"?"+req.URL.RawQuery)
		var body map[string]any
		switch req.URL.Path {
		case "/v1/search":
			body = map[string]any{
				"status": 200, "errcode": 200, "keyword": "BEYOND - 海阔天空", "proposal": "111",
				"candidates": []any{map[string]any{
					"id": "111", "accesskey": "KEY111", "song": "海阔天空", "singer": "BEYOND",
					"duration": 324858, "contenttype": 0,
				}},
			}
		case "/download":
			if req.URL.Query().Get("fmt") == "lrc" {
				body = map[string]any{
					"status": 200, "error_code": 0, "fmt": "lrc", "contenttype": 1, "id": "111",
					"content": base64.StdEncoding.EncodeToString(lrcPlain),
				}
			} else {
				body = map[string]any{
					"status": 200, "error_code": 0, "fmt": "krc", "contenttype": 0, "id": "111",
					"content": base64.StdEncoding.EncodeToString(enc),
				}
			}
		default:
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
		}
		raw, _ := json.Marshal(body)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(raw)), Request: req}, nil
	})}
	return c, &seen
}

func TestAttachLyricToDownloadKRCAndRaw(t *testing.T) {
	krcPlain := []byte("[ti:海阔天空]\n[0,500]<0,100,0>今<100,100,0>天\n")
	lrcPlain := []byte("[ti:海阔天空]\n[00:00.00]今天\n")
	c, seen := newLyricMockClient(t, "krc", krcPlain, lrcPlain)
	dir := t.TempDir()
	meta := songMeta{Hash: "ABC123", AlbumAudioID: "32155307", Name: "BEYOND - 海阔天空"}
	opts := downloadOptions{OutDir: dir, Msg: io.Discard, Quiet: true, Lyric: true, LyricFormat: "krc"}
	res := &downloadResult{Path: filepath.Join(dir, "song.mp3")}
	attachLyricToDownload(context.Background(), c, meta, opts, "BEYOND - 海阔天空", res)
	if res.LyricPath != filepath.Join(dir, "BEYOND - 海阔天空.lrc") {
		t.Fatalf("unexpected lyric path %q (note=%q)", res.LyricPath, res.Note)
	}
	got, err := os.ReadFile(res.LyricPath)
	if err != nil || !bytes.Equal(got, krcPlain) {
		t.Fatalf("unexpected lyric text: %q %v", got, err)
	}
	if len(*seen) < 2 || !strings.Contains((*seen)[0], "lyrics.kugou.com/v1/search") || !strings.Contains((*seen)[0], "hash=ABC123") || !strings.Contains((*seen)[0], "keyword=BEYOND+-+%E6%B5%B7%E9%98%94%E5%A4%A9%E7%A9%BA") {
		t.Fatalf("unexpected search request: %v", *seen)
	}
	if !strings.Contains((*seen)[1], "lyrics.kugou.com/download") || !strings.Contains((*seen)[1], "fmt=krc") || !strings.Contains((*seen)[1], "accesskey=KEY111") {
		t.Fatalf("unexpected download request: %v", *seen)
	}

	// Raw mode keeps the encrypted .krc bytes.
	opts.LyricRaw = true
	res2 := &downloadResult{Path: res.Path}
	attachLyricToDownload(context.Background(), c, meta, opts, "raw-song", res2)
	if res2.LyricPath != filepath.Join(dir, "raw-song.krc") {
		t.Fatalf("unexpected raw lyric path %q", res2.LyricPath)
	}
	raw, err := os.ReadFile(res2.LyricPath)
	if err != nil || !bytes.HasPrefix(raw, []byte("krc1")) {
		t.Fatalf("raw lyric not KRC: %v", err)
	}
}

func TestAttachLyricToDownloadLRCAndFailure(t *testing.T) {
	lrcPlain := []byte("[ti:海阔天空]\n[00:00.00]今天\n")
	c, seen := newLyricMockClient(t, "lrc", nil, lrcPlain)
	dir := t.TempDir()
	meta := songMeta{Hash: "ABC123", Name: "BEYOND - 海阔天空"}
	opts := downloadOptions{OutDir: dir, Msg: io.Discard, Quiet: true, Lyric: true, LyricFormat: "lrc"}
	res := &downloadResult{Path: filepath.Join(dir, "song.mp3")}
	attachLyricToDownload(context.Background(), c, meta, opts, "song base", res)
	if res.LyricPath != filepath.Join(dir, "song base.lrc") {
		t.Fatalf("unexpected lyric path %q (note=%q)", res.LyricPath, res.Note)
	}
	got, _ := os.ReadFile(res.LyricPath)
	if !bytes.Equal(got, lrcPlain) {
		t.Fatalf("unexpected lrc text: %q", got)
	}
	if len(*seen) < 2 || !strings.Contains((*seen)[1], "fmt=lrc") {
		t.Fatalf("expected lrc request: %v", *seen)
	}

	// When disabled, nothing happens.
	c2, _ := newLyricMockClient(t, "lrc", nil, lrcPlain)
	resDisabled := &downloadResult{Path: "x"}
	attachLyricToDownload(context.Background(), c2, meta, downloadOptions{OutDir: dir}, "x", resDisabled)
	if resDisabled.LyricPath != "" {
		t.Fatal("lyric should not attach when disabled")
	}

	// Failure is non-fatal and recorded in Note.
	cFail, _ := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	cFail.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"status":200,"errcode":200,"candidates":[]}`)), Request: req}, nil
	})}
	resFail := &downloadResult{Path: "x"}
	attachLyricToDownload(context.Background(), cFail, meta, opts, "x", resFail)
	if resFail.LyricPath != "" || !strings.Contains(resFail.Note, "lyric failed") {
		t.Fatalf("expected non-fatal lyric failure, got %+v", resFail)
	}
}

func TestDecryptKRCFileTo(t *testing.T) {
	plain := []byte("[ti:test]\n[00:00.00]hello\n")
	dir := t.TempDir()
	src := filepath.Join(dir, "song.krc")
	if err := os.WriteFile(src, encodeTestKRCForCLI(t, plain), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "out")
	dst, err := decryptKRCFileTo(src, outDir)
	if err != nil {
		t.Fatal(err)
	}
	if dst != filepath.Join(outDir, "song.lrc") {
		t.Fatalf("unexpected dst: %s", dst)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, plain) {
		t.Fatalf("unexpected content: %q", got)
	}
	// Second run creates a unique path.
	dst2, err := decryptKRCFileTo(src, outDir)
	if err != nil || dst2 == dst {
		t.Fatalf("expected unique dst, got %q %v", dst2, err)
	}
	// Non-KRC file yields ErrNotKRC.
	bad := filepath.Join(dir, "bad.krc")
	os.WriteFile(bad, []byte("not krc"), 0o644)
	if _, err := decryptKRCFileTo(bad, outDir); err == nil {
		t.Fatal("expected error for non-KRC")
	}
}

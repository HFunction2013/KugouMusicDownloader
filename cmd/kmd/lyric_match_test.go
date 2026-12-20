package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

type lyricSearchCall struct {
	keyword      string
	hash         string
	albumAudioID string
	duration     string
}

func newLyricMatchClient(t *testing.T, search func(lyricSearchCall) map[string]any, extra func(*http.Request) (map[string]any, bool)) (*kugou.Client, *[]lyricSearchCall) {
	t.Helper()
	c, err := kugou.NewClient(filepath.Join(t.TempDir(), "config.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	calls := []lyricSearchCall{}
	c.HTTP = &http.Client{Transport: cliRoundTrip(func(req *http.Request) (*http.Response, error) {
		var body map[string]any
		if req.URL.Path == "/v1/search" && req.URL.Host == "lyrics.kugou.com" {
			q := req.URL.Query()
			call := lyricSearchCall{
				keyword: q.Get("keyword"), hash: q.Get("hash"),
				albumAudioID: q.Get("album_audio_id"), duration: q.Get("duration"),
			}
			if call.albumAudioID == "0" {
				call.albumAudioID = ""
			}
			if call.duration == "0" {
				call.duration = ""
			}
			mu.Lock()
			calls = append(calls, call)
			mu.Unlock()
			body = search(call)
		} else if extra != nil {
			var ok bool
			body, ok = extra(req)
			if !ok {
				return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
			}
		} else {
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
		}
		raw, _ := json.Marshal(body)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(raw)), Request: req}, nil
	})}
	return c, &calls
}

func lyricCandidatesResponse(cands ...map[string]any) map[string]any {
	items := make([]any, 0, len(cands))
	proposal := ""
	for _, c := range cands {
		items = append(items, c)
		if proposal == "" {
			proposal, _ = c["id"].(string)
		}
	}
	return map[string]any{"status": 200, "errcode": 200, "proposal": proposal, "candidates": items}
}

func TestResolveLyricCandidateForSongRejectsMismatchAndFallsBack(t *testing.T) {
	c, calls := newLyricMatchClient(t, func(call lyricSearchCall) map[string]any {
		if call.albumAudioID != "" || call.hash != "" {
			return lyricCandidatesResponse(map[string]any{
				"id": "wrong", "accesskey": "WRONGKEY", "singer": "The Temptations", "song": "My Girl", "duration": 175255,
			})
		}
		return lyricCandidatesResponse(map[string]any{
			"id": "right", "accesskey": "RIGHTKEY", "singer": "解忧草", "song": "梨花颂", "duration": 236930,
		})
	}, nil)

	cand, err := resolveLyricCandidateForSong(context.Background(), c, lyricLookup{
		Keyword: "解忧草 - 梨花颂", Song: "梨花颂", Singer: "解忧草",
		Hash: "39BF9BA987D68769C56321A053F484C4", AlbumAudioID: 249351438, Duration: 236000,
	})
	if err != nil {
		t.Fatalf("resolve lyric: %v", err)
	}
	if cand.ID != "right" || cand.AccessKey != "RIGHTKEY" {
		t.Fatalf("unexpected candidate: %+v", cand)
	}
	if len(*calls) < 2 {
		t.Fatalf("expected fallback searches, got %d calls", len(*calls))
	}
	if (*calls)[0].albumAudioID != "249351438" || (*calls)[0].hash == "" {
		t.Fatalf("first attempt should use full metadata, got %+v", (*calls)[0])
	}
	last := (*calls)[len(*calls)-1]
	if last.hash != "" || last.albumAudioID != "" {
		t.Fatalf("expected keyword-only fallback, got %+v", last)
	}
}

func TestResolveLyricCandidateForSongRetriesWhenFullQueryEmpty(t *testing.T) {
	c, calls := newLyricMatchClient(t, func(call lyricSearchCall) map[string]any {
		if call.hash != "" || call.albumAudioID != "" {
			return lyricCandidatesResponse()
		}
		return lyricCandidatesResponse(map[string]any{
			"id": "ok1", "accesskey": "KEY1", "singer": "Westlife", "song": "Seasons In the Sun", "duration": 248279,
		})
	}, nil)

	cand, err := resolveLyricCandidateForSong(context.Background(), c, lyricLookup{
		Keyword: "Westlife - Seasons in the Sun", Song: "Seasons in the Sun", Singer: "Westlife",
		Hash: "C7501C1D6CD9792742145BE4695A130B", AlbumAudioID: 32016024, Duration: 248163,
	})
	if err != nil {
		t.Fatalf("resolve lyric: %v", err)
	}
	if cand.ID != "ok1" {
		t.Fatalf("unexpected candidate: %+v", cand)
	}
	if len(*calls) < 2 {
		t.Fatal("expected keyword-only retry after empty full query")
	}
}

func TestResolveLyricCandidateForSongNeverReturnsUnrelatedOnlyCandidate(t *testing.T) {
	c, _ := newLyricMatchClient(t, func(call lyricSearchCall) map[string]any {
		return lyricCandidatesResponse(map[string]any{
			"id": "piano", "accesskey": "KEY", "singer": "arkady sevidov", "song": "The Seasons Op. 37b: June - Barcarole", "duration": 320317,
		})
	}, nil)

	cand, err := resolveLyricCandidateForSong(context.Background(), c, lyricLookup{
		Keyword: "Richard Clayderman - Für Elise (致爱丽丝)", Song: "Für Elise (致爱丽丝)", Singer: "Richard Clayderman",
		Hash: "AAAA", AlbumAudioID: 123, Duration: 151196,
	})
	if err == nil || cand != nil {
		t.Fatalf("expected mismatch rejection, got cand=%+v err=%v", cand, err)
	}
	if !strings.Contains(err.Error(), "no lyric candidate matched") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAttachLyricRejectsMismatchedCandidateWithoutWritingFile(t *testing.T) {
	c, _ := newLyricMatchClient(t, func(call lyricSearchCall) map[string]any {
		return lyricCandidatesResponse(map[string]any{
			"id": "wrong", "accesskey": "WRONGKEY", "singer": "The Temptations", "song": "My Girl", "duration": 175255,
		})
	}, func(req *http.Request) (map[string]any, bool) {
		if req.URL.Path == "/download" {
			return map[string]any{
				"status": 200, "fmt": "lrc", "id": "wrong",
				"content": base64.StdEncoding.EncodeToString([]byte("[00:00.00]wrong song lyric\n")),
			}, true
		}
		return nil, false
	})
	dir := t.TempDir()
	meta := songMeta{
		Hash: "39BF9BA987D68769C56321A053F484C4", AlbumAudioID: "249351438",
		Name: "解忧草 - 梨花颂", SongName: "梨花颂", Singer: "解忧草", Duration: 236000,
	}
	res := &downloadResult{Path: filepath.Join(dir, "解忧草 - 梨花颂.mp3")}
	attachLyricToDownload(context.Background(), c, meta, downloadOptions{
		OutDir: dir, Msg: io.Discard, Quiet: true, Lyric: true, LyricFormat: "lrc",
	}, "解忧草 - 梨花颂", res)
	if res.LyricPath != "" {
		t.Fatalf("mismatched lyric should not be saved: %s", res.LyricPath)
	}
	if !strings.Contains(res.Note, "lyric failed") {
		t.Fatalf("expected failure note, got %q", res.Note)
	}
}

func TestLyricTitleAndSingerMatching(t *testing.T) {
	for _, tc := range []struct {
		expected, got string
		want          bool
	}{
		{"Seasons in the Sun", "Seasons In the Sun", true},
		{"God Is a Girl (Album Version)", "God Is a Girl", true},
		{"春庭雪 (DJ赵允哲、DJMag版)", "春庭雪", true},
		{"風のとおり道 (风之通道)", "风之通道", true},
		{"辞·九门回忆", "辞九门回忆", true},
		{"梨花颂", "My Girl", false},
		{"Für Elise (致爱丽丝)", "The Seasons Op. 37b: June - Barcarole", false},
	} {
		if got, _ := lyricTitleMatches(tc.expected, tc.got); got != tc.want {
			t.Errorf("title %q vs %q: got %v want %v", tc.expected, tc.got, got, tc.want)
		}
	}
	for _, tc := range []struct {
		expected, got string
		want          bool
	}{
		{"红叶、解忧草", "解忧草、红叶", true},
		{"邓寓君(等什么君)", "邓寓君", true},
		{"闻人听書_", "闻人听書_", true},
		{"解忧草", "The Temptations", false},
	} {
		if got, _ := lyricSingerMatches(tc.expected, tc.got); got != tc.want {
			t.Errorf("singer %q vs %q: got %v want %v", tc.expected, tc.got, got, tc.want)
		}
	}
}

func TestResolveSongFields(t *testing.T) {
	song, singer := resolveSongFields("BEYOND - 海阔天空", "", "", "ABC")
	if song != "海阔天空" || singer != "BEYOND" {
		t.Fatalf("unexpected fields: %q %q", song, singer)
	}
	song, singer = resolveSongFields("海阔天空", "BEYOND", "海阔天空", "ABC")
	if song != "海阔天空" || singer != "BEYOND" {
		t.Fatalf("unexpected fields: %q %q", song, singer)
	}
	song, singer = resolveSongFields("ABC", "", "", "ABC")
	if song != "" || singer != "" {
		t.Fatalf("hash name should not become a title: %q %q", song, singer)
	}
}

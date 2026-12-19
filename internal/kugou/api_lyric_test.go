package kugou

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
)

func encodeTestKRCForKugou(t *testing.T, plain []byte) []byte {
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

func TestLyricSearchRequestAndParse(t *testing.T) {
	var gotPath string
	var gotQuery map[string]string
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		gotPath = req.URL.Host + req.URL.Path
		gotQuery = map[string]string{}
		for k := range req.URL.Query() {
			gotQuery[k] = req.URL.Query().Get(k)
		}
		return 200, `{"status":200,"errcode":200,"keyword":"BEYOND - 海阔天空","proposal":"347456961","candidates":[{"id":"347456961","accesskey":"F0CE","singer":"BEYOND","song":"海阔天空","duration":324858,"language":"粤语","product_from":"官方推荐歌词","krctype":1,"contenttype":0,"content_format":3,"score":60}],"ugccandidates":[{"id":"999","accesskey":"UGCKEY","singer":"fan","song":"cover","duration":1000}]}`, nil
	})
	resp, err := c.LyricSearch(context.Background(), LyricSearchParams{
		Keyword: "BEYOND 海阔天空", Hash: "C41E80A18D1448FA47086372999C7F43", AlbumAudioID: 32155307, Duration: 326000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "lyrics.kugou.com/v1/search" {
		t.Fatalf("unexpected host/path: %s", gotPath)
	}
	for k, want := range map[string]string{
		"appid": "3116", "clientver": "11440", "keyword": "BEYOND 海阔天空",
		"hash": "C41E80A18D1448FA47086372999C7F43", "album_audio_id": "32155307",
		"duration": "326000", "lrctxt": "1", "man": "no",
	} {
		if gotQuery[k] != want {
			t.Errorf("query %s=%q want %q", k, gotQuery[k], want)
		}
	}
	if gotQuery["signature"] == "" {
		t.Error("lyric search must include an Android signature")
	}
	// Signature is computed over the request params only.
	params := Params{}
	for k, v := range gotQuery {
		if k != "signature" {
			params[k] = v
		}
	}
	if want := SignatureAndroidParams(map[string]any(params), ""); gotQuery["signature"] != want {
		t.Errorf("lyric search signature mismatch: got %s want %s", gotQuery["signature"], want)
	}
	for _, absent := range []string{"dfid", "mid", "uuid", "clienttime", "token"} {
		if _, ok := gotQuery[absent]; ok {
			t.Errorf("param %s should not be sent on lyric search", absent)
		}
	}
	res := ParseLyricSearch(resp)
	if res.Keyword != "BEYOND - 海阔天空" || res.Proposal != "347456961" || len(res.Candidates) != 1 || len(res.UGCCandidates) != 1 {
		t.Fatalf("unexpected parsed result: %+v", res)
	}
	cand := res.Candidates[0]
	if cand.ID != "347456961" || cand.AccessKey != "F0CE" || cand.Song != "海阔天空" || cand.Singer != "BEYOND" ||
		cand.Duration != 324858 || cand.Language != "粤语" || cand.KRCType != 1 || cand.ContentType != 0 || cand.Score != 60 {
		t.Fatalf("unexpected candidate: %+v", cand)
	}
	if PickLyricCandidate(res, "") != &res.Candidates[0] {
		t.Fatal("proposal candidate not picked")
	}
	if PickLyricCandidate(res, "999") != &res.UGCCandidates[0] {
		t.Fatal("explicit UGC candidate not picked")
	}
	if PickLyricCandidate(res, "missing") != nil {
		t.Fatal("missing explicit id should return nil")
	}
}

func TestLyricSearchEmptyResponseError(t *testing.T) {
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		h := http.Header{}
		h.Set("x-kg-errcode", "20010")
		return 200, ``, h
	})
	_, err := c.LyricSearch(context.Background(), LyricSearchParams{Keyword: "", Hash: "abc"})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("20010")) {
		t.Fatalf("expected errcode 20010 error, got %v", err)
	}
}

func TestLyricDownloadKRCAndLRC(t *testing.T) {
	plainKRC := []byte("[ti:海阔天空]\n[ar:BEYOND]\n[00:19.34]今天我\n")
	enc := encodeTestKRCForKugou(t, plainKRC)
	plainLRC := []byte("[ti:海阔天空]\r\n[00:19.34]今天我\r\n")
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		if req.URL.Host != "lyrics.kugou.com" || req.URL.Path != "/download" {
			t.Errorf("unexpected url: %s", req.URL)
		}
		q := req.URL.Query()
		if q.Get("ver") != "1" || q.Get("client") != "android" || q.Get("id") != "347456961" ||
			q.Get("accesskey") != "F0CE" || q.Get("charset") != "utf8" {
			t.Errorf("unexpected query: %s", req.URL.RawQuery)
		}
		if q.Get("dfid") != "dfid123" || q.Get("appid") != "3116" || q.Get("clientver") != "11440" {
			t.Errorf("missing default params: %s", req.URL.RawQuery)
		}
		if q.Get("signature") == "" || q.Get("clienttime") == "" {
			t.Errorf("missing signature/clienttime: %s", req.URL.RawQuery)
		}
		if q.Get("fmt") == "krc" {
			payload, _ := json.Marshal(map[string]any{
				"status": 200, "error_code": 0, "info": "OK", "fmt": "krc",
				"contenttype": 0, "charset": "", "id": "347456961",
				"content": base64.StdEncoding.EncodeToString(enc),
			})
			return 200, string(payload), nil
		}
		payload, _ := json.Marshal(map[string]any{
			"status": 200, "error_code": 0, "info": "OK", "fmt": "lrc",
			"contenttype": 1, "id": "347456961",
			"content": base64.StdEncoding.EncodeToString(plainLRC),
		})
		return 200, string(payload), nil
	})
	c.Session.Dfid = "dfid123"
	resp, err := c.LyricDownload(context.Background(), "347456961", "F0CE", "krc")
	if err != nil {
		t.Fatal(err)
	}
	lc, err := ParseLyricDownload(resp, "krc")
	if err != nil {
		t.Fatal(err)
	}
	if !lc.Decrypted || !bytes.Equal(lc.Text, plainKRC) || !bytes.Equal(lc.Raw, enc) || lc.Format != "krc" || lc.ContentType != 0 {
		t.Fatalf("unexpected KRC lyric content: %+v", lc)
	}
	resp2, err := c.LyricDownload(context.Background(), "347456961", "F0CE", "lrc")
	if err != nil {
		t.Fatal(err)
	}
	lc2, err := ParseLyricDownload(resp2, "lrc")
	if err != nil {
		t.Fatal(err)
	}
	if lc2.Decrypted || !bytes.Equal(lc2.Text, plainLRC) || lc2.Format != "lrc" || lc2.ContentType != 1 {
		t.Fatalf("unexpected LRC lyric content: %+v", lc2)
	}
}

func TestParseLyricDownloadErrors(t *testing.T) {
	if _, err := ParseLyricDownload(&Response{Body: map[string]any{}}, "krc"); err == nil {
		t.Fatal("expected empty content error")
	}
	if _, err := ParseLyricDownload(&Response{Body: map[string]any{"content": "not-base64!!!"}}, "lrc"); err == nil {
		t.Fatal("expected base64 error")
	}
	if _, err := ParseLyricDownload(&Response{Body: map[string]any{"content": base64.StdEncoding.EncodeToString([]byte("plain")), "fmt": "krc", "contenttype": json.Number("0")}}, "krc"); err == nil {
		t.Fatal("expected missing krc magic error")
	}
}

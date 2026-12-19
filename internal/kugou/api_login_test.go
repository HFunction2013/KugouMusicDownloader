package kugou

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTestClient(t *testing.T, handler func(c *Client, req *http.Request, body []byte) (int, string, http.Header)) (*Client, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	c, err := NewClient(path, false)
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body []byte
		if req.Body != nil {
			body, _ = io.ReadAll(req.Body)
		}
		status, respBody, hdr := handler(c, req, body)
		if hdr == nil {
			hdr = http.Header{}
		}
		return &http.Response{
			StatusCode: status,
			Header:     hdr,
			Body:       io.NopCloser(bytes.NewReader([]byte(respBody))),
			Request:    req,
		}, nil
	})}
	return c, path
}

func decodeBodyMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode body: %v (%s)", err, body)
	}
	return m
}

func TestRequestDefaultParamsAndSignature(t *testing.T) {
	var gotReq *http.Request
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		gotReq = req
		return 200, `{"status":1,"error_code":0,"data":{"ok":true}}`, nil
	})
	c.Session.Dfid = "dfid123"
	c.Session.Token = "tok"
	c.Session.UserID = 42
	resp, err := c.Request(context.Background(), RequestOptions{
		Method:  "GET",
		URL:     "/test/path",
		Params:  Params{"keyword": "hello", "page": 1},
		Headers: map[string]string{"x-router": "example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body["status"] == nil {
		t.Fatal("missing parsed body")
	}
	q := gotReq.URL.Query()
	for k, want := range map[string]string{
		"dfid": "dfid123", "mid": c.Session.MID, "uuid": "-", "appid": "3116",
		"clientver": "11440", "keyword": "hello", "page": "1", "token": "tok", "userid": "42",
	} {
		if q.Get(k) != want {
			t.Errorf("param %s = %q, want %q", k, q.Get(k), want)
		}
	}
	if q.Get("clienttime") == "" || q.Get("signature") == "" {
		t.Fatal("missing clienttime/signature")
	}
	if gotReq.Header.Get("mid") != c.Session.MID || gotReq.Header.Get("dfid") != "dfid123" || gotReq.Header.Get("x-router") != "example.com" {
		t.Fatalf("unexpected headers: %v", gotReq.Header)
	}
	if gotReq.Header.Get("User-Agent") != DefaultUserAgent {
		t.Fatalf("unexpected UA: %s", gotReq.Header.Get("User-Agent"))
	}
	// Verify signature matches manual recomputation over received params.
	params := Params{}
	for k, vs := range q {
		if k == "signature" {
			continue
		}
		params[k] = vs[0]
	}
	if want := SignatureAndroidParams(map[string]any(params), ""); q.Get("signature") != want {
		t.Fatalf("signature mismatch: got %s want %s", q.Get("signature"), want)
	}
}

func TestRequestWebSignatureAndErrors(t *testing.T) {
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		switch req.URL.Path {
		case "/web":
			return 200, `{"status":1,"data":{"x":1}}`, nil
		case "/err":
			return 200, `{"status":0,"error_code":20028,"error":"本次请求需要验证！","errcode":20028}`, nil
		case "/http":
			return 502, `bad gateway`, nil
		}
		return 404, `{}`, nil
	})
	resp, err := c.Request(context.Background(), RequestOptions{Method: "GET", URL: "/web", EncryptType: "web", Params: Params{"q": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body == nil {
		t.Fatal("expected body")
	}
	_, err = c.Request(context.Background(), RequestOptions{Method: "GET", URL: "/err"})
	if err == nil {
		t.Fatal("expected API error")
	}
	if !strings.Contains(err.Error(), "20028") && !strings.Contains(err.Error(), "验证") {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = c.Request(context.Background(), RequestOptions{Method: "GET", URL: "/http"})
	if err == nil || !strings.Contains(err.Error(), "http 502") {
		t.Fatalf("unexpected http error: %v", err)
	}
}

func TestQRLoginFlow(t *testing.T) {
	checks := 0
	c, cfgPath := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		q := req.URL.Query()
		switch req.URL.Path {
		case "/v2/qrcode":
			if q.Get("encryptType") != "" {
				t.Errorf("encryptType should not be a query param")
			}
			if q.Get("appid") != "1001" || q.Get("plat") != "4" || q.Get("srcappid") != "2919" {
				t.Errorf("unexpected qr key params: %s", req.URL.RawQuery)
			}
			if !strings.Contains(q.Get("qrcode_txt"), "appid=3116") {
				t.Errorf("unexpected qrcode_txt: %s", q.Get("qrcode_txt"))
			}
			if q.Get("signature") == "" {
				t.Error("missing web signature")
			}
			return 200, `{"status":1,"data":{"qrcode":"KEY123"}}`, nil
		case "/v2/get_userinfo_qrcode":
			checks++
			if q.Get("qrcode") != "KEY123" || q.Get("appid") != "3116" {
				t.Errorf("unexpected qr check params: %s", req.URL.RawQuery)
			}
			if checks == 1 {
				return 200, `{"status":1,"data":{"status":1}}`, nil
			}
			return 200, `{"status":1,"data":{"status":4,"token":"QRTOKEN","userid":777}}`, nil
		}
		return 404, `{}`, nil
	})
	ctx := context.Background()
	qr, err := c.LoginQRKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if qr.Key != "KEY123" || qr.URL != "https://h5.kugou.com/apps/loginQRCode/html/index.html?qrcode=KEY123" {
		t.Fatalf("unexpected QR result: %+v", qr)
	}
	res, err := c.LoginQRCheck(ctx, qr.Key)
	if err != nil || res.Status != 1 {
		t.Fatalf("first check: %+v %v", res, err)
	}
	res, err = c.LoginQRCheck(ctx, qr.Key)
	if err != nil || res.Status != 4 || res.Token != "QRTOKEN" || res.UserID != 777 {
		t.Fatalf("second check: %+v %v", res, err)
	}
	if c.Session.Token != "QRTOKEN" || c.Session.UserID != 777 {
		t.Fatalf("session not updated: %+v", c.Session)
	}
	reloaded, err := LoadOrCreateSession(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Token != "QRTOKEN" || reloaded.UserID != 777 {
		t.Fatalf("session not persisted: %+v", reloaded)
	}
}

func TestLoginCellphoneFlow(t *testing.T) {
	c, cfgPath := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		if req.URL.Host != "loginserviceretry.kugou.com" || req.URL.Path != "/v7/login_by_verifycode" {
			t.Errorf("unexpected url: %s", req.URL)
		}
		if req.Header.Get("support-calm") != "1" {
			t.Error("missing support-calm header")
		}
		if !strings.Contains(req.Header.Get("User-Agent"), "LOGIN-wifi") {
			t.Errorf("unexpected UA: %s", req.Header.Get("User-Agent"))
		}
		m := decodeBodyMap(t, body)
		if AsString(m["plat"]) != "1" || AsString(m["support_multi"]) != "1" || AsString(m["mobile"]) != "13*****0" {
			t.Errorf("unexpected body: %s", body)
		}
		if AsString(m["dfid"]) != "dfid123" || AsString(m["dev"]) != c.Session.Dev || AsString(m["gitversion"]) != "5f0b7c4" {
			t.Errorf("unexpected lite fields: %s", body)
		}
		dateTime := AsInt64(m["clienttime_ms"])
		if AsString(m["key"]) != SignParamsKey(fmt.Sprintf("%d", dateTime)) {
			t.Errorf("key mismatch")
		}
		// Decrypt t1/t2 using fixed keys/ivs (not md5-derived).
		t1, err := CryptoAesDecryptHexWithIV(AsString(m["t1"]), liteCellphoneT1Key, liteCellphoneT1IV)
		if err != nil || string(t1) != fmt.Sprintf("|%d", dateTime) {
			t.Errorf("t1 decrypt: %q %v", t1, err)
		}
		t2, err := CryptoAesDecryptHexWithIV(AsString(m["t2"]), liteCellphoneT2Key, liteCellphoneT2IV)
		if err != nil || !strings.HasPrefix(string(t2), c.Session.GUID+"|0f607264fc6318a92b9e13c65db7cd3c|") {
			t.Errorf("t2 decrypt: %q %v", t2, err)
		}
		if req.URL.Query().Get("signature") == "" {
			t.Error("missing android signature")
		}
		return 200, `{"status":1,"data":{"token":"PHONETOKEN","userid":12345,"vip_type":5,"vip_token":"VIPTOK","t1":"NEWT1","nickname":"tester"}}`, nil
	})
	c.Session.Dfid = "dfid123"
	_, data, err := c.LoginCellphone(context.Background(), "13800138000", "123456", 0)
	if err != nil {
		t.Fatal(err)
	}
	if AsString(data["nickname"]) != "tester" {
		t.Fatalf("unexpected data: %v", data)
	}
	if c.Session.Token != "PHONETOKEN" || c.Session.UserID != 12345 || c.Session.VipType != 5 || c.Session.VipToken != "VIPTOK" || c.Session.T1 != "NEWT1" {
		t.Fatalf("session not updated: %+v", c.Session)
	}
	reloaded, _ := LoadOrCreateSession(cfgPath)
	if reloaded.Token != "PHONETOKEN" || reloaded.UserID != 12345 {
		t.Fatalf("session not persisted: %+v", reloaded)
	}
}

func TestRefreshTokenFlow(t *testing.T) {
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		if req.URL.Host != "login.user.kugou.com" || req.URL.Path != "/v5/login_by_token" {
			t.Errorf("unexpected url: %s", req.URL)
		}
		m := decodeBodyMap(t, body)
		for _, k := range []string{"dfid", "p3", "plat", "t1", "t2", "t3", "pk", "params", "userid", "clienttime_ms", "dev"} {
			if _, ok := m[k]; !ok {
				t.Errorf("missing field %s in %s", k, body)
			}
		}
		if AsString(m["userid"]) != "12345" || AsString(m["dfid"]) != "dfid123" {
			t.Errorf("unexpected values: %s", body)
		}
		p3, err := CryptoAesDecryptHexWithIV(AsString(m["p3"]), liteLoginTokenKey, liteLoginTokenIV)
		if err != nil {
			t.Fatalf("decrypt p3: %v", err)
		}
		var p3m map[string]any
		json.Unmarshal(p3, &p3m)
		if p3m["token"] != "OLDTOKEN" {
			t.Errorf("p3 payload: %s", p3)
		}
		return 200, `{"status":1,"data":{"token":"NEWTOKEN","userid":12345,"vip_type":1,"vip_token":"V2","t1":"T1NEW"}}`, nil
	})
	c.Session.Token = "OLDTOKEN"
	c.Session.UserID = 12345
	c.Session.Dfid = "dfid123"
	c.Session.T1 = "OLDT1"
	if _, _, err := c.RefreshToken(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.Session.Token != "NEWTOKEN" || c.Session.T1 != "T1NEW" || c.Session.VipToken != "V2" {
		t.Fatalf("session not updated: %+v", c.Session)
	}
}

func TestUserVerifyAndSongURLAuthMerge(t *testing.T) {
	var authCall, urlCall bool
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		q := req.URL.Query()
		switch req.URL.Path {
		case "/v1/user_verify":
			if req.Header.Get("x-router") != "trackercdngz.kugou.com" || q.Get("module_id") != "51" {
				t.Errorf("unexpected verify request: %s %v", req.URL, req.Header)
			}
			return 200, `{"status":1,"data":{"auth":"AUTH1"}}`, nil
		case "/v1/authorization":
			authCall = true
			if q.Get("authorization") != "AUTH1" || q.Get("module_id") != "51" || q.Get("album_audio_id") != "32155307" || q.Get("clientver") != "11561" || q.Get("hash") != "abc123" {
				t.Errorf("unexpected auth params: %s", req.URL.RawQuery)
			}
			return 200, `{"status":1,"data":{"auth":"TRACKAUTH","open_time":"1700000000"}}`, nil
		case "/tracker/v5/url":
			urlCall = true
			for k, want := range map[string]string{
				"auth": "TRACKAUTH", "open_time": "1700000000", "need_ogg": "1", "quality": "320",
				"album_audio_id": "32155307", "album_id": "973001", "module_id": "51", "hash": "abc123",
				"clientver": "11561", "page_id": "967177915",
			} {
				if q.Get(k) != want {
					t.Errorf("param %s = %q want %q", k, q.Get(k), want)
				}
			}
			if q.Get("key") == "" || q.Get("signature") == "" {
				t.Errorf("missing key/signature: %s", req.URL.RawQuery)
			}
			wantKey := SignKey("abc123", c.Session.MID, "12345", "3116")
			if q.Get("key") != wantKey {
				t.Errorf("key mismatch: %s want %s", q.Get("key"), wantKey)
			}
			return 200, `{"status":1,"data":{"url":"http://cdn.example.com/a.ogg","backup_url":["http://b.example.com/a.ogg"],"fileSize":1234567,"bitRate":320,"extName":"ogg","quality":"320"}}`, nil
		}
		return 404, `{}`, nil
	})
	c.Session.Token = "TOK"
	c.Session.UserID = 12345
	c.Session.Dfid = "dfid123"
	res, err := c.SongURLAuthMerge(context.Background(), "ABC123", "973001", "32155307", "320")
	if err != nil {
		t.Fatal(err)
	}
	if !authCall || !urlCall {
		t.Fatal("expected auth and url calls")
	}
	if c.Session.Auth != "AUTH1" {
		t.Fatalf("auth not saved: %q", c.Session.Auth)
	}
	if res.URL != "http://cdn.example.com/a.ogg" || res.ExtName != "ogg" || res.FileSize != 1234567 || res.BitRate != 320 || len(res.BackupURLs) != 1 {
		t.Fatalf("unexpected url result: %+v", res)
	}
}

func TestExtractSongURLShapes(t *testing.T) {
	// Top-level legacy shape.
	resp := &Response{Body: map[string]any{"status": json.Number("1"), "url": "http://a/1.mp3", "backup_url": []any{"http://b/1.mp3"}, "fileSize": json.Number("1234567")}}
	res, err := ExtractSongURL(resp)
	if err != nil || res.URL != "http://a/1.mp3" || len(res.BackupURLs) != 1 || res.SuspectedTrial {
		t.Fatalf("legacy shape: %+v %v", res, err)
	}
	// data array shape with relative/empty noise.
	resp2 := &Response{Body: map[string]any{"status": json.Number("1"), "data": []any{map[string]any{"play_url": []any{"http://c/2.flac"}, "extName": "flac", "fail_process": []any{"buy"}}}}}
	res2, err := ExtractSongURL(resp2)
	if err != nil || res2.URL != "http://c/2.flac" || !res2.NeedsPurchase {
		t.Fatalf("data array shape: %+v %v", res2, err)
	}
	// No URL -> error mentions fail_process.
	resp3 := &Response{Body: map[string]any{"status": json.Number("1"), "fail_process": []any{"pkg", "buy"}}}
	if _, err := ExtractSongURL(resp3); err == nil || !strings.Contains(err.Error(), "pkg,buy") {
		t.Fatalf("expected fail_process error, got %v", err)
	}
}

var _ = url.Values{}

func TestSongURLUsesSessionDfid(t *testing.T) {
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		if req.URL.Path != "/v5/url" {
			t.Errorf("unexpected request: %s", req.URL)
			return 404, `{}`, nil
		}
		if req.URL.Query().Get("dfid") != "fixeddfid0123456789012" || req.Header.Get("dfid") != "fixeddfid0123456789012" {
			t.Errorf("song URL did not use session dfid: query=%s header=%s", req.URL.Query().Get("dfid"), req.Header.Get("dfid"))
		}
		if req.URL.Query().Get("hash") != "abc123" || req.URL.Query().Get("quality") != "128" {
			t.Errorf("unexpected params: %s", req.URL.RawQuery)
		}
		if req.Header.Get("x-router") != "trackercdn.kugou.com" {
			t.Errorf("x-router = %q", req.Header.Get("x-router"))
		}
		return 200, `{"status":1,"data":{"url":"http://example.com/a.mp3","extName":"mp3"}}`, nil
	})
	c.Session.Dfid = "fixeddfid0123456789012"
	if _, err := c.SongURL(context.Background(), "ABC123", "973001", "32155307", "128", false); err != nil {
		t.Fatal(err)
	}
}

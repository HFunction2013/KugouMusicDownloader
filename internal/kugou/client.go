package kugou

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client is a Kugou Concept Edition API client with persistent session state.
type Client struct {
	HTTP       *http.Client
	Session    *Session
	ConfigPath string
	Debug      bool

	mu    sync.Mutex
	vipMu sync.Mutex

	vipUpgradeDelay time.Duration
}

// NewClient loads or creates the device/login session at configPath.
func NewClient(configPath string, debug bool) (*Client, error) {
	if strings.TrimSpace(configPath) == "" {
		configPath = DefaultConfigPath()
	}
	sess, err := LoadOrCreateSession(configPath)
	if err != nil {
		return nil, err
	}
	return &Client{
		HTTP:            &http.Client{Timeout: 30 * time.Second},
		Session:         sess,
		ConfigPath:      configPath,
		Debug:           debug,
		vipUpgradeDelay: 500 * time.Millisecond,
	}, nil
}

// Save persists the session to disk.
func (c *Client) Save() error {
	if c.ConfigPath == "" {
		return nil
	}
	return SaveSession(c.ConfigPath, c.Session)
}

// Response is the normalized API response returned by Request.
type Response struct {
	StatusCode int
	Body       map[string]any
	RawBody    []byte
	Cookies    []*http.Cookie
	Headers    http.Header
}

// APIError describes an upstream error response.
type APIError struct {
	StatusCode int
	Body       map[string]any
	RawBody    []byte
	Message    string
}

func (e *APIError) Error() string {
	parts := []string{}
	if e.StatusCode != 0 {
		parts = append(parts, fmt.Sprintf("http %d", e.StatusCode))
	}
	if e.Body != nil {
		if v, ok := e.Body["status"]; ok && formatParamValue(v) != "1" {
			parts = append(parts, "status="+formatParamValue(v))
		}
		for _, k := range []string{"err_code", "errcode", "error_code"} {
			if v, ok := e.Body[k]; ok && formatParamValue(v) != "0" {
				parts = append(parts, fmt.Sprintf("%s=%s", k, formatParamValue(v)))
				break
			}
		}
	}
	if e.Message != "" {
		parts = append(parts, e.Message)
	} else if len(parts) == 0 {
		parts = append(parts, "request failed")
	}
	return strings.Join(parts, ": ")
}

// Params is the query/request parameter map.
type Params map[string]any

// RequestOptions controls a single upstream request.
type RequestOptions struct {
	Method             string
	BaseURL            string
	URL                string
	Params             Params
	Data               any // nil, string, []byte, json.RawMessage, or JSON-marshalable value
	Headers            map[string]string
	EncryptType        string // "android" (default) or "web"
	EncryptKey         bool
	ClearDefaultParams bool
	NotSignature       bool
	RawResponse        bool
	DfidOverride       string
}

func isZeroNumber(v any) bool {
	if v == nil {
		return false
	}
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		return err == nil && f == 0
	case float64:
		return t == 0
	case int:
		return t == 0
	case int64:
		return t == 0
	case string:
		s := strings.TrimSpace(t)
		return s == "0" || s == ""
	}
	return false
}

func (c *Client) updateSessionFromCookies(cookies []*http.Cookie) bool {
	changed := false
	for _, ck := range cookies {
		val := ck.Value
		if val == "" || val == "undefined" || val == "null" {
			continue
		}
		switch ck.Name {
		case "dfid":
			if c.Session.Dfid != val {
				c.Session.Dfid = val
				changed = true
			}
		case "token":
			if c.Session.Token != val {
				c.Session.Token = val
				changed = true
			}
		case "userid":
			if n, err := strconv.ParseInt(val, 10, 64); err == nil && n > 0 && c.Session.UserID != n {
				c.Session.UserID = n
				changed = true
			}
		case "vip_type":
			if n, err := strconv.Atoi(val); err == nil && c.Session.VipType != n {
				c.Session.VipType = n
				changed = true
			}
		case "vip_token":
			if c.Session.VipToken != val {
				c.Session.VipToken = val
				changed = true
			}
		case "t1":
			if c.Session.T1 != val {
				c.Session.T1 = val
				changed = true
			}
		case "auth":
			if c.Session.Auth != val {
				c.Session.Auth = val
				changed = true
			}
		}
	}
	return changed
}

func (c *Client) debugf(format string, args ...any) {
	if c.Debug {
		fmt.Fprintf(os.Stderr, "[debug] "+format+"\n", args...)
	}
}

// Request sends a signed request using the Concept Edition platform rules
// ported from KuGouMusicApi's util/request.js.
func (c *Client) Request(ctx context.Context, opts RequestOptions) (*Response, error) {
	method := strings.ToUpper(opts.Method)
	if method == "" {
		method = http.MethodGet
	}

	params := Params{}
	headerDfid := c.Session.Dfid
	if opts.DfidOverride != "" {
		headerDfid = opts.DfidOverride
	}
	if headerDfid == "" {
		headerDfid = "-"
	}

	if !opts.ClearDefaultParams {
		params["dfid"] = headerDfid
		params["mid"] = c.Session.MID
		params["uuid"] = "-"
		params["appid"] = LiteAppID
		params["clientver"] = LiteClientVer
		params["clienttime"] = time.Now().Unix()
		if c.Session.Token != "" {
			params["token"] = c.Session.Token
		}
		if c.Session.UserID != 0 {
			params["userid"] = c.Session.UserID
		}
	}
	for k, v := range opts.Params {
		params[k] = v
	}

	if opts.EncryptKey {
		hash := formatParamValue(params["hash"])
		mid := formatParamValue(params["mid"])
		userid := "0"
		if v, ok := params["userid"]; ok && formatParamValue(v) != "" && formatParamValue(v) != "0" {
			userid = formatParamValue(v)
		}
		appid := formatParamValue(params["appid"])
		params["key"] = SignKey(hash, mid, userid, appid)
	}

	var bodyBytes []byte
	jsonPayload := false
	if opts.Data != nil {
		switch d := opts.Data.(type) {
		case string:
			bodyBytes = []byte(d)
		case []byte:
			bodyBytes = d
		case json.RawMessage:
			bodyBytes = d
		default:
			b, err := JSONMarshalCompact(d)
			if err != nil {
				return nil, fmt.Errorf("marshal request body: %w", err)
			}
			bodyBytes = b
			jsonPayload = true
		}
	}
	bodyStr := string(bodyBytes)

	if !opts.NotSignature && params["signature"] == nil {
		switch strings.ToLower(opts.EncryptType) {
		case "web":
			params["signature"] = SignatureWebParams(map[string]any(params), bodyStr)
		default:
			params["signature"] = SignatureAndroidParams(map[string]any(params), bodyStr)
		}
	}

	base := strings.TrimRight(opts.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	fullURL := base + "/" + strings.TrimLeft(opts.URL, "/")
	if len(params) > 0 {
		q := url.Values{}
		for k, v := range params {
			q.Set(k, formatParamValue(v))
		}
		fullURL += "?" + q.Encode()
	}

	var reader io.Reader
	if bodyBytes != nil {
		reader = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, reader)
	if err != nil {
		return nil, err
	}

	// Headers: default UA, then module headers, then computed device headers.
	req.Header.Set("User-Agent", DefaultUserAgent)
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}
	if bodyBytes != nil && req.Header.Get("Content-Type") == "" && jsonPayload {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("dfid", headerDfid)
	if ct := formatParamValue(params["clienttime"]); ct != "" {
		req.Header.Set("clienttime", ct)
	}
	req.Header.Set("mid", c.Session.MID)
	req.Header.Set("kg-rc", "1")
	req.Header.Set("kg-thash", "5d816a0")
	req.Header.Set("kg-rec", "1")
	req.Header.Set("kg-rf", "B9EDA08A64250DEFFBCADDEE00F8F25F")

	c.debugf("%s %s (body %d bytes)", method, fullURL, len(bodyBytes))

	httpResp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s %s: %w", method, opts.URL, err)
	}
	defer httpResp.Body.Close()
	raw, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response %s: %w", opts.URL, err)
	}

	resp := &Response{
		StatusCode: httpResp.StatusCode,
		RawBody:    raw,
		Cookies:    httpResp.Cookies(),
		Headers:    httpResp.Header,
	}
	if changed := c.updateSessionFromCookies(resp.Cookies); changed {
		if err := c.Save(); err != nil {
			c.debugf("save session: %v", err)
		}
	}

	c.debugf("response %d: %s", httpResp.StatusCode, truncateString(string(raw), 400))

	if opts.RawResponse {
		if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
			return nil, &APIError{StatusCode: httpResp.StatusCode, RawBody: raw, Message: truncateString(string(raw), 200)}
		}
		return resp, nil
	}

	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err == nil {
			resp.Body = m
		}
	}

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		err := &APIError{StatusCode: httpResp.StatusCode, Body: resp.Body, RawBody: raw}
		if resp.Body != nil {
			err.Message = extractErrorMessage(resp.Body)
		} else {
			err.Message = truncateString(string(raw), 200)
		}
		return nil, err
	}

	if resp.Body != nil {
		status, hasStatus := resp.Body["status"]
		statusZero := hasStatus && isZeroNumber(status)
		errCode, hasErrCode := resp.Body["error_code"]
		errCodeNonZero := hasErrCode && !isZeroNumber(errCode)
		if statusZero || errCodeNonZero {
			return nil, &APIError{
				StatusCode: httpResp.StatusCode,
				Body:       resp.Body,
				RawBody:    raw,
				Message:    extractErrorMessage(resp.Body),
			}
		}
	}
	return resp, nil
}

func extractErrorMessage(body map[string]any) string {
	for _, k := range []string{"error", "errmsg", "error_msg", "msg", "message"} {
		if v, ok := body[k]; ok {
			if s := strings.TrimSpace(formatParamValue(v)); s != "" {
				return s
			}
		}
	}
	return ""
}

func truncateString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// ---- JSON value helpers ----

// AsMap converts a decoded JSON value to map[string]any.
func AsMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

// AsSlice converts a decoded JSON value to []any.
func AsSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

// AsString converts a decoded JSON value to string.
func AsString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, err := JSONMarshalCompact(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

// AsInt64 converts a decoded JSON value to int64.
func AsInt64(v any) int64 {
	switch t := v.(type) {
	case nil:
		return 0
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
		if f, err := t.Float64(); err == nil {
			return int64(f)
		}
	case float64:
		return int64(t)
	case int:
		return int64(t)
	case int64:
		return t
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return int64(f)
		}
	}
	return 0
}

// MapString returns the first non-empty string field among keys.
func MapString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s := AsString(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// MapInt64 returns the first field among keys parsed as int64.
func MapInt64(m map[string]any, keys ...string) int64 {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if n := AsInt64(v); n != 0 {
				return n
			}
		}
	}
	return 0
}

// MapBool returns truthiness of a JSON value (bool or numeric/string flag).
func MapBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case json.Number:
		f, _ := t.Float64()
		return f != 0
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	case string:
		s := strings.TrimSpace(t)
		return s != "" && s != "0" && s != "false"
	}
	return false
}

// DataMap returns the "data" field as a map, if present.
func (r *Response) DataMap() map[string]any {
	if r == nil || r.Body == nil {
		return nil
	}
	return AsMap(r.Body["data"])
}

// DataSlice returns the "data" field as a slice, if present.
func (r *Response) DataSlice() []any {
	if r == nil || r.Body == nil {
		return nil
	}
	return AsSlice(r.Body["data"])
}

// IsNotFound reports whether err is an APIError.
func AsAPIError(err error) (*APIError, bool) {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

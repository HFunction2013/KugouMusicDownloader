package kugou

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/HFunction2013/KugouMusicDownloader/internal/decrypt"
)

// LyricsBaseURL is the Kugou lyrics service host.
const LyricsBaseURL = "https://lyrics.kugou.com"

// LyricSearchParams configures a lyric candidate search on lyrics.kugou.com.
type LyricSearchParams struct {
	Keyword      string
	Hash         string
	AlbumAudioID int64
	Duration     int64 // milliseconds; optional
}

// LyricCandidate is one lyric search candidate.
type LyricCandidate struct {
	ID            string         `json:"id"`
	AccessKey     string         `json:"accesskey"`
	Song          string         `json:"song"`
	Singer        string         `json:"singer"`
	Duration      int64          `json:"duration"`
	Language      string         `json:"language,omitempty"`
	ProductFrom   string         `json:"product_from,omitempty"`
	KRCType       int64          `json:"krctype,omitempty"`
	ContentType   int64          `json:"contenttype,omitempty"`
	ContentFormat int64          `json:"content_format,omitempty"`
	Score         int64          `json:"score,omitempty"`
	UID           string         `json:"uid,omitempty"`
	Nickname      string         `json:"nickname,omitempty"`
	Raw           map[string]any `json:"-"`
}

// LyricSearchResult is the normalized lyric candidate search response.
type LyricSearchResult struct {
	Keyword       string           `json:"keyword"`
	Proposal      string           `json:"proposal,omitempty"`
	Candidates    []LyricCandidate `json:"candidates"`
	UGCCandidates []LyricCandidate `json:"ugc_candidates,omitempty"`
	Raw           map[string]any   `json:"-"`
}

// LyricSearch queries https://lyrics.kugou.com/v1/search using the lite appid
// and clientver, without default params. The upstream requires an Android
// signature even though the reference module intended not to sign (it passes
// "notSign" while request.js checks "notSignature"), so we sign it.
func (c *Client) LyricSearch(ctx context.Context, p LyricSearchParams) (*Response, error) {
	params := Params{
		"album_audio_id": p.AlbumAudioID,
		"appid":          LiteAppID,
		"clientver":      LiteClientVer,
		"duration":       p.Duration,
		"hash":           p.Hash,
		"keyword":        p.Keyword,
		"lrctxt":         1,
		"man":            "no",
	}
	resp, err := c.Request(ctx, RequestOptions{
		Method:             "GET",
		BaseURL:            LyricsBaseURL,
		URL:                "/v1/search",
		Params:             params,
		ClearDefaultParams: true,
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Body) == 0 {
		code := resp.Headers.Get("x-kg-errcode")
		if code != "" {
			return nil, &APIError{StatusCode: resp.StatusCode, RawBody: resp.RawBody, Message: "lyric search failed: errcode " + code}
		}
		return nil, &APIError{StatusCode: resp.StatusCode, RawBody: resp.RawBody, Message: "lyric search returned an empty response"}
	}
	return resp, nil
}

// ParseLyricSearch extracts normalized candidates from a lyric search response.
func ParseLyricSearch(resp *Response) *LyricSearchResult {
	out := &LyricSearchResult{Candidates: []LyricCandidate{}, UGCCandidates: []LyricCandidate{}}
	if resp == nil || resp.Body == nil {
		return out
	}
	out.Raw = resp.Body
	out.Keyword = MapString(resp.Body, "keyword")
	out.Proposal = MapString(resp.Body, "proposal")
	out.Candidates = parseLyricCandidates(AsSlice(resp.Body["candidates"]))
	out.UGCCandidates = parseLyricCandidates(AsSlice(resp.Body["ugccandidates"]))
	return out
}

func parseLyricCandidates(items []any) []LyricCandidate {
	out := make([]LyricCandidate, 0, len(items))
	for _, raw := range items {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		id := MapString(m, "id", "download_id")
		if id == "" {
			continue
		}
		out = append(out, LyricCandidate{
			ID:            id,
			AccessKey:     MapString(m, "accesskey"),
			Song:          MapString(m, "song"),
			Singer:        MapString(m, "singer"),
			Duration:      MapInt64(m, "duration"),
			Language:      MapString(m, "language"),
			ProductFrom:   MapString(m, "product_from"),
			KRCType:       MapInt64(m, "krctype"),
			ContentType:   MapInt64(m, "contenttype"),
			ContentFormat: MapInt64(m, "content_format"),
			Score:         MapInt64(m, "score"),
			UID:           MapString(m, "uid"),
			Nickname:      MapString(m, "nickname"),
			Raw:           m,
		})
	}
	return out
}

// PickLyricCandidate selects a candidate: an explicit ID first, then the
// response proposal, then the first official candidate, then the first UGC one.
func PickLyricCandidate(res *LyricSearchResult, preferID string) *LyricCandidate {
	if res == nil {
		return nil
	}
	all := make([]*LyricCandidate, 0, len(res.Candidates)+len(res.UGCCandidates))
	for i := range res.Candidates {
		all = append(all, &res.Candidates[i])
	}
	for i := range res.UGCCandidates {
		all = append(all, &res.UGCCandidates[i])
	}
	if len(all) == 0 {
		return nil
	}
	if preferID != "" {
		for _, cand := range all {
			if cand.ID == preferID {
				return cand
			}
		}
		return nil
	}
	if res.Proposal != "" {
		for _, cand := range all {
			if cand.ID == res.Proposal {
				return cand
			}
		}
	}
	return all[0]
}

// LyricDownload requests lyric content via /download. format is "krc" or "lrc".
func (c *Client) LyricDownload(ctx context.Context, id, accessKey, format string) (*Response, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "krc"
	}
	return c.Request(ctx, RequestOptions{
		Method:  "GET",
		BaseURL: LyricsBaseURL,
		URL:     "/download",
		Params: Params{
			"ver":       1,
			"client":    "android",
			"id":        id,
			"accesskey": accessKey,
			"fmt":       format,
			"charset":   "utf8",
		},
	})
}

// LyricContent is a decoded lyric download result.
type LyricContent struct {
	ID          string
	Format      string
	ContentType int64
	Raw         []byte // bytes after base64 decode (KRC still encrypted if Decrypted was true)
	Text        []byte // UTF-8 readable LRC/KRC text (KRC decrypted)
	Decrypted   bool   // true when KRC was decrypted into Text
	Info        string
	RawBody     map[string]any
}

func decodeLyricBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if s == "" {
		return nil, nil
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return nil, errors.New("invalid base64 lyric content")
}

// ParseLyricDownload decodes the base64 content and decrypts KRC when needed.
func ParseLyricDownload(resp *Response, requestedFormat string) (*LyricContent, error) {
	if resp == nil || resp.Body == nil {
		return nil, errors.New("empty lyric download response")
	}
	body := resp.Body
	content := MapString(body, "content")
	if content == "" {
		if data := AsMap(body["data"]); data != nil {
			content = MapString(data, "content")
			if content != "" {
				body = data
			}
		}
	}
	raw, err := decodeLyricBase64(content)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errors.New("lyric response contains no content")
	}
	format := MapString(body, "fmt")
	if format == "" {
		format = strings.ToLower(strings.TrimSpace(requestedFormat))
	}
	if format == "" {
		format = "krc"
	}
	ct := MapInt64(body, "contenttype")
	out := &LyricContent{
		ID:          MapString(body, "id"),
		Format:      format,
		ContentType: ct,
		Raw:         raw,
		Info:        MapString(body, "info"),
		RawBody:     body,
	}
	if decrypt.IsKRCBytes(raw) {
		text, derr := decrypt.DecryptKRC(raw)
		if derr != nil {
			return nil, fmt.Errorf("decrypt KRC lyric: %w", derr)
		}
		out.Text = text
		out.Decrypted = true
		return out, nil
	}
	if strings.EqualFold(format, "krc") && ct == 0 {
		return nil, errors.New("lyric content is marked KRC but has no krc1 header")
	}
	out.Text = raw
	return out, nil
}

package kugou

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// VideoURL fetches MV download URLs by hash (video_url.js).
func (c *Client) VideoURL(ctx context.Context, hash string) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:  "GET",
		BaseURL: DefaultBaseURL,
		URL:     "/v2/interface/index",
		Params: Params{
			"backupdomain": 1,
			"cmd":          123,
			"ext":          "mp4",
			"ismp3":        0,
			"hash":         hash,
			"pid":          1,
			"type":         1,
		},
		EncryptType: "android",
		EncryptKey:  true,
		Headers:     map[string]string{"x-router": "trackermv.kugou.com"},
	})
}

// MVURLResult is a normalized MV download URL result.
type MVURLResult struct {
	URL        string
	BackupURLs []string
	FileSize   int64
}

// ExtractVideoURL extracts downurl/backupdownurl from a video URL response.
func ExtractVideoURL(resp *Response, hash string) (*MVURLResult, error) {
	if resp == nil || resp.Body == nil {
		return nil, fmt.Errorf("empty video URL response")
	}
	lowerHash := strings.ToLower(hash)
	data := resp.DataMap()
	var chosen map[string]any
	if data != nil {
		for k, v := range data {
			m := AsMap(v)
			if m == nil {
				continue
			}
			if strings.ToLower(k) == lowerHash {
				chosen = m
				break
			}
			if chosen == nil && MapString(m, "downurl") != "" {
				chosen = m
			}
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("video URL not found for hash %s", hash)
	}
	res := &MVURLResult{FileSize: MapInt64(chosen, "filesize")}
	collectURLValue(chosen["downurl"], &[]string{})
	urls := []string{}
	collectURLValue(chosen["downurl"], &urls)
	// Some responses use a space separated downurl string.
	if len(urls) == 0 {
		for _, part := range strings.Fields(MapString(chosen, "downurl")) {
			collectURLValue(part, &urls)
		}
	}
	backups := []string{}
	collectURLValue(chosen["backupdownurl"], &backups)
	if len(urls) == 0 && len(backups) > 0 {
		urls = append(urls, backups[0])
		backups = backups[1:]
	}
	if len(urls) == 0 {
		return nil, fmt.Errorf("video URL is empty for hash %s", hash)
	}
	res.URL = urls[0]
	seen := map[string]bool{res.URL: true}
	for _, u := range append(urls[1:], backups...) {
		if u != "" && !seen[u] {
			seen[u] = true
			res.BackupURLs = append(res.BackupURLs, u)
		}
	}
	return res, nil
}

type videoDetailData struct {
	VisitTime int64 `json:"visit_time"`
	UserType  int   `json:"usertype"`
	P         string `json:"p"`
	UserID    int64 `json:"userid"`
}

// VideoDetail fetches MV metadata and per-resolution hashes (video_detail.js).
func (c *Client) VideoDetail(ctx context.Context, id string) (*Response, error) {
	dfid := c.Session.Dfid
	if dfid == "" {
		dfid = "-"
	}
	mid := c.Session.MID
	uuid := MD5HexString(dfid + mid)
	clienttime := time.Now().Unix()
	resources := []struct {
		VideoID string `json:"video_id"`
	}{}
	for _, part := range strings.Split(id, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			resources = append(resources, struct {
				VideoID string `json:"video_id"`
			}{VideoID: part})
		}
	}
	body := struct {
		AppID          int    `json:"appid"`
		ClientVer      int    `json:"clientver"`
		ClientTime     int64  `json:"clienttime"`
		Mid            string `json:"mid"`
		UUID           string `json:"uuid"`
		Dfid           string `json:"dfid"`
		Token          string `json:"token"`
		Key            string `json:"key"`
		ShowResolution int    `json:"show_resolution"`
		Data           any    `json:"data"`
	}{
		AppID:          LiteAppID,
		ClientVer:      LiteClientVer,
		ClientTime:     clienttime,
		Mid:            mid,
		UUID:           uuid,
		Dfid:           dfid,
		Token:          c.Session.Token,
		Key:            SignParamsKey(fmt.Sprintf("%d", clienttime)),
		ShowResolution: 1,
		Data:           resources,
	}
	return c.Request(ctx, RequestOptions{
		Method:             "POST",
		BaseURL:            DefaultBaseURL,
		URL:                "/v1/video",
		Data:               body,
		EncryptType:        "android",
		ClearDefaultParams: true,
		Headers:            map[string]string{"x-router": "kmr.service.kugou.com"},
	})
}

// MVDetail is normalized MV metadata with resolution hashes.
type MVDetail struct {
	VideoID     string
	Name        string
	Singer      string
	DurationMS  int64
	FhdHash     string
	FhdHash265  string
	HdHash      string
	HdHash265   string
	QhdHash     string
	QhdHash265  string
	SdHash      string
	SdHash265   string
	LdHash      string
	Raw         map[string]any
}

// ParseVideoDetail parses the first item of a /v1/video response.
func ParseVideoDetail(resp *Response) *MVDetail {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := resp.DataSlice()
	if len(data) == 0 {
		return nil
	}
	m := AsMap(data[0])
	if m == nil {
		return nil
	}
	upper := func(k string) string { return strings.ToLower(MapString(m, k)) }
	return &MVDetail{
		VideoID:    MapString(m, "video_id"),
		Name:       MapString(m, "video_name"),
		Singer:     MapString(m, "author_name", "singer_name"),
		DurationMS: MapInt64(m, "timelength"),
		FhdHash:    upper("fhd_hash"),
		FhdHash265: upper("fhd_hash_265"),
		HdHash:     upper("hd_hash"),
		HdHash265:  upper("hd_hash_265"),
		QhdHash:    upper("qhd_hash"),
		QhdHash265: upper("qhd_hash_265"),
		SdHash:     upper("sd_hash"),
		SdHash265:  upper("sd_hash_265"),
		LdHash:     upper("ld_hash"),
		Raw:        m,
	}
}

// MVResolution describes one downloadable MV hash candidate.
type MVResolution struct {
	Name string
	Hash string
	Size int64
}

// BestMVResolutions returns MV hashes from best to lowest quality. Prefers
// H.264 MP4 for compatibility, falling back to H.265 variants.
func (d *MVDetail) BestMVResolutions() []MVResolution {
	if d == nil {
		return nil
	}
	raw := d.Raw
	cands := []MVResolution{
		{"1080p", d.FhdHash, MapInt64(raw, "fhd_filesize")},
		{"720p", d.HdHash, MapInt64(raw, "hd_filesize")},
		{"540p", d.QhdHash, MapInt64(raw, "qhd_filesize")},
		{"480p", d.SdHash, MapInt64(raw, "sd_filesize")},
		{"360p", d.LdHash, MapInt64(raw, "ld_filesize")},
		{"1080p-h265", d.FhdHash265, MapInt64(raw, "fhd_filesize_265")},
		{"720p-h265", d.HdHash265, MapInt64(raw, "hd_filesize_265")},
		{"540p-h265", d.QhdHash265, MapInt64(raw, "qhd_filesize_265")},
		{"480p-h265", d.SdHash265, MapInt64(raw, "sd_filesize_265")},
	}
	out := make([]MVResolution, 0, len(cands))
	for _, c := range cands {
		if c.Hash != "" {
			out = append(out, c)
		}
	}
	return out
}

type kmrMVRequest struct {
	Data   []kmrMVResource `json:"data"`
	Fields string          `json:"fields"`
}

type kmrMVResource struct {
	AlbumAudioID string `json:"album_audio_id"`
}

// AudioMV fetches MVs associated with songs by album_audio_id (kmr_audio_mv.js).
func (c *Client) AudioMV(ctx context.Context, albumAudioIDs string, fields string) (*Response, error) {
	resources := []kmrMVResource{}
	for _, part := range strings.Split(albumAudioIDs, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			resources = append(resources, kmrMVResource{AlbumAudioID: part})
		}
	}
	body := kmrMVRequest{Data: resources, Fields: fields}
	return c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     DefaultBaseURL,
		URL:         "/kmr/v1/audio/mv",
		Data:        body,
		EncryptType: "android",
		Headers: map[string]string{
			"x-router": "openapi.kugou.com",
			"KG-TID":   "38",
		},
	})
}

// AudioMVItem is one MV linked to an audio track.
type AudioMVItem struct {
	VideoID       string
	AlbumAudioID  string
	Name          string
	Singer        string
	HaveMP4       bool
	Type          int64
	DurationMS    int64
	Hit           int64
	CollectionCnt int64
	Raw           map[string]any
}

// ParseAudioMVItems extracts MV items from /kmr/v1/audio/mv data.
func ParseAudioMVItems(resp *Response) []AudioMVItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := resp.DataSlice()
	items := []AudioMVItem{}
	addItem := func(m map[string]any) {
		if m == nil {
			return
		}
		vid := MapString(m, "video_id")
		if vid == "" {
			return
		}
		items = append(items, AudioMVItem{
			VideoID:       vid,
			AlbumAudioID:  MapString(m, "album_audio_id"),
			Name:          MapString(m, "mv_name", "video_name"),
			Singer:        MapString(m, "singer"),
			HaveMP4:       MapBool(m["have_mp4"]),
			Type:          MapInt64(m, "type"),
			DurationMS:    MapInt64(m, "duration"),
			Hit:           MapInt64(m, "hit"),
			CollectionCnt: MapInt64(m, "collection_total"),
			Raw:           m,
		})
	}
	for _, raw := range data {
		if m := AsMap(raw); m != nil {
			addItem(m)
			continue
		}
		for _, nested := range AsSlice(raw) {
			addItem(AsMap(nested))
		}
	}
	return items
}

// BestAudioMV picks the most relevant official MV (prefers type 0 and hit count).
func BestAudioMV(items []AudioMVItem) *AudioMVItem {
	if len(items) == 0 {
		return nil
	}
	cands := make([]AudioMVItem, 0, len(items))
	for _, it := range items {
		if it.HaveMP4 {
			cands = append(cands, it)
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.SliceStable(cands, func(i, j int) bool {
		oi := cands[i].Type == 0
		oj := cands[j].Type == 0
		if oi != oj {
			return oi
		}
		if cands[i].Hit != cands[j].Hit {
			return cands[i].Hit > cands[j].Hit
		}
		return cands[i].CollectionCnt > cands[j].CollectionCnt
	})
	return &cands[0]
}

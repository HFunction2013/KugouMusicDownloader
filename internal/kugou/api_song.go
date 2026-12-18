package kugou

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

var upstreamQualities = []string{"128", "320", "flac", "high", "viper_atmos", "viper_tape", "viper_clear", "super", "multitrack"}

var qualityOrder = []string{"128", "320", "flac", "high", "super", "viper_clear", "viper_tape", "viper_atmos", "multitrack"}

var qualityLevel = map[string][]int64{
	"128":   {1, 2},
	"320":   {4},
	"flac":  {5},
	"high":  {6},
	"super": {7},
}

var qualityVipType = map[string]string{
	"viper_tape":  "suvip",
	"viper_clear": "suvip",
	"viper_atmos": "suvip",
}

// QualityVip describes availability for one quality tier.
type QualityVip struct {
	Quality        string `json:"quality"`
	Exists         bool   `json:"exists"`
	Level          int64  `json:"level"`
	Bitrate        int64  `json:"bitrate"`
	ExtName        string `json:"extname"`
	Hash           string `json:"hash"`
	Size           int64  `json:"size"`
	SizeText       string `json:"size_text"`
	Privilege      int64  `json:"privilege"`
	Status         int64  `json:"status"`
	PayType        int64  `json:"pay_type"`
	Price          int64  `json:"price"`
	FailProcess    int64  `json:"fail_process"`
	NeedVip        bool   `json:"need_vip"`
	Obtainable     bool   `json:"obtainable"`
	FreeListen     bool   `json:"free_listen"`
	RequireVipType string `json:"require_vip_type"`
	Msg            string `json:"msg"`
}

// PrivilegeInfo is the normalized privilege result for one song hash.
type PrivilegeInfo struct {
	Hash              string       `json:"hash"`
	AlbumID           string       `json:"album_id"`
	AlbumAudioID      string       `json:"album_audio_id"`
	Name              string       `json:"name"`
	SingerName        string       `json:"singername"`
	AlbumName         string       `json:"albumname"`
	FreeSong          bool         `json:"free_song"`
	FreeListen        bool         `json:"free_listen"`
	Qualities         []QualityVip `json:"qualities"`
	FreeQualities     []string     `json:"free_qualities"`
	VipQualities      []string     `json:"vip_qualities"`
	SuperVipQualities []string     `json:"super_vip_qualities"`
	BlockedQualities  []string     `json:"blocked_qualities"`
	MissingQualities  []string     `json:"missing_qualities"`
	BestFreeQuality   string       `json:"best_free_quality"`
}

func formatSizeText(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	switch {
	case bytes >= 1024*1024*1024:
		return fmt.Sprintf("%.1fG", float64(bytes)/1024.0/1024.0/1024.0)
	case bytes >= 1024*1024:
		return fmt.Sprintf("%.1fM", float64(bytes)/1024.0/1024.0)
	default:
		return fmt.Sprintf("%.1fK", float64(bytes)/1024.0)
	}
}

func pickRelate(relateGoods []any, quality string) map[string]any {
	for _, level := range qualityLevel[quality] {
		for _, raw := range relateGoods {
			item := AsMap(raw)
			if item != nil && MapInt64(item, "level") == level && MapString(item, "quality") == quality {
				return item
			}
		}
	}
	for _, raw := range relateGoods {
		item := AsMap(raw)
		if item != nil && MapString(item, "quality") == quality {
			return item
		}
	}
	return nil
}

func oggInfo(quality string, resource map[string]any) (hash string, size int64) {
	trans := AsMap(resource["trans_param"])
	if trans == nil {
		return "", 0
	}
	switch quality {
	case "128":
		return MapString(trans, "ogg_128_hash"), MapInt64(trans, "ogg_128_filesize")
	case "320":
		return MapString(trans, "ogg_320_hash"), MapInt64(trans, "ogg_320_filesize")
	}
	return "", 0
}

func buildQualityVip(hash, albumID, albumAudioID string, resource map[string]any, qualities []string) PrivilegeInfo {
	relateGoods := AsSlice(resource["relate_goods"])
	info := PrivilegeInfo{
		Hash:         hash,
		AlbumID:      albumID,
		AlbumAudioID: albumAudioID,
		Name:         MapString(resource, "name"),
		SingerName:   MapString(resource, "singername"),
		AlbumName:    MapString(resource, "albumname"),
	}
	if v := MapString(resource, "album_id"); v != "" {
		info.AlbumID = v
	}
	if v := MapString(resource, "album_audio_id"); v != "" {
		info.AlbumAudioID = v
	}

	list := make([]QualityVip, 0, len(qualities))
	for _, quality := range qualities {
		relateItem := pickRelate(relateGoods, quality)
		exists := relateItem != nil
		qv := QualityVip{
			Quality:     quality,
			Exists:      exists,
			Privilege:   -1,
			PayType:     -1,
		}
		neesuvip := false
		var oggHash string
		var oggSize int64
		if exists {
			qv.Level = MapInt64(relateItem, "level")
			qv.Privilege = MapInt64(relateItem, "privilege")
			qv.Status = MapInt64(relateItem, "status")
			qv.PayType = MapInt64(relateItem, "pay_type")
			qv.Price = MapInt64(relateItem, "price")
			qv.FailProcess = MapInt64(relateItem, "fail_process")
			qv.Msg = MapString(relateItem, "_msg")
			relateInfo := AsMap(relateItem["info"])
			qv.Bitrate = MapInt64(relateInfo, "bitrate")
			qv.ExtName = MapString(relateInfo, "extname")
			qv.Hash = MapString(relateItem, "hash")
			qv.Size = MapInt64(relateInfo, "filesize")
			neesuvip = qv.Privilege != 0
			oggHash, oggSize = oggInfo(quality, resource)
			if oggHash != "" {
				qv.Hash = oggHash
				qv.ExtName = "ogg"
			}
			if oggSize > 0 {
				qv.Size = oggSize
			}
		}
		qv.SizeText = formatSizeText(qv.Size)
		qv.NeedVip = neesuvip
		// Concept Edition "free listen": non-VIP users can still obtain standard
		// quality (128) for paid/VIP songs.
		qv.FreeListen = quality == "128" && neesuvip
		qv.Obtainable = qv.FreeListen || (exists && !neesuvip && qv.Status != 0)
		if exists && !qv.Obtainable && neesuvip {
			if t, ok := qualityVipType[quality]; ok {
				qv.RequireVipType = t
			} else {
				qv.RequireVipType = "concept"
			}
		}
		if !exists {
			qv.Status = 0
			qv.PayType = -1
			qv.Privilege = -1
		}
		list = append(list, qv)
	}
	info.Qualities = list

	for _, q := range list {
		switch {
		case q.Obtainable:
			info.FreeQualities = append(info.FreeQualities, q.Quality)
		case q.Exists && q.NeedVip && !q.Obtainable:
			info.VipQualities = append(info.VipQualities, q.Quality)
		case q.Exists && !q.NeedVip && !q.Obtainable:
			info.BlockedQualities = append(info.BlockedQualities, q.Quality)
		case !q.Exists:
			info.MissingQualities = append(info.MissingQualities, q.Quality)
		}
		if q.RequireVipType == "suvip" {
			info.SuperVipQualities = append(info.SuperVipQualities, q.Quality)
		}
	}
	info.FreeSong = len(list) > 0
	for _, q := range list {
		if q.NeedVip {
			info.FreeSong = false
			break
		}
	}
	for _, q := range list {
		if q.FreeListen {
			info.FreeListen = true
			break
		}
	}
	var best *QualityVip
	obtainable := make([]QualityVip, 0)
	for _, q := range list {
		if q.Obtainable {
			obtainable = append(obtainable, q)
		}
	}
	sort.SliceStable(obtainable, func(i, j int) bool {
		if obtainable[i].Level != obtainable[j].Level {
			return obtainable[i].Level < obtainable[j].Level
		}
		return qualityIndex(obtainable[i].Quality) < qualityIndex(obtainable[j].Quality)
	})
	if len(obtainable) > 0 {
		b := obtainable[len(obtainable)-1]
		best = &b
	}
	if best != nil {
		info.BestFreeQuality = best.Quality
	}
	return info
}

func qualityIndex(q string) int {
	for i, v := range qualityOrder {
		if v == q {
			return i
		}
	}
	return len(qualityOrder)
}

type privResource struct {
	Type    string `json:"type"`
	PageID  int    `json:"page_id"`
	Hash    string `json:"hash"`
	AlbumID any    `json:"album_id"`
}

// PrivilegeLite queries quality/VIP availability (privilege_lite.js).
func (c *Client) PrivilegeLite(ctx context.Context, hashes []string, albumIDs []string, qualitiesParam string) ([]PrivilegeInfo, *Response, error) {
	cleanHashes := make([]string, 0, len(hashes))
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			cleanHashes = append(cleanHashes, h)
		}
	}
	if len(cleanHashes) == 0 {
		return nil, nil, fmt.Errorf("missing song hash")
	}
	albumIDList := []string{}
	if len(albumIDs) > 0 {
		albumIDList = strings.Split(albumIDs[0], ",")
	}
	resources := make([]privResource, 0, len(cleanHashes))
	for i, h := range cleanHashes {
		var albumID any = 0
		if i < len(albumIDList) && strings.TrimSpace(albumIDList[i]) != "" {
			albumID = strings.TrimSpace(albumIDList[i])
		}
		resources = append(resources, privResource{Type: "audio", PageID: 0, Hash: h, AlbumID: albumID})
	}

	qualities := []string{"128", "320", "flac", "high", "viper_tape", "viper_clear", "viper_atmos"}
	qp := strings.ToLower(strings.TrimSpace(qualitiesParam))
	if qp == "all" {
		qualities = append([]string{}, upstreamQualities...)
	} else if qp != "" {
		qualities = []string{}
		for _, q := range strings.Split(qp, ",") {
			if q = strings.TrimSpace(q); q != "" {
				qualities = append(qualities, q)
			}
		}
	}

	body := struct {
		AppID          any            `json:"appid"`
		AreaCode       int            `json:"area_code"`
		Behavior       string         `json:"behavior"`
		ClientVer      any            `json:"clientver"`
		NeedHashOffset int            `json:"need_hash_offset"`
		Relate         int            `json:"relate"`
		SupportVerify  int            `json:"support_verify"`
		Resource       []privResource `json:"resource"`
		Qualities      []string       `json:"qualities"`
	}{
		AppID:          LiteAppID,
		AreaCode:       1,
		Behavior:       "play",
		ClientVer:      LiteClientVer,
		NeedHashOffset: 1,
		Relate:         1,
		SupportVerify:  1,
		Resource:       resources,
		Qualities:      upstreamQualities,
	}
	resp, err := c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     DefaultBaseURL,
		URL:         "/v2/get_res_privilege/lite",
		Data:        body,
		EncryptType: "android",
		Headers: map[string]string{
			"x-router":      "media.store.kugou.com",
			"Content-Type":  "application/json",
		},
	})
	if err != nil {
		return nil, nil, err
	}
	_ = qualities // keep variable used
	data := resp.DataSlice()
	results := make([]PrivilegeInfo, 0, len(cleanHashes))
	albumAudioIDs := []string{}
	for _, h := range cleanHashes {
		var found map[string]any
		for _, raw := range data {
			m := AsMap(raw)
			if m != nil && strings.ToLower(MapString(m, "hash")) == h {
				found = m
				break
			}
		}
		if found == nil {
			if i := indexOf(cleanHashes, h); i >= 0 && i < len(data) {
				found = AsMap(data[i])
			}
		}
		if found == nil {
			found = map[string]any{}
		}
		albumID := ""
		if i := indexOf(cleanHashes, h); i >= 0 && i < len(albumIDList) {
			albumID = strings.TrimSpace(albumIDList[i])
		}
		audioID := ""
		if i := indexOf(cleanHashes, h); i >= 0 && i < len(albumAudioIDs) {
			audioID = albumAudioIDs[i]
		}
		results = append(results, buildQualityVip(h, albumID, audioID, found, qualities))
	}
	return results, resp, nil
}

func indexOf(list []string, target string) int {
	for i, v := range list {
		if v == target {
			return i
		}
	}
	return -1
}

// SongAuthResult holds the authorization pair required by /tracker/v5/url.
type SongAuthResult struct {
	Auth     string
	OpenTime string
}

// SongAuth requests per-track authorization (song_auth.js).
func (c *Client) SongAuth(ctx context.Context, hash, albumAudioID, auth string) (*SongAuthResult, error) {
	if auth == "" {
		auth = c.Session.Auth
	}
	resp, err := c.Request(ctx, RequestOptions{
		Method:  "GET",
		BaseURL: "http://gateway.kugou.com/",
		URL:     "/v1/authorization",
		Params: Params{
			"authorization":   auth,
			"module_id":       51,
			"album_audio_id":  AsInt64(albumAudioID),
			"clientver":       11561,
			"hash":            strings.ToLower(hash),
		},
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "trackercdngz.kugou.com"},
	})
	if err != nil {
		return nil, err
	}
	data := resp.DataMap()
	return &SongAuthResult{
		Auth:     MapString(data, "auth"),
		OpenTime: MapString(data, "open_time"),
	}, nil
}

// SongURLAuth is the Concept Edition auth-based URL endpoint
// (song_url_auth.js -> /tracker/v5/url).
func (c *Client) SongURLAuth(ctx context.Context, hash, albumID, albumAudioID, quality, auth, openTime string) (*Response, error) {
	if quality == "" {
		quality = "128"
	}
	dfidOverride := c.Session.Dfid
	if dfidOverride == "" {
		dfidOverride = RandomString(24)
	}
	params := Params{
		"album_id":       AsInt64(albumID),
		"area_code":      1,
		"module":         "",
		"hash":           strings.ToLower(hash),
		"need_m":         0,
		"ssa_flag":       "is_fromtrack",
		"version":        11430,
		"open_time":      openTime,
		"ptype":          0,
		"need_ogg":       1,
		"page_id":        967177915,
		"auth":           auth,
		"mtype":          0,
		"quality":        quality,
		"album_audio_id": AsInt64(albumAudioID),
		"behavior":       "play",
		"pid":            411,
		"module_id":      51,
		"cmd":            26,
		"ppage_id":       "356753938,823673182,967485191",
		"clientver":      11561,
		"pidversion":     3001,
		"cdnBackup":      1,
	}
	return c.Request(ctx, RequestOptions{
		Method:       "GET",
		BaseURL:      DefaultBaseURL,
		URL:          "/tracker/v5/url",
		Params:       params,
		EncryptType:  "android",
		EncryptKey:   true,
		NotSignature: false,
		DfidOverride: dfidOverride,
	})
}

// SongURL is the legacy/standard /v5/url endpoint (song_url.js).
func (c *Client) SongURL(ctx context.Context, hash, albumID, albumAudioID, quality string, freePart bool) (*Response, error) {
	if quality == "" {
		quality = "128"
	}
	dfidOverride := c.Session.Dfid
	if dfidOverride == "" {
		dfidOverride = RandomString(24)
	}
	freePartInt := 0
	if freePart {
		freePartInt = 1
	}
	params := Params{
		"album_id":       AsInt64(albumID),
		"area_code":      1,
		"hash":           strings.ToLower(hash),
		"ssa_flag":       "is_fromtrack",
		"version":        11430,
		"page_id":        967177915,
		"quality":        quality,
		"album_audio_id": AsInt64(albumAudioID),
		"behavior":       "play",
		"pid":            411,
		"cmd":            26,
		"pidversion":     3001,
		"IsFreePart":     freePartInt,
		"ppage_id":       "356753938,823673182,967485191",
		"cdnBackup":      1,
		"module":         "",
		"clientver":      11430,
	}
	return c.Request(ctx, RequestOptions{
		Method:       "GET",
		BaseURL:      DefaultBaseURL,
		URL:          "/v5/url",
		Params:       params,
		EncryptType:  "android",
		EncryptKey:   true,
		DfidOverride: dfidOverride,
		Headers:      map[string]string{"x-router": "trackercdn.kugou.com"},
	})
}

// SongURLResult is the normalized playable URL info.
type SongURLResult struct {
	URL           string
	BackupURLs    []string
	ExtName       string
	FileSize      int64
	BitRate       int64
	Quality       string
	FailProcess   []string
	NeedsPurchase bool
	SuspectedTrial bool
}

func collectURLValue(v any, out *[]string) {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			*out = append(*out, s)
		}
	case []any:
		for _, item := range t {
			collectURLValue(item, out)
		}
	}
}

func parseFailProcess(v any) []string {
	out := []string{}
	for _, item := range AsSlice(v) {
		if s := AsString(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func extractSongURLFromMap(m map[string]any, out *SongURLResult) {
	if m == nil {
		return
	}
	if out.URL == "" {
		urls := []string{}
		collectURLValue(m["url"], &urls)
		collectURLValue(m["play_url"], &urls)
		if len(urls) > 0 {
			out.URL = urls[0]
			out.BackupURLs = append(out.BackupURLs, urls[1:]...)
		}
	}
	if len(out.BackupURLs) == 0 {
		backups := []string{}
		collectURLValue(m["backup_url"], &backups)
		collectURLValue(m["backupUrl"], &backups)
		collectURLValue(m["backupdownurl"], &backups)
		out.BackupURLs = append(out.BackupURLs, backups...)
	}
	if out.FileSize == 0 {
		out.FileSize = MapInt64(m, "fileSize", "file_size", "FileSize", "filesize")
	}
	if out.BitRate == 0 {
		out.BitRate = MapInt64(m, "bitRate", "bit_rate", "BitRate", "bitrate")
	}
	if out.ExtName == "" {
		out.ExtName = MapString(m, "extName", "extname", "ExtName")
	}
	if out.Quality == "" {
		out.Quality = MapString(m, "quality")
	}
	if len(out.FailProcess) == 0 {
		out.FailProcess = parseFailProcess(m["fail_process"])
	}
}

// ExtractSongURL normalizes the various /v5/url and /tracker/v5/url response
// shapes into a SongURLResult.
func ExtractSongURL(resp *Response) (*SongURLResult, error) {
	if resp == nil || resp.Body == nil {
		return nil, fmt.Errorf("empty song URL response")
	}
	res := &SongURLResult{}
	// Merge top-level and nested data (object or first array element).
	extractSongURLFromMap(resp.Body, res)
	if data, ok := resp.Body["data"]; ok {
		switch d := data.(type) {
		case map[string]any:
			extractSongURLFromMap(d, res)
		case []any:
			for _, raw := range d {
				m := AsMap(raw)
				extractSongURLFromMap(m, res)
				if res.URL != "" {
					break
				}
			}
		}
	}
	// dedupe backups
	if len(res.BackupURLs) > 0 {
		seen := map[string]bool{res.URL: true}
		dedup := make([]string, 0, len(res.BackupURLs))
		for _, u := range res.BackupURLs {
			if u != "" && !seen[u] {
				seen[u] = true
				dedup = append(dedup, u)
			}
		}
		res.BackupURLs = dedup
	}
	if res.URL == "" && len(res.BackupURLs) > 0 {
		res.URL = res.BackupURLs[0]
		res.BackupURLs = res.BackupURLs[1:]
	}
	for _, f := range res.FailProcess {
		if strings.EqualFold(f, "buy") || strings.EqualFold(f, "pkg") {
			res.NeedsPurchase = true
		}
	}
	res.SuspectedTrial = res.FileSize > 0 && res.FileSize < 200*1024
	if res.URL == "" {
		msg := extractErrorMessage(resp.Body)
		if msg == "" {
			msg = "no playable URL returned"
		}
		details := []string{}
		if len(res.FailProcess) > 0 {
			details = append(details, "fail_process="+strings.Join(res.FailProcess, ","))
		}
		for _, k := range []string{"errcode", "error_code"} {
			if v, ok := resp.Body[k]; ok && !isZeroNumber(v) {
				details = append(details, fmt.Sprintf("%s=%s", k, formatParamValue(v)))
			}
		}
		if len(details) > 0 {
			return res, fmt.Errorf("%s (%s)", msg, strings.Join(details, ", "))
		}
		return res, fmt.Errorf("%s", msg)
	}
	return res, nil
}

// SongURLAuthMerge mirrors song_url_auth_merge.js: fetch per-track auth (using
// the stored user auth / auto verify) then request the auth URL endpoint.
func (c *Client) SongURLAuthMerge(ctx context.Context, hash, albumID, albumAudioID, quality string) (*SongURLResult, error) {
	if c.Session.Token == "" {
		return nil, fmt.Errorf("login required for auth URL endpoint")
	}
	userAuth := c.Session.Auth
	if userAuth == "" {
		a, err := c.UserVerify(ctx)
		if err != nil {
			return nil, err
		}
		userAuth = a
	}
	songAuth, err := c.SongAuth(ctx, hash, albumAudioID, userAuth)
	if err != nil {
		return nil, err
	}
	if songAuth.Auth == "" && songAuth.OpenTime == "" {
		return nil, fmt.Errorf("failed to obtain auth and open_time")
	}
	resp, err := c.SongURLAuth(ctx, hash, albumID, albumAudioID, quality, songAuth.Auth, songAuth.OpenTime)
	if err != nil {
		return nil, err
	}
	return ExtractSongURL(resp)
}

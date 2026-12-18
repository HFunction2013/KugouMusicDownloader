package kugou

import (
	"context"
	"fmt"
	"strings"
)

// SearchParams describes a search request.
type SearchParams struct {
	Keywords string
	Type     string // song, special, album, author, mv, lyric
	Page     int
	PageSize int
	Tag      string
}

// Search calls the appropriate Kugou search endpoint (search.js).
func (c *Client) Search(ctx context.Context, p SearchParams) (*Response, error) {
	typ := strings.ToLower(strings.TrimSpace(p.Type))
	switch typ {
	case "special", "lyric", "song", "album", "author", "mv":
	default:
		typ = "song"
	}
	if p.Page <= 0 {
		p.Page = 1
	}
	if p.PageSize <= 0 {
		if typ == "album" {
			p.PageSize = 20
		} else {
			p.PageSize = 30
		}
	}
	const router = "complexsearch.kugou.com"
	switch typ {
	case "song":
		params := Params{
			"keyword":         p.Keywords,
			"page":            p.Page,
			"pagesize":        p.PageSize,
			"platform":        "AndroidFilter",
			"iscorrection":    1,
			"privilegefilter": 0,
			"area_code":       1,
			"dopicfull":       1,
			"clientver":       201, // Concept Edition (Young) versionCode
		}
		if p.Tag != "" {
			params["tag"] = p.Tag
		}
		return c.Request(ctx, RequestOptions{
			Method:      "GET",
			BaseURL:     DefaultBaseURL,
			URL:         "/v2/search/song",
			Params:      params,
			EncryptType: "android",
			Headers:     map[string]string{"x-router": router},
		})
	case "album":
		params := Params{
			"keyword":      p.Keywords,
			"page":         p.Page,
			"pagesize":     p.PageSize,
			"platform":     "AndroidFilter",
			"iscorrection": 1,
			"category":     "1",
			"sorttype":     0,
			"searchsong":   0,
			"clientver":    201,
		}
		if p.Tag != "" {
			params["tag"] = p.Tag
		}
		return c.Request(ctx, RequestOptions{
			Method:      "GET",
			BaseURL:     DefaultBaseURL,
			URL:         "/v1/search/album",
			Params:      params,
			EncryptType: "android",
			Headers:     map[string]string{"x-router": router},
		})
	default:
		params := Params{
			"albumhide":    0,
			"iscorrection": 1,
			"keyword":      p.Keywords,
			"nocollect":    0,
			"page":         p.Page,
			"pagesize":     p.PageSize,
			"platform":     "AndroidFilter",
		}
		return c.Request(ctx, RequestOptions{
			Method:      "GET",
			BaseURL:     DefaultBaseURL,
			URL:         fmt.Sprintf("/v1/search/%s", typ),
			Params:      params,
			EncryptType: "android",
			Headers:     map[string]string{"x-router": router},
		})
	}
}

// SearchHot fetches hot search boards (search_hot.js).
func (c *Client) SearchHot(ctx context.Context) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:      "GET",
		BaseURL:     DefaultBaseURL,
		URL:         "/api/v3/search/hot_tab",
		Params:      Params{"navid": 1, "plat": 2},
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "msearch.kugou.com"},
	})
}

// SongSearchItem is a normalized song search result.
type SongSearchItem struct {
	Name       string
	Singer     string
	Album      string
	Hash       string
	HQHash     string
	SQHash     string
	ResHash    string
	SuperHash  string
	MvHash     string
	AlbumID    string
	MixSongID  string
	Duration   int64
	Privilege  int64
	PayType    int64
	ExtName    string
	Raw        map[string]any
}

// ParseSongSearchItems extracts song results from a search response.
func ParseSongSearchItems(resp *Response) []SongSearchItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := AsMap(resp.Body["data"])
	lists := AsSlice(data["lists"])
	if len(lists) == 0 {
		lists = AsSlice(resp.Body["lists"])
	}
	items := make([]SongSearchItem, 0, len(lists))
	for _, raw := range lists {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		items = append(items, SongSearchItem{
			Name:      MapString(m, "SongName", "FileName"),
			Singer:    MapString(m, "SingerName"),
			Album:     MapString(m, "AlbumName"),
			Hash:      strings.ToLower(MapString(m, "FileHash")),
			HQHash:    strings.ToLower(MapString(m, "HQFileHash")),
			SQHash:    strings.ToLower(MapString(m, "SQFileHash")),
			ResHash:   strings.ToLower(MapString(m, "ResFileHash")),
			SuperHash: strings.ToLower(MapString(m, "SuperFileHash")),
			MvHash:    strings.ToLower(MapString(m, "MvHash")),
			AlbumID:   MapString(m, "AlbumID"),
			MixSongID: MapString(m, "MixSongID", "Audioid"),
			Duration:  MapInt64(m, "Duration"),
			Privilege: MapInt64(m, "Privilege"),
			PayType:   MapInt64(m, "PayType"),
			ExtName:   MapString(m, "ExtName"),
			Raw:       m,
		})
	}
	return items
}

// PlaylistSearchItem is a normalized playlist search result.
type PlaylistSearchItem struct {
	Name       string
	GlobalID   string
	SongCount  int64
	PlayCount  int64
	Creator    string
	SpecialID  string
	UpdateTime string
	Raw        map[string]any
}

// ParsePlaylistSearchItems extracts playlist results (type=special).
func ParsePlaylistSearchItems(resp *Response) []PlaylistSearchItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := AsMap(resp.Body["data"])
	lists := AsSlice(data["lists"])
	items := make([]PlaylistSearchItem, 0, len(lists))
	for _, raw := range lists {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		items = append(items, PlaylistSearchItem{
			Name:       MapString(m, "specialname", "name"),
			GlobalID:   MapString(m, "gid", "global_collection_id"),
			SongCount:  MapInt64(m, "song_count", "count"),
			PlayCount:  MapInt64(m, "play_count"),
			Creator:    MapString(m, "nickname"),
			SpecialID:  MapString(m, "specialid"),
			UpdateTime: MapString(m, "publish_time"),
			Raw:        m,
		})
	}
	return items
}

// MVSearchItem is a normalized MV search result.
type MVSearchItem struct {
	Name      string
	Singer    string
	Hash      string
	MvID      string
	AudioID   string
	Duration  int64
	HashMark  string
	Title     string
	Raw       map[string]any
}

// ParseMVSearchItems extracts MV results (type=mv).
func ParseMVSearchItems(resp *Response) []MVSearchItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := AsMap(resp.Body["data"])
	lists := AsSlice(data["lists"])
	items := make([]MVSearchItem, 0, len(lists))
	for _, raw := range lists {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		items = append(items, MVSearchItem{
			Name:     MapString(m, "MvName", "FileName"),
			Singer:   MapString(m, "SingerName"),
			Hash:     strings.ToLower(MapString(m, "MvHash")),
			MvID:     MapString(m, "MvID"),
			AudioID:  MapString(m, "AudioID"),
			Duration: MapInt64(m, "Duration"),
			HashMark: MapString(m, "MvHashMark"),
			Title:    MapString(m, "FileName"),
			Raw:      m,
		})
	}
	return items
}

// AlbumSearchItem is a normalized album search result.
type AlbumSearchItem struct {
	Name      string
	Singer    string
	AlbumID   string
	SongCount int64
	Publish   string
	Raw       map[string]any
}

// ParseAlbumSearchItems extracts album results.
func ParseAlbumSearchItems(resp *Response) []AlbumSearchItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := AsMap(resp.Body["data"])
	lists := AsSlice(data["lists"])
	items := make([]AlbumSearchItem, 0, len(lists))
	for _, raw := range lists {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		items = append(items, AlbumSearchItem{
			Name:      MapString(m, "albumname"),
			Singer:    MapString(m, "singer"),
			AlbumID:   MapString(m, "albumid", "album_id"),
			SongCount: MapInt64(m, "songcount"),
			Publish:   MapString(m, "publish_time"),
			Raw:       m,
		})
	}
	return items
}

// AuthorSearchItem is a normalized singer search result.
type AuthorSearchItem struct {
	Name       string
	AuthorID   string
	FansNum    int64
	AudioCount int64
	AlbumCount int64
	Raw        map[string]any
}

// ParseAuthorSearchItems extracts author results.
func ParseAuthorSearchItems(resp *Response) []AuthorSearchItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := AsMap(resp.Body["data"])
	lists := AsSlice(data["lists"])
	items := make([]AuthorSearchItem, 0, len(lists))
	for _, raw := range lists {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		items = append(items, AuthorSearchItem{
			Name:       MapString(m, "AuthorName"),
			AuthorID:   MapString(m, "AuthorId", "AuthorID"),
			FansNum:    MapInt64(m, "FansNum"),
			AudioCount: MapInt64(m, "AudioCount"),
			AlbumCount: MapInt64(m, "AlbumCount"),
			Raw:        m,
		})
	}
	return items
}

// LyricSearchItem is a normalized lyric search result.
type LyricSearchItem struct {
	Name      string
	Singer    string
	Hash      string
	AlbumID   string
	MixSongID string
	Duration  int64
	Raw       map[string]any
}

// ParseLyricSearchItems extracts lyric results.
func ParseLyricSearchItems(resp *Response) []LyricSearchItem {
	if resp == nil || resp.Body == nil {
		return nil
	}
	data := AsMap(resp.Body["data"])
	lists := AsSlice(data["lists"])
	items := make([]LyricSearchItem, 0, len(lists))
	for _, raw := range lists {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		items = append(items, LyricSearchItem{
			Name:      MapString(m, "SongName", "FileName"),
			Singer:    MapString(m, "SingerName"),
			Hash:      strings.ToLower(MapString(m, "FileHash")),
			AlbumID:   MapString(m, "AlbumID"),
			MixSongID: MapString(m, "MixSongID"),
			Duration:  MapInt64(m, "TimeLength", "Duration"),
			Raw:       m,
		})
	}
	return items
}

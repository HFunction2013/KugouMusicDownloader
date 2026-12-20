package kugou

import (
	"context"
	"strings"
)

type playlistDetailItem struct {
	GlobalCollectionID string `json:"global_collection_id"`
}

type playlistDetailReq struct {
	Data   []playlistDetailItem `json:"data"`
	UserID int64                `json:"userid"`
	Token  string               `json:"token"`
}

// PlaylistDetail fetches playlist metadata (playlist_detail.js).
func (c *Client) PlaylistDetail(ctx context.Context, ids []string) (*Response, error) {
	items := make([]playlistDetailItem, 0, len(ids))
	for _, id := range ids {
		items = append(items, playlistDetailItem{GlobalCollectionID: id})
	}
	body := playlistDetailReq{Data: items, UserID: c.Session.UserID, Token: c.Session.Token}
	return c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     DefaultBaseURL,
		URL:         "/v3/get_list_info",
		Data:        body,
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "pubsongs.kugou.com"},
	})
}

// PlaylistTracks fetches one page of playlist songs
// (playlist_track_all.js -> /pubsongs/v2/get_other_list_file_nofilt).
func (c *Client) PlaylistTracks(ctx context.Context, globalCollectionID string, page, pageSize int) (*Response, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 300
	}
	params := Params{
		"area_code":            1,
		"begin_idx":            (page - 1) * pageSize,
		"plat":                 1,
		"type":                 1,
		"mode":                 1,
		"personal_switch":      1,
		"extend_fields":        "abtags,hot_cmt,popularization",
		"pagesize":             pageSize,
		"global_collection_id": globalCollectionID,
	}
	return c.Request(ctx, RequestOptions{
		Method:      "GET",
		BaseURL:     DefaultBaseURL,
		URL:         "/pubsongs/v2/get_other_list_file_nofilt",
		Params:      params,
		EncryptType: "android",
	})
}

// UserPlaylists fetches the logged-in user's playlists (user_playlist.js).
func (c *Client) UserPlaylists(ctx context.Context, page, pageSize int) (*Response, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	body := struct {
		UserID   int64  `json:"userid"`
		Token    string `json:"token"`
		TotalVer int    `json:"total_ver"`
		Type     int    `json:"type"`
		Page     int    `json:"page"`
		PageSize int    `json:"pagesize"`
	}{
		UserID:   c.Session.UserID,
		Token:    c.Session.Token,
		TotalVer: 979,
		Type:     2,
		Page:     page,
		PageSize: pageSize,
	}
	return c.Request(ctx, RequestOptions{
		Method:  "POST",
		BaseURL: DefaultBaseURL,
		URL:     "/v7/get_all_list",
		Params: Params{
			"plat":   1,
			"userid": c.Session.UserID,
			"token":  c.Session.Token,
		},
		Data:        body,
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "cloudlist.service.kugou.com"},
	})
}

// PlaylistInfo is normalized playlist metadata.
type PlaylistInfo struct {
	GlobalID   string
	Name       string
	Creator    string
	Count      int64
	PlayCount  int64
	Intro      string
	Pic        string
	SpecialID  string
	UpdateTime int64
	Raw        map[string]any
}

// ParsePlaylistDetail extracts the first playlist from a detail response.
func ParsePlaylistDetail(resp *Response) *PlaylistInfo {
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
	return &PlaylistInfo{
		GlobalID:   MapString(m, "global_collection_id"),
		Name:       MapString(m, "name"),
		Creator:    MapString(m, "list_create_username", "nickname"),
		Count:      MapInt64(m, "count", "number", "collect_total"),
		PlayCount:  MapInt64(m, "play_count", "heat", "collect_total"),
		Intro:      MapString(m, "intro"),
		Pic:        MapString(m, "pic"),
		SpecialID:  MapString(m, "specialid"),
		UpdateTime: MapInt64(m, "update_time", "create_time"),
		Raw:        m,
	}
}

// PlaylistTrack is a normalized playlist song entry.
type PlaylistTrack struct {
	Hash      string
	AudioID   string
	MixSongID string
	AlbumID   string
	Name      string
	Singer    string
	SongName  string
	Duration  int64
	MVHash    string
	ExtName   string
	Privilege int64
	Raw       map[string]any
}

// PlaylistTracksPage is one page of playlist songs.
type PlaylistTracksPage struct {
	Total   int64
	HasMore bool
	Tracks  []PlaylistTrack
	Raw     map[string]any
}

// ParsePlaylistTracks extracts tracks from /pubsongs/v2/get_other_list_file_nofilt.
func ParsePlaylistTracks(resp *Response) *PlaylistTracksPage {
	page := &PlaylistTracksPage{}
	if resp == nil || resp.Body == nil {
		return page
	}
	data := resp.DataMap()
	page.Raw = data
	page.Total = MapInt64(data, "count", "total")
	songs := AsSlice(data["songs"])
	for _, raw := range songs {
		m := AsMap(raw)
		if m == nil {
			continue
		}
		hash := strings.ToLower(MapString(m, "hash"))
		if hash == "" || MapBool(m["shield"]) {
			continue
		}
		name := MapString(m, "name", "filename")
		singer := ""
		singerNames := []string{}
		for _, si := range AsSlice(m["singerinfo"]) {
			sm := AsMap(si)
			if n := MapString(sm, "name"); n != "" {
				singerNames = append(singerNames, n)
			}
		}
		if len(singerNames) > 0 {
			singer = strings.Join(singerNames, "、")
		} else if sn := MapString(m, "singername"); sn != "" {
			singer = sn
		}
		songName := name
		if singer != "" && strings.HasPrefix(name, singer+" - ") {
			songName = strings.TrimPrefix(name, singer+" - ")
		} else if idx := strings.Index(name, " - "); idx > 0 {
			if singer == "" {
				singer = name[:idx]
			}
			songName = name[idx+3:]
		}
		// album_audio_id (also called MixSongID/audioid) is "mixsongid" in
		// playlist responses. The legacy "audio_id" field identifies a different
		// identifier and points lyrics/MV lookup at unrelated songs.
		mixSongID := MapString(m, "mixsongid", "audio_id")
		page.Tracks = append(page.Tracks, PlaylistTrack{
			Hash:      hash,
			AudioID:   mixSongID,
			MixSongID: mixSongID,
			AlbumID:   MapString(m, "album_id"),
			Name:      name,
			Singer:    singer,
			SongName:  songName,
			Duration:  MapInt64(m, "timelen", "duration"),
			MVHash:    strings.ToLower(MapString(m, "mvhash")),
			ExtName:   MapString(m, "extname"),
			Privilege: MapInt64(m, "privilege"),
			Raw:       m,
		})
	}
	begin := MapInt64(data, "begin_idx")
	if begin == 0 && len(page.Raw) > 0 {
		// Some responses only include begin_idx when paginated; fall back.
	}
	page.HasMore = len(songs) > 0 && (page.Total == 0 || begin+int64(len(songs)) < page.Total)
	return page
}

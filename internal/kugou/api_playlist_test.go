package kugou

import "testing"

func TestParsePlaylistTracksPrefersMixSongIDForAlbumAudioID(t *testing.T) {
	resp := &Response{Body: map[string]any{
		"status": 1,
		"data": map[string]any{
			"count": 2, "begin_idx": 0,
			"songs": []any{
				map[string]any{
					"hash": "AAA", "name": "解忧草 - 梨花颂", "singername": "解忧草",
					"album_id": "1", "audio_id": "67496985", "mixsongid": "249351438", "timelen": 236000,
				},
				map[string]any{
					"hash": "BBB", "name": "Legacy - Song", "singername": "Legacy",
					"album_id": "2", "audio_id": "12345", "timelen": 180000,
				},
			},
		},
	}}
	page := ParsePlaylistTracks(resp)
	if len(page.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(page.Tracks))
	}
	if page.Tracks[0].AudioID != "249351438" || page.Tracks[0].MixSongID != "249351438" {
		t.Fatalf("expected mixsongid as album_audio_id, got audio=%q mix=%q", page.Tracks[0].AudioID, page.Tracks[0].MixSongID)
	}
	if page.Tracks[1].AudioID != "12345" {
		t.Fatalf("expected legacy fallback audio_id, got %q", page.Tracks[1].AudioID)
	}
}

package kugou

import (
	"reflect"
	"testing"
)

func TestBuildQualityVipConceptFreeListen(t *testing.T) {
	resource := map[string]any{
		"hash":           "abc",
		"album_id":       "973001",
		"album_audio_id": "32155307",
		"name":           "BEYOND - 海阔天空",
		"singername":     "BEYOND",
		"albumname":      "乐与怒",
		"trans_param": map[string]any{
			"ogg_128_hash":     "OGG128HASH",
			"ogg_128_filesize": "5198360",
		},
		"relate_goods": []any{
			map[string]any{"quality": "128", "level": 2, "privilege": 10, "status": 0, "pay_type": 3, "info": map[string]any{"filesize": 5198360, "bitrate": 128, "extname": "mp3"}, "hash": "MP3HASH"},
			map[string]any{"quality": "320", "level": 4, "privilege": 10, "status": 0, "pay_type": 3, "info": map[string]any{"filesize": 13268074, "bitrate": 320, "extname": "mp3"}, "hash": "MP3320"},
			map[string]any{"quality": "flac", "level": 5, "privilege": 0, "status": 1, "pay_type": 0, "info": map[string]any{"filesize": 32879211, "bitrate": 809, "extname": "flac"}, "hash": "FLACHASH"},
		},
	}
	info := buildQualityVip("abc", "973001", "32155307", resource, []string{"128", "320", "flac", "high"})
	if !info.FreeListen || info.FreeSong {
		t.Fatalf("free_listen/free_song mismatch: %+v", info)
	}
	if !reflect.DeepEqual(info.FreeQualities, []string{"128", "flac"}) {
		t.Errorf("free qualities: %v", info.FreeQualities)
	}
	if !reflect.DeepEqual(info.VipQualities, []string{"320"}) {
		t.Errorf("vip qualities: %v", info.VipQualities)
	}
	if !reflect.DeepEqual(info.MissingQualities, []string{"high"}) {
		t.Errorf("missing qualities: %v", info.MissingQualities)
	}
	if info.BestFreeQuality != "flac" {
		t.Errorf("best free quality: %q", info.BestFreeQuality)
	}
	qv128 := info.Qualities[0]
	if qv128.Hash != "OGG128HASH" || qv128.ExtName != "ogg" || qv128.Size != 5198360 || !qv128.FreeListen || !qv128.Obtainable || qv128.RequireVipType != "" {
		t.Errorf("unexpected 128 quality: %+v", qv128)
	}
	qv320 := info.Qualities[1]
	if qv320.RequireVipType != "concept" || qv320.Obtainable {
		t.Errorf("unexpected 320 quality: %+v", qv320)
	}
}

func TestBuildQualityVipSuvip(t *testing.T) {
	resource := map[string]any{
		"relate_goods": []any{
			map[string]any{"quality": "viper_tape", "level": 0, "privilege": 1, "status": 1, "info": map[string]any{"filesize": 100, "bitrate": 0, "extname": "flac"}, "hash": "VIPERTAPE"},
		},
	}
	info := buildQualityVip("abc", "", "", resource, []string{"viper_tape"})
	if !reflect.DeepEqual(info.SuperVipQualities, []string{"viper_tape"}) {
		t.Errorf("super vip qualities: %v", info.SuperVipQualities)
	}
	if info.Qualities[0].RequireVipType != "suvip" {
		t.Errorf("require vip type: %q", info.Qualities[0].RequireVipType)
	}
}

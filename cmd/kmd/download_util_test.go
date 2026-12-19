package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func TestNormalizeAndSanitize(t *testing.T) {
	if normalizeQuality("SQ") != "flac" || normalizeQuality("") != "auto" || normalizeQuality("128") != "128" {
		t.Fatal("normalizeQuality mismatch")
	}
	got := sanitizeFileName(`BEYOND: 海阔天空 / "Live"?*<>|\` + "\x01")
	if got == "" || !contains([]string{got}, got) {
		t.Fatal("sanitize returned empty")
	}
	for _, r := range got {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || r < 0x20 {
			t.Fatalf("invalid char left in %q", got)
		}
	}
	if stripKnownMediaExt("artist - song.mp3") != "artist - song" {
		t.Fatal("stripKnownMediaExt failed")
	}
	if extFromURL("http://cdn.example.com/path/file.flac?sign=abc") != ".flac" {
		t.Fatal("extFromURL failed")
	}
}

func TestAutoCandidates(t *testing.T) {
	c := &kugou.Client{Session: &kugou.Session{}}
	info := &kugou.PrivilegeInfo{
		Qualities: []kugou.QualityVip{
			{Quality: "128", Exists: true, Level: 2, Obtainable: true},
			{Quality: "320", Exists: true, Level: 4, NeedVip: true, RequireVipType: "concept"},
			{Quality: "flac", Exists: true, Level: 5, NeedVip: true, RequireVipType: "concept"},
			{Quality: "high", Exists: true, Level: 6, NeedVip: true, RequireVipType: "suvip"},
			{Quality: "viper_tape", Exists: true, Level: 0, NeedVip: true, RequireVipType: "suvip"},
		},
	}
	got := autoCandidates(c, info)
	if len(got) != 1 || got[0] != "128" {
		t.Fatalf("non-vip candidates = %v, want [128]", got)
	}
	c.Session.Token = "tok"
	c.Session.VipType = 5
	got = autoCandidates(c, info)
	if len(got) < 3 || got[0] != "flac" || !contains(got, "320") || !contains(got, "128") {
		t.Fatalf("vip candidates = %v, want flac then lower", got)
	}
	for _, q := range got {
		if q == "high" || q == "viper_tape" {
			t.Fatalf("suvip quality should not be auto-selected: %v", got)
		}
	}
}

func TestDownloadURLToFile(t *testing.T) {
	dir := t.TempDir()
	srv := newLocalServer(t, []byte("ID3fake-mp3-bytes"))
	ctx := context.Background()
	out := filepath.Join(dir, "out")
	p, n, err := downloadURLToFile(ctx, srv, out, "my song", "mp3", os.Stderr, true)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len("ID3fake-mp3-bytes")) || filepath.Ext(p) != ".mp3" {
		t.Fatalf("unexpected download result: %s %d", p, n)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "ID3fake-mp3-bytes" {
		t.Fatalf("unexpected content: %q", data)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(p)
		if st.Mode().Perm() != 0o644 {
			t.Fatalf("unexpected permissions: %v", st.Mode().Perm())
		}
	}
	// Second download with same name must not overwrite.
	p2, _, err := downloadURLToFile(ctx, srv, out, "my song", "mp3", os.Stderr, true)
	if err != nil {
		t.Fatal(err)
	}
	if p2 == p {
		t.Fatal("expected unique output path")
	}
}

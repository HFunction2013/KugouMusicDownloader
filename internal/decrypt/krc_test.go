package decrypt

import (
	"bytes"
	"compress/zlib"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func encodeTestKRC(t *testing.T, plain []byte) []byte {
	t.Helper()
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out := append([]byte("krc1"), zbuf.Bytes()...)
	for i := len(krcMagic); i < len(out); i++ {
		out[i] ^= krcKey[(i-len(krcMagic))%len(krcKey)]
	}
	return out
}

func TestDecryptKRCRoundTrip(t *testing.T) {
	plain := []byte("[ti:海阔天空]\n[ar:BEYOND]\n[00:19.34]今天我\n[00:22.99]寒夜里看雪飘过\n")
	enc := encodeTestKRC(t, plain)
	if !IsKRCBytes(enc) {
		t.Fatal("encoded KRC magic not detected")
	}
	got, err := DecryptKRC(enc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted mismatch:\n got %q\nwant %q", got, plain)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "song.krc")
	if err := os.WriteFile(path, enc, 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsKRCFile(path) {
		t.Fatal("IsKRCFile returned false")
	}
	got, err = DecryptKRCFile(path)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("DecryptKRCFile: %q %v", got, err)
	}
}

func TestDecryptKRCInvalid(t *testing.T) {
	if _, err := DecryptKRC([]byte("plain text")); !errors.Is(err, ErrNotKRC) {
		t.Fatalf("want ErrNotKRC, got %v", err)
	}
	if _, err := DecryptKRC(append([]byte("krc1"), 1, 2, 3)); err == nil {
		t.Fatal("expected error for corrupt payload")
	}
	if IsKRCFile(filepath.Join(t.TempDir(), "missing.krc")) {
		t.Fatal("missing file should not be KRC")
	}
}

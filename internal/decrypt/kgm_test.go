package decrypt

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func kugouMD5(b []byte) []byte {
	digest := md5.Sum(b)
	ret := make([]byte, 16)
	for i := 0; i < md5.Size; i += 2 {
		ret[i] = digest[14-i]
		ret[i+1] = digest[14-i+1]
	}
	return ret
}

func xorCollapse(i uint32) byte {
	return byte(i) ^ byte(i>>8) ^ byte(i>>16) ^ byte(i>>24)
}

func encryptKGMv3(plain []byte, fileKey []byte) []byte {
	slotBox := kugouMD5([]byte{0x6C, 0x2C, 0x2F, 0x27})
	fileBox := append(kugouMD5(fileKey), 0x6b)
	cipherAudio := make([]byte, len(plain))
	for i := 0; i < len(plain); i++ {
		p1 := plain[i] ^ xorCollapse(uint32(i))
		x2 := p1 ^ slotBox[i%len(slotBox)]
		// inverse of x ^ (x << 4) on 8 bits is itself
		x1 := x2 ^ ((x2 & 0x0F) << 4)
		cipherAudio[i] = x1 ^ fileBox[i%len(fileBox)]
	}
	magic := []byte{
		0x7C, 0xD5, 0x32, 0xEB, 0x86, 0x02, 0x7F, 0x4B,
		0xA8, 0xAF, 0xA6, 0x8E, 0x0F, 0xFF, 0x99, 0x14,
	}
	header := make([]byte, 0x3c)
	copy(header[0:16], magic)
	binary.LittleEndian.PutUint32(header[16:20], 0x3c) // AudioOffset
	binary.LittleEndian.PutUint32(header[20:24], 3)    // CryptoVersion
	binary.LittleEndian.PutUint32(header[24:28], 1)    // CryptoSlot
	// CryptoTestData [28:44] zeros
	copy(header[44:60], fileKey)
	return append(header, cipherAudio...)
}

func TestDecryptKGMv3RoundTrip(t *testing.T) {
	plain := append([]byte("fLaC"), bytes.Repeat([]byte("0123456789abcdef"), 500)...)
	fileKey := []byte("0123456789abcdef")
	enc := encryptKGMv3(plain, fileKey)

	dir := t.TempDir()
	src := filepath.Join(dir, "sample.kgm")
	if err := os.WriteFile(src, enc, 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsKGMFile(src) {
		t.Fatal("IsKGMFile should detect KGM magic")
	}
	dst, err := DecryptKGM(src, "", "")
	if err != nil {
		t.Fatalf("DecryptKGM: %v", err)
	}
	if filepath.Ext(dst) != ".flac" {
		t.Fatalf("expected .flac output, got %s", dst)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted bytes mismatch (len got=%d want=%d)", len(got), len(plain))
	}
}

func TestDecryptKGMNotEncrypted(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "plain.mp3")
	if err := os.WriteFile(src, []byte("ID3\x04\x00\x00\x00\x00\x00\x00hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsKGMFile(src) {
		t.Fatal("plain mp3 detected as KGM")
	}
	if _, err := DecryptKGM(src, "", ""); err == nil {
		t.Fatal("expected error for non-KGM file")
	}
	if SniffExt([]byte("fLaCxxxx")) != ".flac" || SniffExt([]byte("OggSxxxx")) != ".ogg" || SniffExt([]byte("ID3xxx")) != ".mp3" {
		t.Fatal("sniff mismatch")
	}
}

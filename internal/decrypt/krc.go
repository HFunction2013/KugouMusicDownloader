package decrypt

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrNotKRC is returned when a file does not start with the KRC magic.
var ErrNotKRC = errors.New("not a KRC lyric file")

// krcMagic is the four-byte header of encrypted Kugou KRC lyrics.
var krcMagic = []byte("krc1")

// krcKey is the 16-byte repeating XOR key used by Kugou KRC v1 lyrics.
var krcKey = []byte{64, 71, 97, 119, 94, 50, 116, 71, 81, 54, 49, 45, 206, 210, 110, 105}

// IsKRCBytes reports whether data begins with the KRC magic header.
func IsKRCBytes(data []byte) bool {
	return len(data) >= len(krcMagic) && bytes.Equal(data[:len(krcMagic)], krcMagic)
}

// DecryptKRC decodes a KRC lyric file: skip the 4-byte "krc1" header, XOR
// every byte with the repeating key, then zlib-inflate the result.
func DecryptKRC(data []byte) ([]byte, error) {
	if !IsKRCBytes(data) {
		return nil, ErrNotKRC
	}
	payload := make([]byte, len(data)-len(krcMagic))
	copy(payload, data[len(krcMagic):])
	for i := range payload {
		payload[i] ^= krcKey[i%len(krcKey)]
	}
	zr, err := zlib.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("krc zlib header: %w", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("krc zlib inflate: %w", err)
	}
	return out, nil
}

// IsKRCFile reports whether path begins with the KRC magic header.
func IsKRCFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(krcMagic))
	n, err := io.ReadFull(f, buf)
	return err == nil && n == len(krcMagic) && IsKRCBytes(buf)
}

// DecryptKRCFile reads and decrypts a KRC file into UTF-8 LRC text bytes.
func DecryptKRCFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecryptKRC(data)
}

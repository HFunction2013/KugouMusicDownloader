package decrypt

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"
	"unlock-music.dev/cli/algo/common"
	"unlock-music.dev/cli/algo/kgm"
)

var (
	kgmMagic = []byte{
		0x7C, 0xD5, 0x32, 0xEB, 0x86, 0x02, 0x7F, 0x4B,
		0xA8, 0xAF, 0xA6, 0x8E, 0x0F, 0xFF, 0x99, 0x14,
	}
	vprMagic = []byte{
		0x05, 0x28, 0xBC, 0x96, 0xE9, 0xE4, 0x5A, 0x43,
		0x91, 0xAA, 0xBD, 0xD0, 0x7A, 0xF5, 0x36, 0x31,
	}
)

// ErrNotKGM is returned when a file does not start with a KGM/VPR magic header.
var ErrNotKGM = errors.New("not a KGM/VPR encrypted file")

// IsKGMHeader reports whether b (at least 16 bytes) is a KGM/VPR header.
func IsKGMHeader(b []byte) bool {
	if len(b) < 16 {
		return false
	}
	for _, magic := range [][]byte{kgmMagic, vprMagic} {
		ok := true
		for i := range magic {
			if b[i] != magic[i] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// IsKGMFile reports whether path starts with a KGM/VPR magic header.
func IsKGMFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 16)
	n, err := io.ReadFull(f, buf)
	return err == nil && n == 16 && IsKGMHeader(buf)
}

// SniffExt guesses the audio/video extension from leading file bytes.
func SniffExt(b []byte) string {
	if len(b) >= 4 {
		switch string(b[:4]) {
		case "fLaC":
			return ".flac"
		case "OggS":
			return ".ogg"
		case "RIFF":
			if len(b) >= 12 && string(b[8:12]) == "WAVE" {
				return ".wav"
			}
			return ".riff"
		case "ID3":
			return ".mp3"
		case "MThd":
			return ".mid"
		}
	}
	if len(b) >= 8 && string(b[4:8]) == "ftyp" {
		brand := string(b[8:12])
		if strings.HasPrefix(brand, "M4A") || strings.HasPrefix(brand, "mp42") || strings.HasPrefix(brand, "isom") {
			return ".m4a"
		}
		if brand == "qt  " {
			return ".mov"
		}
		return ".m4a"
	}
	if len(b) >= 2 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0 {
		return ".mp3"
	}
	return ".mp3"
}

func stripKGMName(base string) string {
	lower := strings.ToLower(base)
	for _, suffix := range []string{".kgm.flac", ".vpr.flac", ".kgm.mp3", ".kgm.ogg", ".kgma", ".kgm", ".vpr"} {
		if strings.HasSuffix(lower, suffix) {
			return base[:len(base)-len(suffix)]
		}
	}
	return base
}

func uniquePath(dir, name string) string {
	candidate := filepath.Join(dir, name)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

// DecryptKGM decrypts a KGM/VPR/KGMA file into dstDir using unlock-music's
// KGM decoder. If dstDir is empty, the source file's directory is used.
// kggDB is only needed for crypto v5 files (Kugou Windows v11 KGG database).
func DecryptKGM(srcPath, dstDir, kggDB string) (string, error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory", srcPath)
	}
	if !IsKGMFile(srcPath) {
		return "", ErrNotKGM
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	if dstDir == "" {
		dstDir = filepath.Dir(srcPath)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}

	ext := filepath.Ext(srcPath)
	base := stripKGMName(filepath.Base(srcPath))
	dec := kgm.NewDecoder(&common.DecoderParams{
		Reader:          f,
		Extension:       strings.ToLower(ext),
		FilePath:        srcPath,
		Logger:          zap.NewNop(),
		KggDatabasePath: kggDB,
	})
	if err := dec.Validate(); err != nil {
		return "", fmt.Errorf("validate kgm %s: %w", filepath.Base(srcPath), err)
	}

	tmp, err := os.CreateTemp(dstDir, ".kmd-decrypt-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}

	bw := bufio.NewWriterSize(tmp, 256*1024)
	head := make([]byte, 512)
	headLen := 0
	buf := make([]byte, 128*1024)
	for {
		n, rerr := dec.Read(buf)
		if n > 0 {
			if headLen < len(head) {
				copyN := n
				if headLen+copyN > len(head) {
					copyN = len(head) - headLen
				}
				copy(head[headLen:], buf[:copyN])
				headLen += copyN
			}
			if _, werr := bw.Write(buf[:n]); werr != nil {
				cleanup()
				return "", werr
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			return "", rerr
		}
	}
	if err := bw.Flush(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", err
	}

	// Preserve an explicit audio extension from names like foo.kgm.flac,
	// otherwise append the sniffed extension.
	if filepath.Ext(base) == "" {
		base += SniffExt(head[:headLen])
	}
	outPath := uniquePath(dstDir, base)
	if err := os.Rename(tmpName, outPath); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	_ = os.Chmod(outPath, 0o644)
	return outPath, nil
}

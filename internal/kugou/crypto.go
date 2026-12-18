package kugou

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"mime"
	"strings"
	"sync"
)

const randomPool = "1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// MD5Hex returns the lowercase hex MD5 digest of data.
func MD5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// MD5HexString returns the lowercase hex MD5 digest of s.
func MD5HexString(s string) string {
	return MD5Hex([]byte(s))
}

func randomIndex(n int) int {
	if n <= 1 {
		return 0
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	return int(v % uint32(n))
}

// RandomString mirrors KuGouMusicApi's randomString: characters from [0-9A-Z].
func RandomString(n int) string {
	var sb strings.Builder
	sb.Grow(n)
	for i := 0; i < n; i++ {
		sb.WriteByte(randomPool[randomIndex(len(randomPool))])
	}
	return sb.String()
}

// RandomLowerString returns random characters from [0-9a-z].
func RandomLowerString(n int) string {
	return strings.ToLower(RandomString(n))
}

// JSONMarshalCompact marshals v to compact JSON without escaping HTML characters.
func JSONMarshalCompact(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return out, nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	pad := blockSize - len(data)%blockSize
	out := make([]byte, len(data)+pad)
	copy(out, data)
	for i := len(data); i < len(out); i++ {
		out[i] = byte(pad)
	}
	return out
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("invalid padded data length")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > blockSize || pad > len(data) {
		return nil, errors.New("invalid PKCS#7 padding")
	}
	for _, b := range data[len(data)-pad:] {
		if int(b) != pad {
			return nil, errors.New("invalid PKCS#7 padding bytes")
		}
	}
	return data[:len(data)-pad], nil
}

func aesCBCEncrypt(data []byte, key, iv []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	padded := pkcs7Pad(data, block.BlockSize())
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
	return out, nil
}

func aesCBCDecrypt(data []byte, key, iv []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data)%block.BlockSize() != 0 {
		return nil, errors.New("ciphertext is not a multiple of the block size")
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return pkcs7Unpad(out, block.BlockSize())
}

// CryptoAesEncryptHex encrypts data with AES-256-CBC (PKCS#7) using key and iv
// strings directly (32-byte and 16-byte UTF-8 keys) and returns lowercase hex.
func CryptoAesEncryptHex(data []byte, key, iv string) (string, error) {
	out, err := aesCBCEncrypt(data, []byte(key), []byte(iv))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(out), nil
}

// CryptoAesEncryptAuto mirrors cryptoAesEncrypt(data) without explicit key/iv:
// a random 16-char lowercase key is generated, AES key = md5(key) hex (32 ASCII
// bytes), IV = last 16 bytes of that hex string. It returns the hex ciphertext
// and the generated key.
func CryptoAesEncryptAuto(data []byte) (cipherHex string, key string, err error) {
	key = RandomLowerString(16)
	derived := MD5HexString(key)
	iv := derived[len(derived)-16:]
	cipherHex, err = CryptoAesEncryptHex(data, derived, iv)
	return cipherHex, key, err
}

// CryptoAesDecryptHex mirrors cryptoAesDecrypt(data, key) where data is hex
// ciphertext and key is the plain key whose MD5 hex forms the AES key/IV.
func CryptoAesDecryptHex(dataHex, key string) ([]byte, error) {
	derived := MD5HexString(key)
	iv := derived[len(derived)-16:]
	return CryptoAesDecryptHexWithIV(dataHex, derived, iv)
}

// CryptoAesDecryptHexWithIV decrypts hex ciphertext with explicit AES key/iv.
func CryptoAesDecryptHexWithIV(dataHex, key, iv string) ([]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(dataHex))
	if err != nil {
		return nil, err
	}
	return aesCBCDecrypt(raw, []byte(key), []byte(iv))
}

// CryptoAesDecryptRawWithIV decrypts raw ciphertext bytes with explicit key/iv.
func CryptoAesDecryptRawWithIV(raw []byte, key, iv string) ([]byte, error) {
	return aesCBCDecrypt(raw, []byte(key), []byte(iv))
}

var (
	litePubOnce sync.Once
	litePubKey  *rsa.PublicKey
	litePubErr  error
)

func getLitePublicKey() (*rsa.PublicKey, error) {
	litePubOnce.Do(func() {
		block, _ := pem.Decode([]byte(LitePublicKeyPEM))
		if block == nil {
			litePubErr = errors.New("failed to decode lite RSA public key PEM")
			return
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			litePubErr = err
			return
		}
		pub, ok := parsed.(*rsa.PublicKey)
		if !ok {
			litePubErr = errors.New("lite public key is not RSA")
			return
		}
		litePubKey = pub
	})
	return litePubKey, litePubErr
}

// RSAEncryptPaddedHex mirrors cryptoRSAEncrypt: the plaintext is right-padded
// with zero bytes to the RSA modulus size, treated as an unsigned big-endian
// integer, and raw-RSA encrypted (no PKCS#1 padding). Returns lowercase hex.
func RSAEncryptPaddedHex(data []byte) (string, error) {
	pub, err := getLitePublicKey()
	if err != nil {
		return "", err
	}
	keyLen := (pub.N.BitLen() + 7) / 8
	if len(data) > keyLen {
		return "", fmt.Errorf("data length %d exceeds RSA key size %d", len(data), keyLen)
	}
	block := make([]byte, keyLen)
	copy(block, data)
	m := new(big.Int).SetBytes(block)
	c := new(big.Int).Exp(m, big.NewInt(int64(pub.E)), pub.N)
	cb := c.Bytes()
	out := make([]byte, keyLen)
	copy(out[keyLen-len(cb):], cb)
	return hex.EncodeToString(out), nil
}

// RSAEncryptPKCS1v15Hex mirrors rsaEncrypt2 (node-forge RSAES-PKCS1-V1_5).
func RSAEncryptPKCS1v15Hex(data []byte) (string, error) {
	pub, err := getLitePublicKey()
	if err != nil {
		return "", err
	}
	enc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, data)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(enc), nil
}

// PlaylistAesEncrypt mirrors playlistAesEncrypt: a random 6-char lowercase key
// derives a 16-byte ASCII AES key and IV via md5(key); the ciphertext is
// returned as standard base64.
func PlaylistAesEncrypt(data []byte) (strB64 string, key string, err error) {
	key = RandomLowerString(6)
	digest := MD5HexString(key)
	encKey := []byte(digest[:16])
	iv := []byte(digest[16:32])
	out, err := aesCBCEncrypt(data, encKey, iv)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(out), key, nil
}

// PlaylistAesDecryptRaw decrypts raw ciphertext bytes produced by
// playlistAesEncrypt.
func PlaylistAesDecryptRaw(raw []byte, key string) ([]byte, error) {
	digest := MD5HexString(key)
	return aesCBCDecrypt(raw, []byte(digest[:16]), []byte(digest[16:32]))
}

// PlaylistAesDecryptBase64 decrypts base64 ciphertext.
func PlaylistAesDecryptBase64(b64 string, key string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		// Some endpoints return URL-safe or unpadded base64.
		if raw2, err2 := base64.RawStdEncoding.DecodeString(strings.TrimSpace(b64)); err2 == nil {
			raw = raw2
		} else {
			return nil, err
		}
	}
	return PlaylistAesDecryptRaw(raw, key)
}

// CalculateMid mirrors calculateMid: md5(str) interpreted as a hex big integer
// and formatted in decimal.
func CalculateMid(str string) string {
	digest := MD5HexString(str)
	n := new(big.Int)
	n.SetString(digest, 16)
	return n.String()
}

// GenerateUUIDv4 returns a random RFC 4122 version 4 UUID string.
func GenerateUUIDv4() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// IsUUIDv4 reports whether s looks like a version 4 UUID.
func IsUUIDv4(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		case 14:
			if r != '4' {
				return false
			}
		case 19:
			if !strings.ContainsRune("89abAB", r) {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}

// splitLyricExtension is a tiny helper used only for extension guessing.
func extensionFromContentType(ct string) string {
	ct = strings.TrimSpace(ct)
	if ct == "" {
		return ""
	}
	if idx := strings.Index(ct, ";"); idx >= 0 {
		ct = ct[:idx]
	}
	ct = strings.TrimSpace(ct)
	if exts, err := mime.ExtensionsByType(ct); err == nil && len(exts) > 0 {
		return exts[0]
	}
	switch ct {
	case "audio/mpeg":
		return ".mp3"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "video/mp4":
		return ".mp4"
	case "audio/mp4", "audio/m4a":
		return ".m4a"
	}
	return ""
}

func nowMillis() int64 {
	return timeNowMillis()
}

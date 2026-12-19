package kugou

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Session holds persistent device identifiers and login state. It mirrors the
// cookies used by KuGouMusicApi (KUGOU_API_* plus token/userid/vip/t1/auth).
type Session struct {
	Platform string `json:"platform,omitempty"`
	GUID     string `json:"guid,omitempty"`
	MID      string `json:"mid,omitempty"`
	Dev      string `json:"dev,omitempty"`
	Mac      string `json:"mac,omitempty"`
	Webgl    string `json:"webgl,omitempty"`
	Dfid     string `json:"dfid,omitempty"`

	Token    string `json:"token,omitempty"`
	UserID   int64  `json:"userid,omitempty"`
	VipType  int    `json:"vip_type,omitempty"`
	VipToken string `json:"vip_token,omitempty"`
	T1       string `json:"t1,omitempty"`
	Auth     string `json:"auth,omitempty"`

	// LastVipClaimDay records the YYYY-MM-DD (CST) when the automatic daily
	// Concept VIP claim was last completed for this account.
	LastVipClaimDay string `json:"last_vip_claim_day,omitempty"`
}

// LoggedIn reports whether a token is stored.
func (s *Session) LoggedIn() bool { return s.Token != "" }

// ClearSession removes login-only fields while keeping the device identity.
func (s *Session) ClearSession() {
	s.Dfid = ""
	s.Token = ""
	s.UserID = 0
	s.VipType = 0
	s.VipToken = ""
	s.T1 = ""
	s.Auth = ""
	s.LastVipClaimDay = ""
}

// DefaultConfigPath returns the per-user config file path.
func DefaultConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("KMD_CONFIG")); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "kugou-music-downloader", "config.json")
}

func newDeviceSession() (*Session, error) {
	uuid, err := GenerateUUIDv4()
	if err != nil {
		return nil, err
	}
	guid := MD5HexString(uuid)
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	webgl := strconv.FormatUint(binary.BigEndian.Uint64(b), 10)
	return &Session{
		Platform: PlatformName,
		GUID:     guid,
		MID:      CalculateMid(guid),
		Dev:      strings.ToUpper(RandomString(10)),
		Mac:      "02:00:00:00:00:00",
		Webgl:    webgl,
	}, nil
}

// LoadOrCreateSession loads the session from path, creating a new device
// identity and saving it when the file does not exist.
func LoadOrCreateSession(path string) (*Session, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		var s Session
		if err := json.Unmarshal(data, &s); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", path, err)
		}
		if s.Platform == "" {
			s.Platform = PlatformName
		}
		if s.GUID == "" {
			ns, err := newDeviceSession()
			if err != nil {
				return nil, err
			}
			s.GUID = ns.GUID
			s.MID = ns.MID
			s.Dev = ns.Dev
			s.Mac = ns.Mac
			s.Webgl = ns.Webgl
		}
		if s.MID == "" {
			s.MID = CalculateMid(s.GUID)
		}
		if s.Dev == "" {
			s.Dev = strings.ToUpper(RandomString(10))
		}
		if s.Mac == "" {
			s.Mac = "02:00:00:00:00:00"
		}
		if s.Webgl == "" {
			ns, err := newDeviceSession()
			if err == nil {
				s.Webgl = ns.Webgl
			}
		}
		return &s, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	s, err := newDeviceSession()
	if err != nil {
		return nil, err
	}
	if err := SaveSession(path, s); err != nil {
		return nil, err
	}
	return s, nil
}

// SaveSession writes the session to path with 0600 permissions.
func SaveSession(path string, s *Session) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

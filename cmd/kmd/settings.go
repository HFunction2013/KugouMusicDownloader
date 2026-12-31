package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

const (
	minDownloadThreads     = 1
	maxDownloadThreads     = 64
	defaultDownloadThreads = 4
	defaultDownloadQuality = "auto"
)

const settingsFileName = "settings.ini"

type appSettings struct {
	Threads int
	Quality string
}

func defaultSettings() appSettings {
	return appSettings{Threads: defaultDownloadThreads, Quality: defaultDownloadQuality}
}

func validateThreads(n int) error {
	if n < minDownloadThreads || n > maxDownloadThreads {
		return fmt.Errorf("threads must be between %d and %d", minDownloadThreads, maxDownloadThreads)
	}
	return nil
}

func validateQualitySetting(q string) (string, error) {
	if strings.TrimSpace(q) == "" {
		return "", fmt.Errorf("quality must not be empty")
	}
	v := normalizeQuality(q)
	if !isValidQuality(v) {
		return "", fmt.Errorf("invalid quality %q (expected auto, %s)", q, strings.Join(qualityOrderAsc, ", "))
	}
	return v, nil
}

func qualityOptions() []string {
	return append([]string{defaultDownloadQuality}, qualityOrderAsc...)
}

func executableDir() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "."
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	return filepath.Dir(exe)
}

// portableConfigPath is the config/session file next to the executable.
func portableConfigPath() string {
	return filepath.Join(executableDir(), "config.json")
}

// portableModeActive reports whether a portable config exists next to the binary.
func portableModeActive() bool {
	fi, err := os.Stat(portableConfigPath())
	return err == nil && !fi.IsDir()
}

// resolveConfigPath picks the active config path: --config (handled by caller),
// KMD_CONFIG env, portable config next to the executable, or the per-user config.
func resolveConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("KMD_CONFIG")); p != "" {
		return p
	}
	if portableModeActive() {
		return portableConfigPath()
	}
	return kugou.DefaultConfigPath()
}

func settingsPathForConfig(configPath string) string {
	if strings.TrimSpace(configPath) == "" {
		configPath = resolveConfigPath()
	}
	return filepath.Join(filepath.Dir(configPath), settingsFileName)
}

func readSettingsFile(path string) (appSettings, error) {
	st := defaultSettings()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	section := ""
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		if section == "" || section == "download" {
			switch key {
			case "threads":
				n, err := strconv.Atoi(val)
				if err != nil {
					return st, fmt.Errorf("invalid threads value %q in %s", val, path)
				}
				if err := validateThreads(n); err != nil {
					return st, fmt.Errorf("%s in %s", err, path)
				}
				st.Threads = n
			case "quality":
				q, err := validateQualitySetting(val)
				if err != nil {
					return st, fmt.Errorf("%s in %s", err, path)
				}
				st.Quality = q
			}
		}
	}
	return st, nil
}

func writeSettingsFile(path string, st appSettings) error {
	if err := validateThreads(st.Threads); err != nil {
		return err
	}
	q, err := validateQualitySetting(st.Quality)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	text := fmt.Sprintf("[download]\nthreads = %d\nquality = %s\n", st.Threads, q)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadSettingsForConfig(configPath string) appSettings {
	st, err := readSettingsFile(settingsPathForConfig(configPath))
	if err != nil {
		return defaultSettings()
	}
	if err := validateThreads(st.Threads); err != nil {
		return defaultSettings()
	}
	q, err := validateQualitySetting(st.Quality)
	if err != nil {
		st.Quality = defaultDownloadQuality
	} else {
		st.Quality = q
	}
	return st
}

func saveSettingsForConfig(configPath string, st appSettings) error {
	if err := validateThreads(st.Threads); err != nil {
		return err
	}
	q, err := validateQualitySetting(st.Quality)
	if err != nil {
		return err
	}
	st.Quality = q
	return writeSettingsFile(settingsPathForConfig(configPath), st)
}

func saveThreadsForConfig(configPath string, threads int) error {
	st := loadSettingsForConfig(configPath)
	st.Threads = threads
	return saveSettingsForConfig(configPath, st)
}

func saveQualityForConfig(configPath, quality string) error {
	q, err := validateQualitySetting(quality)
	if err != nil {
		return err
	}
	st := loadSettingsForConfig(configPath)
	st.Quality = q
	return saveSettingsForConfig(configPath, st)
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func copyFilePreserveMode(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// moveFileWithBackup moves src to dst; any existing dst is renamed to dst+".bak"
// first so toggling portable mode never silently destroys existing login data.
func moveFileWithBackup(src, dst string) error {
	if src == dst || !fileExists(src) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if fileExists(dst) {
		backup := dst + ".bak"
		_ = os.Remove(backup)
		if err := os.Rename(dst, backup); err != nil {
			if err := copyFilePreserveMode(dst, backup); err != nil {
				return fmt.Errorf("backup %s: %w", dst, err)
			}
			_ = os.Remove(dst)
		}
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		// Cross-device rename: copy then remove the source.
		if cerr := copyFilePreserveMode(src, dst); cerr != nil {
			return fmt.Errorf("move %s -> %s: %w", src, dst, cerr)
		}
		if rerr := os.Remove(src); rerr != nil {
			return fmt.Errorf("remove source %s: %w", src, rerr)
		}
		return nil
	}
	return nil
}

// enablePortableMode moves the login config and settings.ini to the portable
// location next to the executable. It creates a fresh portable config when
// neither source nor destination exists.
func enablePortableMode(nonPortableConfig, portableConfig string) (bool, bool, error) {
	if nonPortableConfig == portableConfig {
		return false, false, nil
	}
	movedConfig := false
	if fileExists(nonPortableConfig) {
		if err := moveFileWithBackup(nonPortableConfig, portableConfig); err != nil {
			return false, false, err
		}
		movedConfig = true
	} else if !fileExists(portableConfig) {
		if _, err := kugou.LoadOrCreateSession(portableConfig); err != nil {
			return false, false, err
		}
	}
	movedSettings := false
	srcSettings := settingsPathForConfig(nonPortableConfig)
	dstSettings := settingsPathForConfig(portableConfig)
	if fileExists(srcSettings) {
		if err := moveFileWithBackup(srcSettings, dstSettings); err != nil {
			return movedConfig, false, err
		}
		movedSettings = true
	}
	return movedConfig, movedSettings, nil
}

// disablePortableMode moves the portable login config and settings.ini back to
// the standard non-portable location.
func disablePortableMode(nonPortableConfig, portableConfig string) (bool, bool, error) {
	if nonPortableConfig == portableConfig || !fileExists(portableConfig) {
		return false, false, nil
	}
	if err := moveFileWithBackup(portableConfig, nonPortableConfig); err != nil {
		return false, false, err
	}
	movedSettings := false
	srcSettings := settingsPathForConfig(portableConfig)
	dstSettings := settingsPathForConfig(nonPortableConfig)
	if fileExists(srcSettings) {
		if err := moveFileWithBackup(srcSettings, dstSettings); err != nil {
			return true, false, err
		}
		movedSettings = true
	}
	return true, movedSettings, nil
}

func settingsInfoForConfig(configPath string) map[string]any {
	st := loadSettingsForConfig(configPath)
	return map[string]any{
		"threads":         st.Threads,
		"min_threads":     minDownloadThreads,
		"max_threads":     maxDownloadThreads,
		"quality":         st.Quality,
		"default_quality": defaultDownloadQuality,
		"quality_options": qualityOptions(),
		"settings_path":   settingsPathForConfig(configPath),
		"config_path":     configPath,
		"portable":        portableModeActive(),
	}
}

type guiSettingsRequest struct {
	Threads *int    `json:"threads"`
	Quality *string `json:"quality"`
}

func (s *guiServer) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, settingsInfoForConfig(s.c.ConfigPath))
	case http.MethodPost:
		var in guiSettingsRequest
		if err := decodeJSONBody(r, &in); err != nil {
			writeJSONError(w, http.StatusBadRequest, err)
			return
		}
		if in.Threads == nil && in.Quality == nil {
			writeJSONError(w, http.StatusBadRequest, errors.New("missing settings fields"))
			return
		}
		st := loadSettingsForConfig(s.c.ConfigPath)
		if in.Threads != nil {
			if err := validateThreads(*in.Threads); err != nil {
				writeJSONError(w, http.StatusBadRequest, err)
				return
			}
			st.Threads = *in.Threads
		}
		if in.Quality != nil {
			q, err := validateQualitySetting(*in.Quality)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err)
				return
			}
			st.Quality = q
		}
		if err := saveSettingsForConfig(s.c.ConfigPath, st); err != nil {
			writeJSONError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, settingsInfoForConfig(s.c.ConfigPath))
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

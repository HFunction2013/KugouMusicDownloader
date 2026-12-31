package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func (a *app) cmdPortable(ctx context.Context, args []string) error {
	fs := newFlagSet("portable")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return fmt.Errorf("usage: kmd portable on|off|status")
	}
	mode := "status"
	if len(pos) == 1 {
		mode = strings.ToLower(strings.TrimSpace(pos[0]))
	}
	portableCfg := portableConfigPath()
	nonPortableCfg := kugou.DefaultConfigPath()

	switch mode {
	case "status":
		active := portableCfg
		if !portableModeActive() {
			if strings.TrimSpace(a.opts.ConfigPath) != "" {
				active = a.opts.ConfigPath
			} else {
				active = nonPortableCfg
			}
		}
		printPortableState(active)
		return nil
	case "on":
		if portableModeActive() && (a.opts.ConfigPath == "" || a.opts.ConfigPath == portableCfg) {
			fmt.Println("Portable mode is already ON.")
			printPortableState(portableCfg)
			return nil
		}
		src := nonPortableCfg
		if a.opts.ConfigPath != "" && a.opts.ConfigPath != portableCfg && fileExists(a.opts.ConfigPath) {
			src = a.opts.ConfigPath
		}
		movedCfg, movedSettings, err := enablePortableMode(src, portableCfg)
		if err != nil {
			return fmt.Errorf("enable portable mode: %w", err)
		}
		fmt.Println("Portable mode: ON")
		if movedCfg {
			fmt.Printf("Moved login config: %s -> %s\n", src, portableCfg)
		} else {
			fmt.Printf("Portable config already present or created: %s\n", portableCfg)
		}
		if movedSettings {
			fmt.Printf("Moved settings.ini -> %s\n", settingsPathForConfig(portableCfg))
		}
		printPortableState(portableCfg)
		return nil
	case "off":
		if !portableModeActive() {
			fmt.Println("Portable mode is already OFF.")
			printPortableState(a.opts.ConfigPath)
			return nil
		}
		dst := nonPortableCfg
		if a.opts.ConfigPath != "" && a.opts.ConfigPath != portableCfg {
			// Respect an explicit --config destination only when it is not the portable path.
			dst = a.opts.ConfigPath
		}
		movedCfg, movedSettings, err := disablePortableMode(dst, portableCfg)
		if err != nil {
			return fmt.Errorf("disable portable mode: %w", err)
		}
		fmt.Println("Portable mode: OFF")
		if movedCfg {
			fmt.Printf("Moved login config: %s -> %s\n", portableCfg, dst)
		}
		if movedSettings {
			fmt.Printf("Moved settings.ini -> %s\n", settingsPathForConfig(dst))
		}
		printPortableState(dst)
		return nil
	default:
		return fmt.Errorf("usage: kmd portable on|off|status")
	}
}

func printPortableState(configPath string) {
	state := "OFF"
	if portableModeActive() {
		state = "ON"
	}
	st := loadSettingsForConfig(configPath)
	fmt.Printf("Portable mode: %s\n", state)
	fmt.Printf("Config file: %s\n", configPath)
	fmt.Printf("Settings file: %s (threads=%d, quality=%s)\n", settingsPathForConfig(configPath), st.Threads, st.Quality)
	if fileExists(configPath) {
		if sess, err := kugou.LoadOrCreateSession(configPath); err == nil && sess.LoggedIn() {
			fmt.Printf("Login session: present (userid=%d)\n", sess.UserID)
		}
	}
}

func (a *app) cmdSettings(ctx context.Context, args []string) error {
	fs := newFlagSet("settings")
	jsonOut := fs.Bool("json", false, "output JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 || strings.EqualFold(pos[0], "show") {
		info := settingsInfoForConfig(a.opts.ConfigPath)
		if *jsonOut {
			printJSON(os.Stdout, info)
			return nil
		}
		fmt.Printf("Config file: %v\n", info["config_path"])
		fmt.Printf("Settings file: %v\n", info["settings_path"])
		fmt.Printf("Portable mode: %v\n", info["portable"])
		fmt.Printf("Download threads: %v (range %d-%d, default %d)\n", info["threads"], minDownloadThreads, maxDownloadThreads, defaultDownloadThreads)
		fmt.Printf("Download quality: %v (default %s; options: %s)\n", info["quality"], defaultDownloadQuality, strings.Join(qualityOptions(), ", "))
		return nil
	}
	if strings.EqualFold(pos[0], "threads") {
		if len(pos) == 1 {
			st := loadSettingsForConfig(a.opts.ConfigPath)
			fmt.Printf("Download threads: %d\nSettings file: %s\n", st.Threads, settingsPathForConfig(a.opts.ConfigPath))
			return nil
		}
		if len(pos) > 2 {
			return fmt.Errorf("usage: kmd settings threads <N>")
		}
		n, err := strconv.Atoi(strings.TrimSpace(pos[1]))
		if err != nil {
			return fmt.Errorf("invalid threads %q", pos[1])
		}
		if err := saveThreadsForConfig(a.opts.ConfigPath, n); err != nil {
			return err
		}
		fmt.Printf("Download threads set to %d\nSettings file: %s\n", n, settingsPathForConfig(a.opts.ConfigPath))
		return nil
	}
	if strings.EqualFold(pos[0], "quality") {
		if len(pos) == 1 {
			st := loadSettingsForConfig(a.opts.ConfigPath)
			fmt.Printf("Download quality: %s\nSettings file: %s\n", st.Quality, settingsPathForConfig(a.opts.ConfigPath))
			return nil
		}
		if len(pos) > 2 {
			return fmt.Errorf("usage: kmd settings quality <auto|128|320|flac|high|super|viper_clear|viper_tape|viper_atmos|multitrack>")
		}
		if err := saveQualityForConfig(a.opts.ConfigPath, pos[1]); err != nil {
			return err
		}
		st := loadSettingsForConfig(a.opts.ConfigPath)
		fmt.Printf("Download quality set to %s\nSettings file: %s\n", st.Quality, settingsPathForConfig(a.opts.ConfigPath))
		return nil
	}
	if strings.EqualFold(pos[0], "set") && len(pos) == 3 {
		switch strings.ToLower(pos[1]) {
		case "threads":
			n, err := strconv.Atoi(strings.TrimSpace(pos[2]))
			if err != nil {
				return fmt.Errorf("invalid threads %q", pos[2])
			}
			if err := saveThreadsForConfig(a.opts.ConfigPath, n); err != nil {
				return err
			}
			fmt.Printf("Download threads set to %d\nSettings file: %s\n", n, settingsPathForConfig(a.opts.ConfigPath))
			return nil
		case "quality":
			if err := saveQualityForConfig(a.opts.ConfigPath, pos[2]); err != nil {
				return err
			}
			st := loadSettingsForConfig(a.opts.ConfigPath)
			fmt.Printf("Download quality set to %s\nSettings file: %s\n", st.Quality, settingsPathForConfig(a.opts.ConfigPath))
			return nil
		}
	}
	return fmt.Errorf("usage: kmd settings [show] | kmd settings threads <N> | kmd settings quality <value>")
}

func (a *app) cmdThreads(ctx context.Context, args []string) error {
	pos := make([]string, 0, len(args)+1)
	pos = append(pos, "threads")
	pos = append(pos, args...)
	return a.cmdSettings(ctx, pos)
}

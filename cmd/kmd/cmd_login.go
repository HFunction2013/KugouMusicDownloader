package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
	"github.com/mdp/qrterminal/v3"
)

func (a *app) cmdLogin(ctx context.Context, args []string) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fs := newFlagSet("login qr")
		wait := fs.Duration("wait", 180*time.Second, "how long to wait for QR scan")
		if err := fs.Parse(args); err != nil {
			return err
		}
		return a.loginQR(ctx, c, *wait)
	}
	switch args[0] {
	case "qr":
		fs := newFlagSet("login qr")
		wait := fs.Duration("wait", 180*time.Second, "how long to wait for QR scan")
		if _, err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		return a.loginQR(ctx, c, *wait)
	case "phone", "sms":
		fs := newFlagSet("login phone")
		code := fs.String("code", "", "SMS verification code (skip sending when provided)")
		pos, err := parseInterspersed(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return fmt.Errorf("usage: kmd login phone <mobile> [--code <code>]")
		}
		mobile := strings.TrimSpace(pos[0])
		if *code == "" {
			if _, err := c.SendCaptcha(ctx, mobile); err != nil {
				printAPIErrorHints(err)
				return fmt.Errorf("send captcha: %w", err)
			}
			fmt.Fprintf(os.Stdout, "Verification code sent to %s. Enter code: ", mobile)
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil {
				return fmt.Errorf("read code: %w", err)
			}
			*code = strings.TrimSpace(line)
			if *code == "" {
				return fmt.Errorf("empty verification code")
			}
		}
		_, data, err := c.LoginCellphone(ctx, mobile, *code, 0)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("phone login: %w", err)
		}
		return afterLogin(ctx, c, data)
	case "password", "pwd":
		fs := newFlagSet("login password")
		fs.Usage = func() { fmt.Fprintln(os.Stderr, "usage: kmd login password <username> <password>") }
		pos, err := parseInterspersed(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 {
			return fmt.Errorf("usage: kmd login password <username> <password>")
		}
		_, data, err := c.LoginPassword(ctx, pos[0], pos[1])
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("password login: %w", err)
		}
		return afterLogin(ctx, c, data)
	case "refresh":
		fs := newFlagSet("login refresh")
		if _, err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		if err := requireLogin(c); err != nil {
			return err
		}
		_, data, err := c.RefreshToken(ctx)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("refresh token: %w", err)
		}
		return afterLogin(ctx, c, data)
	default:
		return fmt.Errorf("unknown login method %q (use qr, phone, password or refresh)", args[0])
	}
}

func afterLogin(ctx context.Context, c *kugou.Client, data map[string]any) error {
	if dfid := c.EnsureDfid(ctx); dfid != "" {
		fmt.Printf("Logged in: userid=%d vip_type=%d dfid=%s\n", c.Session.UserID, c.Session.VipType, dfid)
	} else {
		fmt.Printf("Logged in: userid=%d vip_type=%d (dfid not returned by register_dev)\n", c.Session.UserID, c.Session.VipType)
	}
	if len(data) > 0 {
		if nick := kugou.MapString(data, "nickname", "username"); nick != "" {
			fmt.Printf("Account: %s\n", nick)
		}
	}
	fmt.Printf("Session saved to %s\n", c.ConfigPath)
	maybeAutoClaimVip(ctx, c)
	return nil
}

func (a *app) loginQR(ctx context.Context, c *kugou.Client, wait time.Duration) error {
	qr, err := c.LoginQRKey(ctx)
	if err != nil {
		printAPIErrorHints(err)
		return fmt.Errorf("request QR key: %w", err)
	}
	fmt.Println("Scan the QR code below with the Kugou / Kugou Concept Edition app:")
	fmt.Println()
	qrterminal.GenerateWithConfig(qr.URL, qrterminal.Config{
		Level:     qrterminal.L,
		Writer:    os.Stdout,
		QuietZone: 1,
	})
	fmt.Printf("\nIf the QR code is not scannable, open this URL or paste it into a QR generator:\n%s\n\n", qr.URL)
	fmt.Println("Waiting for scan (Ctrl+C to cancel)...")

	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	lastStatus := -1
	for {
		res, err := c.LoginQRCheck(ctx, qr.Key)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			printAPIErrorHints(err)
			return fmt.Errorf("poll QR login: %w", err)
		}
		if res.Status != lastStatus {
			switch res.Status {
			case 0:
				return fmt.Errorf("QR code expired; run `kmd login qr` again")
			case 1:
				fmt.Println("Waiting for scan...")
			case 2:
				fmt.Println("Scanned. Please confirm the login on your phone...")
			case 4:
				return afterLogin(ctx, c, res.Data)
			default:
				fmt.Printf("QR login status: %d\n", res.Status)
			}
			lastStatus = res.Status
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return fmt.Errorf("timed out waiting for QR scan; run `kmd login qr` again")
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return fmt.Errorf("QR code expired; run `kmd login qr` again")
}

func (a *app) cmdLogout(ctx context.Context) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	if err := c.Logout(); err != nil {
		return err
	}
	fmt.Printf("Logged out. Local session cleared in %s\n", c.ConfigPath)
	return nil
}

func (a *app) cmdWhoami(ctx context.Context, args []string) error {
	fs := newFlagSet("whoami")
	jsonOut := fs.Bool("json", false, "output JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("whoami takes no positional arguments")
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	info := map[string]any{
		"config_path": c.ConfigPath,
		"platform":    c.Session.Platform,
		"logged_in":   c.Session.LoggedIn(),
		"userid":      c.Session.UserID,
		"vip_type":    c.Session.VipType,
		"guid":        c.Session.GUID,
		"mid":         c.Session.MID,
		"dev":         c.Session.Dev,
		"dfid":        c.Session.Dfid,
		"token":       maskToken(c.Session.Token),
		"vip_token":   maskToken(c.Session.VipToken),
	}
	var account map[string]any
	if c.Session.LoggedIn() {
		if resp, err := c.UserDetail(ctx); err == nil {
			account = resp.DataMap()
			info["account"] = account
		} else {
			fmt.Fprintln(os.Stderr, "warning: fetch user detail:", err)
			printAPIErrorHints(err)
		}
	}
	if *jsonOut {
		printJSON(os.Stdout, info)
		return nil
	}
	fmt.Printf("Config: %s\n", c.ConfigPath)
	fmt.Printf("Logged in: %v\n", c.Session.LoggedIn())
	if c.Session.LoggedIn() {
		fmt.Printf("User ID: %d\n", c.Session.UserID)
		fmt.Printf("VIP type: %d\n", c.Session.VipType)
		fmt.Printf("Token: %s\n", maskToken(c.Session.Token))
	} else {
		fmt.Println("Hint: run `kmd login qr` or `kmd login phone <mobile>` to log in.")
	}
	fmt.Printf("GUID: %s\nMID: %s\nDEV: %s\nDFID: %s\n", c.Session.GUID, c.Session.MID, c.Session.Dev, c.Session.Dfid)
	if account != nil {
		fmt.Println("Account detail:")
		printMapLines(os.Stdout, account, "  ")
	}
	return nil
}

func (a *app) cmdConfig(ctx context.Context, args []string) error {
	fs := newFlagSet("config")
	jsonOut := fs.Bool("json", false, "output JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("config takes no positional arguments")
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	info := map[string]any{
		"config_path":   c.ConfigPath,
		"platform":      c.Session.Platform,
		"guid":          c.Session.GUID,
		"mid":           c.Session.MID,
		"dev":           c.Session.Dev,
		"mac":           c.Session.Mac,
		"webgl":         c.Session.Webgl,
		"dfid":          c.Session.Dfid,
		"logged_in":     c.Session.LoggedIn(),
		"userid":        c.Session.UserID,
		"vip_type":      c.Session.VipType,
		"portable":      portableModeActive(),
		"settings_path": settingsPathForConfig(c.ConfigPath),
		"threads":       loadSettingsForConfig(c.ConfigPath).Threads,
		"quality":       loadSettingsForConfig(c.ConfigPath).Quality,
	}
	if *jsonOut {
		printJSON(os.Stdout, info)
		return nil
	}
	fmt.Printf("Config file: %s\n", c.ConfigPath)
	st := loadSettingsForConfig(c.ConfigPath)
	fmt.Printf("Settings file: %s (threads=%d, quality=%s, portable=%v)\n", settingsPathForConfig(c.ConfigPath), st.Threads, st.Quality, portableModeActive())
	fmt.Printf("Platform: %s\nGUID: %s\nMID: %s\nDEV: %s\nMAC: %s\nWEBGL: %s\nDFID: %s\n",
		c.Session.Platform, c.Session.GUID, c.Session.MID, c.Session.Dev, c.Session.Mac, c.Session.Webgl, c.Session.Dfid)
	return nil
}

var _ = flag.ErrHelp

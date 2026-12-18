package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func (a *app) cmdVip(ctx context.Context, args []string) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: kmd vip <status|claim|days> [options]")
	}
	switch args[0] {
	case "status", "info":
		fs := newFlagSet("vip status")
		jsonOut := fs.Bool("json", false, "output JSON")
		if _, err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		if err := requireLogin(c); err != nil {
			return err
		}
		detail, err := c.VipDetail(ctx)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("vip detail: %w", err)
		}
		union, unionErr := c.VipUnionStatus(ctx)
		if *jsonOut {
			out := map[string]any{"detail": detail.Body}
			if unionErr == nil {
				out["union_status"] = union.Body
			} else {
				out["union_status_error"] = unionErr.Error()
			}
			printJSON(os.Stdout, out)
			return nil
		}
		fmt.Println("== Concept VIP detail ==")
		printMapLines(os.Stdout, detail.DataMap(), "  ")
		if unionErr != nil {
			fmt.Fprintln(os.Stderr, "warning: fetch union VIP status:", unionErr)
			printAPIErrorHints(unionErr)
		} else {
			fmt.Println("== Claimed VIP status ==")
			printMapLines(os.Stdout, union.DataMap(), "  ")
		}
		return nil
	case "claim", "receive":
		fs := newFlagSet("vip claim")
		day := fs.String("day", "", "date to claim in YYYY-MM-DD (default: today local time)")
		upgrade := fs.Bool("upgrade", false, "also call upgrade_vip_reward after claiming")
		jsonOut := fs.Bool("json", false, "output JSON")
		if _, err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		if err := requireLogin(c); err != nil {
			return err
		}
		receiveDay := *day
		if receiveDay == "" {
			receiveDay = time.Now().Format("2006-01-02")
		}
		resp, err := c.ClaimDayVip(ctx, receiveDay)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("claim daily VIP: %w", err)
		}
		out := map[string]any{"receive_day": receiveDay, "result": resp.Body}
		if *upgrade {
			upResp, upErr := c.UpgradeVip(ctx)
			if upErr != nil {
				printAPIErrorHints(upErr)
				return fmt.Errorf("upgrade VIP: %w", upErr)
			}
			out["upgrade"] = upResp.Body
		}
		if *jsonOut {
			printJSON(os.Stdout, out)
			return nil
		}
		fmt.Printf("Requested Concept VIP for %s.\n", receiveDay)
		if resp.DataMap() != nil {
			printMapLines(os.Stdout, resp.DataMap(), "  ")
		}
		if *upgrade {
			fmt.Println("Upgrade result:")
			if up, ok := out["upgrade"].(map[string]any); ok {
				if data := kugou.AsMap(up["data"]); data != nil {
					printMapLines(os.Stdout, data, "  ")
				} else {
					printMapLines(os.Stdout, up, "  ")
				}
			}
		}
		return nil
	case "days", "records":
		fs := newFlagSet("vip days")
		jsonOut := fs.Bool("json", false, "output JSON")
		if _, err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		if err := requireLogin(c); err != nil {
			return err
		}
		resp, err := c.MonthVipRecord(ctx)
		if err != nil {
			printAPIErrorHints(err)
			return fmt.Errorf("month VIP record: %w", err)
		}
		if *jsonOut {
			printJSON(os.Stdout, resp.Body)
			return nil
		}
		data := resp.DataMap()
		if data != nil {
			printMapLines(os.Stdout, data, "  ")
		} else if slice := resp.DataSlice(); len(slice) > 0 {
			printJSON(os.Stdout, slice)
		} else {
			printMapLines(os.Stdout, resp.Body, "  ")
		}
		return nil
	default:
		return fmt.Errorf("unknown vip subcommand %q (use status, claim or days)", args[0])
	}
}

var _ = flag.ErrHelp

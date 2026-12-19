package kugou

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestTodayVipDayUsesChinaTime(t *testing.T) {
	// 16:30 UTC is 00:30 the next day in China Standard Time.
	got := TodayVipDay(time.Date(2026, 12, 19, 16, 30, 0, 0, time.UTC))
	if got != "2026-12-20" {
		t.Fatalf("TodayVipDay = %q, want 2026-12-20", got)
	}
}

func TestAutoClaimDailyVipFlow(t *testing.T) {
	var calls []string
	c, cfgPath := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		q := req.URL.Query()
		switch req.URL.Path {
		case "/youth/v1/recharge/receive_vip_listen_song":
			if req.Method != http.MethodPost {
				t.Errorf("claim method = %s", req.Method)
			}
			if q.Get("source_id") != "90139" || q.Get("receive_day") != "2026-12-19" {
				t.Errorf("unexpected claim params: %s", req.URL.RawQuery)
			}
			calls = append(calls, "claim")
			return 200, `{"status":1,"error_code":0,"data":{"award_vip_hour":24}}`, nil
		case "/youth/v1/listen_song/upgrade_vip_reward":
			if req.Method != http.MethodPost {
				t.Errorf("upgrade method = %s", req.Method)
			}
			if q.Get("kugouid") != "12345" || q.Get("ad_type") != "1" {
				t.Errorf("unexpected upgrade params: %s", req.URL.RawQuery)
			}
			calls = append(calls, "upgrade")
			return 200, `{"status":1,"error_code":0,"data":{"vip_type":5}}`, nil
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			return 404, `{}`, nil
		}
	})
	c.Session.Token = "TOK"
	c.Session.UserID = 12345
	c.vipUpgradeDelay = 0

	res, err := c.AutoClaimDailyVip(context.Background(), "2026-12-19", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Claimed || !res.Upgraded || res.AlreadyClaimed || res.Skipped {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(calls) != 2 || calls[0] != "claim" || calls[1] != "upgrade" {
		t.Fatalf("unexpected call order: %v", calls)
	}
	saved, err := LoadOrCreateSession(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.LastVipClaimDay != "2026-12-19" {
		t.Fatalf("last_vip_claim_day = %q", saved.LastVipClaimDay)
	}

	// Same day without force: skipped locally, no upstream calls.
	res, err = c.AutoClaimDailyVip(context.Background(), "2026-12-19", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Skipped || !res.AlreadyClaimed || len(calls) != 2 {
		t.Fatalf("expected local skip, got %+v calls=%v", res, calls)
	}

	// Force reruns.
	res, err = c.AutoClaimDailyVip(context.Background(), "2026-12-19", true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Claimed || !res.Upgraded || len(calls) != 4 {
		t.Fatalf("force rerun unexpected: %+v calls=%v", res, calls)
	}
}

func TestAutoClaimDailyVipAlreadyClaimed(t *testing.T) {
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		switch req.URL.Path {
		case "/youth/v1/recharge/receive_vip_listen_song":
			return 200, `{"status":0,"error_code":131001,"error_msg":"你今天已经签到过了"}`, nil
		case "/youth/v1/listen_song/upgrade_vip_reward":
			return 200, `{"status":1,"data":{"vip_type":5}}`, nil
		}
		return 404, `{}`, nil
	})
	c.Session.Token = "TOK"
	c.Session.UserID = 12345
	c.vipUpgradeDelay = 0
	res, err := c.AutoClaimDailyVip(context.Background(), "2026-12-19", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.AlreadyClaimed || res.Claimed || !res.Upgraded {
		t.Fatalf("unexpected result: %+v", res)
	}
	if c.Session.LastVipClaimDay != "2026-12-19" {
		t.Fatalf("day not saved: %q", c.Session.LastVipClaimDay)
	}
}

func TestAutoClaimDailyVipRiskAndUpgradeError(t *testing.T) {
	c, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		if req.URL.Path == "/youth/v1/recharge/receive_vip_listen_song" {
			return 200, `{"status":0,"error_code":20028,"error":"本次请求需要验证"}`, nil
		}
		return 404, `{}`, nil
	})
	c.Session.Token = "TOK"
	c.Session.UserID = 12345
	c.vipUpgradeDelay = 0
	res, err := c.AutoClaimDailyVip(context.Background(), "2026-12-19", false)
	if err == nil || APIErrorCode(err) != 20028 {
		t.Fatalf("expected 20028 error, got res=%+v err=%v", res, err)
	}
	if c.Session.LastVipClaimDay != "" {
		t.Fatalf("failed claim should not be marked done: %q", c.Session.LastVipClaimDay)
	}

	c2, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		switch req.URL.Path {
		case "/youth/v1/recharge/receive_vip_listen_song":
			return 200, `{"status":1,"data":{"award_vip_hour":24}}`, nil
		case "/youth/v1/listen_song/upgrade_vip_reward":
			return 200, `{"status":0,"error_code":131002,"error_msg":"upgrade not allowed"}`, nil
		}
		return 404, `{}`, nil
	})
	c2.Session.Token = "TOK"
	c2.Session.UserID = 12345
	c2.vipUpgradeDelay = 0
	res, err = c2.AutoClaimDailyVip(context.Background(), "2026-12-19", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Claimed || res.Upgraded || res.UpgradeError == "" {
		t.Fatalf("upgrade error should be non-fatal: %+v", res)
	}
	if c2.Session.LastVipClaimDay != "2026-12-19" {
		t.Fatalf("claimed day not saved: %q", c2.Session.LastVipClaimDay)
	}

	// Not logged in: skipped without network calls.
	c3, _ := newTestClient(t, func(c *Client, req *http.Request, body []byte) (int, string, http.Header) {
		t.Errorf("unexpected request for logged-out client: %s", req.URL)
		return 404, `{}`, nil
	})
	res, err = c3.AutoClaimDailyVip(context.Background(), "2026-12-19", false)
	if err != nil || !res.Skipped || res.SkipReason != "not logged in" {
		t.Fatalf("logged-out result: %+v %v", res, err)
	}
}

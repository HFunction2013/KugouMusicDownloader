package kugou

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// VipDetail fetches the user's Concept Edition VIP info (user_vip_detail.js).
func (c *Client) VipDetail(ctx context.Context) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:      "GET",
		BaseURL:     "https://kugouvip.kugou.com",
		URL:         "/v1/get_union_vip",
		Params:      Params{"busi_type": "concept"},
		EncryptType: "android",
	})
}

// VipUnionStatus fetches the claimed VIP status (youth_union_vip.js).
func (c *Client) VipUnionStatus(ctx context.Context) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:  "GET",
		BaseURL: "https://kugouvip.kugou.com",
		URL:     "/v1/get_union_vip",
		Params: Params{
			"busi_type":         "concept",
			"opt_product_types": "dvip,qvip",
			"product_type":      "svip",
		},
		EncryptType: "android",
	})
}

// ClaimDayVip claims one day of Concept Edition VIP for receiveDay (YYYY-MM-DD)
// (youth_day_vip.js).
func (c *Client) ClaimDayVip(ctx context.Context, receiveDay string) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:  "POST",
		BaseURL: DefaultBaseURL,
		URL:     "/youth/v1/recharge/receive_vip_listen_song",
		Params: Params{
			"source_id":   90139,
			"receive_day": receiveDay,
		},
		Headers:     map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		EncryptType: "android",
	})
}

// UpgradeVip upgrades the claimed day VIP to a full listening VIP
// (youth_day_vip_upgrade.js).
func (c *Client) UpgradeVip(ctx context.Context) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:  "POST",
		BaseURL: DefaultBaseURL,
		URL:     "/youth/v1/listen_song/upgrade_vip_reward",
		Params: Params{
			"kugouid": c.Session.UserID,
			"ad_type": 1,
		},
		EncryptType: "android",
	})
}

// MonthVipRecord fetches the VIP days already claimed this month
// (youth_month_vip_record.js).
func (c *Client) MonthVipRecord(ctx context.Context) (*Response, error) {
	return c.Request(ctx, RequestOptions{
		Method:      "GET",
		BaseURL:     DefaultBaseURL,
		URL:         "/youth/v1/activity/get_month_vip_record",
		Params:      Params{"latest_limit": 100},
		EncryptType: "android",
	})
}

// ClaimVipReport reports a 30-second concept ad play event
// (youth_vip.js, legacy/test endpoint).
func (c *Client) ClaimVipReport(ctx context.Context) (*Response, error) {
	now := nowMillis()
	return c.Request(ctx, RequestOptions{
		Method:  "POST",
		BaseURL: DefaultBaseURL,
		URL:     "/youth/v1/ad/play_report",
		Params:  nil,
		Data: struct {
			AdID      int64 `json:"ad_id"`
			PlayEnd   int64 `json:"play_end"`
			PlayStart int64 `json:"play_start"`
		}{AdID: 12307537187, PlayEnd: now, PlayStart: now - 30000},
		EncryptType: "android",
	})
}

// TodayVipDay returns the Kugou reward date (China Standard Time, UTC+8) for
// the given instant in YYYY-MM-DD format.
func TodayVipDay(t time.Time) string {
	return t.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
}

// APIErrorCode extracts the upstream numeric error code from an *APIError, or
// returns 0 when err is not an API error with a code.
func APIErrorCode(err error) int64 {
	var ae *APIError
	if !errors.As(err, &ae) || ae == nil || ae.Body == nil {
		return 0
	}
	for _, k := range []string{"error_code", "errcode", "err_code", "code"} {
		if v, ok := ae.Body[k]; ok && !isZeroNumber(v) {
			if n := AsInt64(v); n != 0 {
				return n
			}
		}
	}
	return 0
}

// DailyVipClaimResult describes the outcome of AutoClaimDailyVip.
type DailyVipClaimResult struct {
	Day            string         `json:"day"`
	Skipped        bool           `json:"skipped,omitempty"`
	SkipReason     string         `json:"skip_reason,omitempty"`
	AlreadyClaimed bool           `json:"already_claimed,omitempty"`
	Claimed        bool           `json:"claimed,omitempty"`
	Upgraded       bool           `json:"upgraded,omitempty"`
	UpgradeError   string         `json:"upgrade_error,omitempty"`
	Claim          map[string]any `json:"claim,omitempty"`
	Upgrade        map[string]any `json:"upgrade,omitempty"`
}

// AutoClaimDailyVip claims the free daily listen-song VIP and then upgrades it
// to the full Concept VIP, mirroring MoeKoeMusic's automatic flow. It runs at
// most once per account per day unless force is true; error_code 131001
// (already claimed today) is treated as success and still attempts the upgrade.
func (c *Client) AutoClaimDailyVip(ctx context.Context, day string, force bool) (*DailyVipClaimResult, error) {
	c.vipMu.Lock()
	defer c.vipMu.Unlock()

	if day == "" {
		day = TodayVipDay(time.Now())
	}
	res := &DailyVipClaimResult{Day: day}
	if !c.Session.LoggedIn() {
		res.Skipped = true
		res.SkipReason = "not logged in"
		return res, nil
	}
	if !force && c.Session.LastVipClaimDay == day {
		res.Skipped = true
		res.SkipReason = "already handled today"
		res.AlreadyClaimed = true
		return res, nil
	}

	resp, err := c.ClaimDayVip(ctx, day)
	if err != nil {
		if APIErrorCode(err) == 131001 {
			res.AlreadyClaimed = true
		} else {
			return res, err
		}
	} else {
		res.Claimed = true
		res.Claim = resp.Body
	}

	// MoeKoeMusic waits 500ms between claiming the daily reward and upgrading.
	if delay := c.vipUpgradeDelay; delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return res, ctx.Err()
		}
	}

	upResp, upErr := c.UpgradeVip(ctx)
	if upErr != nil {
		res.UpgradeError = upErr.Error()
	} else {
		res.Upgraded = true
		res.Upgrade = upResp.Body
	}

	c.Session.LastVipClaimDay = day
	if err := c.Save(); err != nil {
		return res, fmt.Errorf("save session: %w", err)
	}
	return res, nil
}

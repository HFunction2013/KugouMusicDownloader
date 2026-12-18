package kugou

import "context"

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

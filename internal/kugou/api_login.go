package kugou

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RegisterDev calls /risk/v3/r_register_dev to obtain a device fingerprint
// (dfid). The upstream sometimes returns an empty payload; callers may retry.
func (c *Client) RegisterDev(ctx context.Context) (string, error) {
	type devPayload struct {
		AvailableRamSize   int64  `json:"availableRamSize"`
		AvailableRomSize   int64  `json:"availableRomSize"`
		AvailableSDSize    int64  `json:"availableSDSize"`
		BasebandVer        string `json:"basebandVer"`
		BatteryLevel       int    `json:"batteryLevel"`
		BatteryStatus      int    `json:"batteryStatus"`
		Brand              string `json:"brand"`
		BuildSerial        string `json:"buildSerial"`
		Device             string `json:"device"`
		Imei               string `json:"imei"`
		Imsi               string `json:"imsi"`
		Manufacturer       string `json:"manufacturer"`
		UUID               string `json:"uuid"`
		Accelerometer      bool   `json:"accelerometer"`
		AccelerometerValue string `json:"accelerometerValue"`
		Gravity            bool   `json:"gravity"`
		GravityValue       string `json:"gravityValue"`
		Gyroscope          bool   `json:"gyroscope"`
		GyroscopeValue     string `json:"gyroscopeValue"`
		Light              bool   `json:"light"`
		LightValue         string `json:"lightValue"`
		Magnetic           bool   `json:"magnetic"`
		MagneticValue      string `json:"magneticValue"`
		Orientation        bool   `json:"orientation"`
		OrientationValue   string `json:"orientationValue"`
		Pressure           bool   `json:"pressure"`
		PressureValue      string `json:"pressureValue"`
		StepCounter        bool   `json:"step_counter"`
		StepCounterValue   string `json:"step_counterValue"`
		Temperature        bool   `json:"temperature"`
		TemperatureValue   string `json:"temperatureValue"`
	}
	payload := devPayload{
		AvailableRamSize: 4983533568,
		AvailableRomSize: 48114719,
		AvailableSDSize:  48114717,
		BatteryLevel:     100,
		BatteryStatus:    3,
		Brand:            "Redmi",
		BuildSerial:      "unknown",
		Device:           "marble",
		Imei:             c.Session.GUID,
		Manufacturer:     "Xiaomi",
		UUID:             c.Session.GUID,
	}
	payloadBytes, err := JSONMarshalCompact(payload)
	if err != nil {
		return "", err
	}
	aesStr, aesKey, err := PlaylistAesEncrypt(payloadBytes)
	if err != nil {
		return "", err
	}
	pPlainStruct := struct {
		AES   string `json:"aes"`
		UID   int64  `json:"uid"`
		Token string `json:"token"`
	}{AES: aesKey, UID: c.Session.UserID, Token: c.Session.Token}
	pPlain, err := JSONMarshalCompact(pPlainStruct)
	if err != nil {
		return "", err
	}
	p, err := RSAEncryptPKCS1v15Hex(pPlain)
	if err != nil {
		return "", err
	}

	resp, err := c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     "https://userservice.kugou.com",
		URL:         "/risk/v3/r_register_dev",
		Params:      Params{"part": 1, "platid": 1, "p": p},
		Data:        aesStr,
		EncryptType: "android",
		RawResponse: true,
	})
	if err != nil {
		return "", err
	}
	plain, err := PlaylistAesDecryptRaw(resp.RawBody, aesKey)
	if err != nil {
		return "", fmt.Errorf("decrypt register_dev response: %w", err)
	}
	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return "", fmt.Errorf("decode register_dev response: %w", err)
	}
	dfid := MapString(AsMap(body["data"]), "dfid")
	if dfid != "" {
		c.Session.Dfid = dfid
		if err := c.Save(); err != nil {
			return dfid, err
		}
	}
	return dfid, nil
}

// EnsureDfid makes sure a dfid is available, trying RegisterDev up to a few
// times when it is missing. It never fails hard: an empty dfid may still work
// because downstream requests fall back to a random dfid like KuGouMusicApi.
func (c *Client) EnsureDfid(ctx context.Context) string {
	if c.Session.Dfid != "" {
		return c.Session.Dfid
	}
	c.ensureDfid(ctx, 3)
	return c.Session.Dfid
}

// ensureDfid serializes device registration attempts and skips when another
// goroutine has already populated the session dfid.
func (c *Client) ensureDfid(ctx context.Context, attempts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Session.Dfid != "" {
		return
	}
	for i := 0; i < attempts; i++ {
		dfid, err := c.RegisterDev(ctx)
		if err == nil && dfid != "" {
			return
		}
		if err != nil {
			c.debugf("register_dev attempt %d failed: %v", i+1, err)
		}
	}
}

// ---- QR login ----

// QRKeyResult is returned by LoginQRKey.
type QRKeyResult struct {
	Key string
	URL string
}

// LoginQRKey requests a QR login key (login_qr_key.js).
func (c *Client) LoginQRKey(ctx context.Context) (*QRKeyResult, error) {
	resp, err := c.Request(ctx, RequestOptions{
		Method:  "GET",
		BaseURL: "https://login-user.kugou.com",
		URL:     "/v2/qrcode",
		Params: Params{
			"appid":      1001,
			"type":       1,
			"plat":       4,
			"qrcode_txt": fmt.Sprintf("https://h5.kugou.com/apps/loginQRCode/html/index.html?appid=%d&", LiteAppID),
			"srcappid":   SrcAppID,
		},
		EncryptType: "web",
	})
	if err != nil {
		return nil, err
	}
	data := resp.DataMap()
	key := MapString(data, "qrcode")
	if key == "" {
		return nil, fmt.Errorf("qr key missing in response")
	}
	return &QRKeyResult{
		Key: key,
		URL: "https://h5.kugou.com/apps/loginQRCode/html/index.html?qrcode=" + key,
	}, nil
}

// QRCheckResult is returned by LoginQRCheck.
type QRCheckResult struct {
	Status int
	Token  string
	UserID int64
	Data   map[string]any
}

// LoginQRCheck polls the QR login state (login_qr_check.js).
// Status: 0 expired, 1 waiting for scan, 2 scanned (awaiting confirm), 4 success.
func (c *Client) LoginQRCheck(ctx context.Context, key string) (*QRCheckResult, error) {
	resp, err := c.Request(ctx, RequestOptions{
		Method:  "GET",
		BaseURL: "https://login-user.kugou.com",
		URL:     "/v2/get_userinfo_qrcode",
		Params: Params{
			"plat":     4,
			"appid":    LiteAppID,
			"srcappid": SrcAppID,
			"qrcode":   key,
			"dev":      c.Session.Dev,
		},
		EncryptType: "web",
	})
	if err != nil {
		return nil, err
	}
	data := resp.DataMap()
	res := &QRCheckResult{Data: data}
	res.Status = int(MapInt64(data, "status"))
	if res.Status == 4 {
		res.Token = MapString(data, "token")
		res.UserID = MapInt64(data, "userid")
		c.applyLoginData(data)
		if err := c.Save(); err != nil {
			return res, err
		}
	}
	return res, nil
}

// ---- Cellphone login ----

// SendCaptcha sends an SMS verification code (captcha_sent.js).
func (c *Client) SendCaptcha(ctx context.Context, mobile string) (*Response, error) {
	data := struct {
		BusinessID int    `json:"businessid"`
		Mobile     string `json:"mobile"`
		Plat       int    `json:"plat"`
	}{BusinessID: 5, Mobile: mobile, Plat: 3}
	return c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     "http://login.user.kugou.com",
		URL:         "/v7/send_mobile_code",
		Data:        data,
		EncryptType: "android",
	})
}

func (c *Client) mergeSecuParams(data map[string]any, secu any, key string) error {
	secuStr := AsString(secu)
	if secuStr == "" {
		return nil
	}
	plain, err := CryptoAesDecryptHex(secuStr, key)
	if err != nil {
		return fmt.Errorf("decrypt secu_params: %w", err)
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.UseNumber()
	if err := dec.Decode(&obj); err == nil && obj != nil {
		for k, v := range obj {
			data[k] = v
		}
		return nil
	}
	// Non-JSON payload is the token itself (login.js behavior).
	data["token"] = strings.TrimSpace(string(plain))
	return nil
}

func (c *Client) applyLoginData(data map[string]any) {
	if data == nil {
		return
	}
	if v := MapString(data, "token"); v != "" {
		c.Session.Token = v
	}
	if v := MapInt64(data, "userid"); v > 0 {
		if c.Session.UserID != 0 && c.Session.UserID != v {
			c.Session.LastVipClaimDay = ""
		}
		c.Session.UserID = v
	}
	if v, ok := data["vip_type"]; ok {
		c.Session.VipType = int(AsInt64(v))
	}
	if v, ok := data["vip_token"]; ok {
		c.Session.VipToken = AsString(v)
	}
	if v := MapString(data, "t1"); v != "" {
		c.Session.T1 = v
	}
}

// LoginCellphone logs in with an SMS code (login_cellphone.js).
func (c *Client) LoginCellphone(ctx context.Context, mobile, code string, userid int64) (*Response, map[string]any, error) {
	dateTime := time.Now().UnixMilli()
	plain, err := JSONMarshalCompact(struct {
		Mobile string `json:"mobile"`
		Code   string `json:"code"`
	}{Mobile: mobile, Code: code})
	if err != nil {
		return nil, nil, err
	}
	encStr, encKey, err := CryptoAesEncryptAuto(plain)
	if err != nil {
		return nil, nil, err
	}

	masked := mobile
	if len(mobile) >= 11 {
		masked = mobile[:2] + "*****" + mobile[10:11]
	}
	dfid := c.Session.Dfid
	if dfid == "" {
		dfid = RandomString(24)
	}
	t2Plain := fmt.Sprintf("%s|0f607264fc6318a92b9e13c65db7cd3c|%s|%s|%d",
		c.Session.GUID, c.Session.Mac, c.Session.Dev, dateTime)
	t2, err := CryptoAesEncryptHex([]byte(t2Plain), liteCellphoneT2Key, liteCellphoneT2IV)
	if err != nil {
		return nil, nil, err
	}
	t1, err := CryptoAesEncryptHex([]byte(fmt.Sprintf("|%d", dateTime)), liteCellphoneT1Key, liteCellphoneT1IV)
	if err != nil {
		return nil, nil, err
	}
	pkPlain, err := JSONMarshalCompact(struct {
		ClientTimeMS int64  `json:"clienttime_ms"`
		Key          string `json:"key"`
	}{ClientTimeMS: dateTime, Key: encKey})
	if err != nil {
		return nil, nil, err
	}
	pk, err := RSAEncryptPaddedHex(pkPlain)
	if err != nil {
		return nil, nil, err
	}

	type cellphoneReq struct {
		Plat         int    `json:"plat"`
		SupportMulti int    `json:"support_multi"`
		T1           string `json:"t1"`
		T2           string `json:"t2"`
		ClientTimeMS int64  `json:"clienttime_ms"`
		Mobile       string `json:"mobile"`
		Key          string `json:"key"`
		PK           string `json:"pk"`
		Params       string `json:"params"`
		UserID       int64  `json:"userid,omitempty"`
		Dfid         string `json:"dfid"`
		Dev          string `json:"dev"`
		GitVersion   string `json:"gitversion"`
	}
	reqBody := cellphoneReq{
		Plat:         1,
		SupportMulti: 1,
		T1:           t1,
		T2:           t2,
		ClientTimeMS: dateTime,
		Mobile:       masked,
		Key:          SignParamsKey(strconv.FormatInt(dateTime, 10)),
		PK:           strings.ToUpper(pk),
		Params:       encStr,
		UserID:       userid,
		Dfid:         dfid,
		Dev:          c.Session.Dev,
		GitVersion:   "5f0b7c4",
	}

	resp, err := c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     "https://loginserviceretry.kugou.com",
		URL:         "/v7/login_by_verifycode",
		Data:        reqBody,
		EncryptType: "android",
		Headers: map[string]string{
			"support-calm": "1",
			"User-Agent":   "Android16-1070-11440-130-0-LOGIN-wifi",
		},
	})
	if err != nil {
		return nil, nil, err
	}
	data := resp.DataMap()
	if data == nil {
		data = map[string]any{}
	}
	if secu, ok := data["secu_params"]; ok {
		if err := c.mergeSecuParams(data, secu, encKey); err != nil {
			return resp, data, err
		}
	}
	c.applyLoginData(data)
	// The upstream pushes t1/token/userid/vip_type/vip_token cookies explicitly.
	if v, ok := data["t1"]; ok && AsString(v) != "" {
		c.Session.T1 = AsString(v)
	}
	if err := c.Save(); err != nil {
		return resp, data, err
	}
	return resp, data, nil
}

// LoginPassword logs in with username/password (login.js).
func (c *Client) LoginPassword(ctx context.Context, username, password string) (*Response, map[string]any, error) {
	dateNow := time.Now().UnixMilli()
	plain, err := JSONMarshalCompact(struct {
		Pwd          string `json:"pwd"`
		Code         string `json:"code"`
		ClientTimeMS int64  `json:"clienttime_ms"`
	}{Pwd: password, Code: "", ClientTimeMS: dateNow})
	if err != nil {
		return nil, nil, err
	}
	encStr, encKey, err := CryptoAesEncryptAuto(plain)
	if err != nil {
		return nil, nil, err
	}
	pkPlain, err := JSONMarshalCompact(struct {
		ClientTimeMS int64  `json:"clienttime_ms"`
		Key          string `json:"key"`
	}{ClientTimeMS: dateNow, Key: encKey})
	if err != nil {
		return nil, nil, err
	}
	pk, err := RSAEncryptPaddedHex(pkPlain)
	if err != nil {
		return nil, nil, err
	}
	reqBody := struct {
		Plat         int    `json:"plat"`
		SupportMulti int    `json:"support_multi"`
		ClientTimeMS int64  `json:"clienttime_ms"`
		T1           string `json:"t1"`
		T2           string `json:"t2"`
		T3           string `json:"t3"`
		Dev          string `json:"dev"`
		Username     string `json:"username"`
		Params       string `json:"params"`
		PK           string `json:"pk"`
	}{
		Plat:         1,
		SupportMulti: 1,
		ClientTimeMS: dateNow,
		T1:           "562a6f12a6e803453647d16a08f5f0c2ff7eee692cba2ab74cc4c8ab47fc467561a7c6b586ce7dc46a63613b246737c03a1dc8f8d162d8ce1d2c71893d19f1d4b797685a4c6d3d81341cbde65e488c4829a9b4d42ef2df470eb102979fa5adcdd9b4eecfea8b909ff7599abeb49867640f10c3c70fc444effca9d15db44a9a6c907731e2bb0f22cd9b3536380169995693e5f0e2424e3378097d3813186e3fe96bbe7023808a0981b4e2b6135a76faac",
		T2:           "31c4daf4cf480169ccea1cb7d4a209295865a9d2b788510301694db229b87807469ea0d41b4d4b9173c2151da7294aeebfc9738df154bbdf11a4e117bb5dff6a3af8ce5ce333e681c1f29a44038f27567d58992eb81283e080778ac77db1400fdf49b7cf7e26be2e5af4da7830cc3be4",
		T3:           "MCwwLDAsMCwwLDAsMCwwLDA=",
		Dev:          c.Session.Dev,
		Username:     username,
		Params:       encStr,
		PK:           strings.ToUpper(pk),
	}

	resp, err := c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     DefaultBaseURL,
		URL:         "/v9/login_by_pwd",
		Data:        reqBody,
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "login.user.kugou.com"},
	})
	if err != nil {
		return nil, nil, err
	}
	data := resp.DataMap()
	if data == nil {
		data = map[string]any{}
	}
	if secu, ok := data["secu_params"]; ok {
		if err := c.mergeSecuParams(data, secu, encKey); err != nil {
			return resp, data, err
		}
	}
	c.applyLoginData(data)
	if err := c.Save(); err != nil {
		return resp, data, err
	}
	return resp, data, nil
}

// RefreshToken refreshes the login token (login_token.js).
func (c *Client) RefreshToken(ctx context.Context) (*Response, map[string]any, error) {
	dateNow := time.Now().UnixMilli()
	token := c.Session.Token
	userid := strconv.FormatInt(c.Session.UserID, 10)
	if c.Session.UserID == 0 {
		userid = "0"
	}
	p3Plain, err := JSONMarshalCompact(struct {
		ClientTime int64  `json:"clienttime"`
		Token      string `json:"token"`
	}{ClientTime: dateNow / 1000, Token: token})
	if err != nil {
		return nil, nil, err
	}
	p3, err := CryptoAesEncryptHex(p3Plain, liteLoginTokenKey, liteLoginTokenIV)
	if err != nil {
		return nil, nil, err
	}
	encParamsStr, encParamsKey, err := CryptoAesEncryptAuto([]byte("{}"))
	if err != nil {
		return nil, nil, err
	}
	pkPlain, err := JSONMarshalCompact(struct {
		ClientTimeMS int64  `json:"clienttime_ms"`
		Key          string `json:"key"`
	}{ClientTimeMS: dateNow, Key: encParamsKey})
	if err != nil {
		return nil, nil, err
	}
	pk, err := RSAEncryptPaddedHex(pkPlain)
	if err != nil {
		return nil, nil, err
	}
	t2Plain := fmt.Sprintf("%s|0f607264fc6318a92b9e13c65db7cd3c|%s|%s|%d",
		c.Session.GUID, c.Session.Mac, c.Session.Dev, dateNow)
	t2, err := CryptoAesEncryptHex([]byte(t2Plain), liteTokenParamsKey, liteTokenParamsIV)
	if err != nil {
		return nil, nil, err
	}
	t1Plain := fmt.Sprintf("|%d", dateNow)
	if c.Session.T1 != "" {
		t1Plain = fmt.Sprintf("%s|%d", c.Session.T1, dateNow)
	}
	t1, err := CryptoAesEncryptHex([]byte(t1Plain), liteTokenT1Key, liteTokenT1IV)
	if err != nil {
		return nil, nil, err
	}
	dfid := c.Session.Dfid
	if dfid == "" {
		dfid = "-"
	}
	reqBody := struct {
		Dfid         string `json:"dfid"`
		P3           string `json:"p3"`
		Plat         int    `json:"plat"`
		T1           string `json:"t1"`
		T2           string `json:"t2"`
		T3           string `json:"t3"`
		PK           string `json:"pk"`
		Params       string `json:"params"`
		UserID       string `json:"userid"`
		ClientTimeMS int64  `json:"clienttime_ms"`
		Dev          string `json:"dev"`
	}{
		Dfid:         dfid,
		P3:           p3,
		Plat:         1,
		T1:           t1,
		T2:           t2,
		T3:           "MCwwLDAsMCwwLDAsMCwwLDA=",
		PK:           pk,
		Params:       encParamsStr,
		UserID:       userid,
		ClientTimeMS: dateNow,
		Dev:          c.Session.Dev,
	}

	resp, err := c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     "http://login.user.kugou.com",
		URL:         "/v5/login_by_token",
		Data:        reqBody,
		EncryptType: "android",
	})
	if err != nil {
		return nil, nil, err
	}
	data := resp.DataMap()
	if data == nil {
		data = map[string]any{}
	}
	if secu, ok := data["secu_params"]; ok {
		if err := c.mergeSecuParams(data, secu, encParamsKey); err != nil {
			return resp, data, err
		}
	}
	c.applyLoginData(data)
	if err := c.Save(); err != nil {
		return resp, data, err
	}
	return resp, data, nil
}

// Logout clears the local login session.
func (c *Client) Logout() error {
	c.Session.ClearSession()
	return c.Save()
}

// UserDetail fetches the logged-in account info (user_detail.js).
func (c *Client) UserDetail(ctx context.Context) (*Response, error) {
	now := time.Now().Unix()
	pkPlain, err := JSONMarshalCompact(struct {
		Token      string `json:"token"`
		ClientTime int64  `json:"clienttime"`
	}{Token: c.Session.Token, ClientTime: now})
	if err != nil {
		return nil, err
	}
	pk, err := RSAEncryptPaddedHex(pkPlain)
	if err != nil {
		return nil, err
	}
	body := struct {
		VisitTime int64  `json:"visit_time"`
		UserType  int    `json:"usertype"`
		P         string `json:"p"`
		UserID    int64  `json:"userid"`
	}{VisitTime: now, UserType: 1, P: strings.ToUpper(pk), UserID: c.Session.UserID}
	return c.Request(ctx, RequestOptions{
		Method:      "POST",
		BaseURL:     DefaultBaseURL,
		URL:         "/v3/get_my_info",
		Params:      Params{"plat": 1},
		Data:        body,
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "usercenter.kugou.com"},
	})
}

// UserVerify fetches and stores the user auth string (user_verify.js).
func (c *Client) UserVerify(ctx context.Context) (string, error) {
	resp, err := c.Request(ctx, RequestOptions{
		Method:      "GET",
		BaseURL:     "http://gateway.kugou.com",
		URL:         "/v1/user_verify",
		Params:      Params{"module_id": 51},
		EncryptType: "android",
		Headers:     map[string]string{"x-router": "trackercdngz.kugou.com"},
	})
	if err != nil {
		return "", err
	}
	data := resp.DataMap()
	auth := MapString(data, "auth")
	if auth != "" {
		c.Session.Auth = auth
		if err := c.Save(); err != nil {
			return auth, err
		}
	}
	return auth, nil
}

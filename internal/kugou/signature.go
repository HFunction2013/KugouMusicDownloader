package kugou

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// formatParamValue renders a parameter value the same way JavaScript template
// literals do in KuGouMusicApi's signing helpers.
func formatParamValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(t), 'f', -1, 32)
	case nil:
		return ""
	default:
		b, err := JSONMarshalCompact(v)
		if err != nil {
			return fmt.Sprintf("%v", v)
		}
		return string(b)
	}
}

func sortedParamString(params map[string]any, withEquals bool) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		v := formatParamValue(params[k])
		if withEquals {
			sb.WriteString(k)
			sb.WriteByte('=')
			sb.WriteString(v)
		} else {
			sb.WriteString(k)
			sb.WriteString(v)
		}
	}
	return sb.String()
}

// SignatureAndroidParams computes the Concept Edition Android signature:
// md5(liteSalt + sorted(key=value) + body + liteSalt).
func SignatureAndroidParams(params map[string]any, body string) string {
	paramsString := sortedParamString(params, true)
	return MD5HexString(liteSalt + paramsString + body + liteSalt)
}

// SignatureWebParams computes the web signature:
// md5(webSalt + sorted(key=value) + body + webSalt).
func SignatureWebParams(params map[string]any, body string) string {
	paramsString := sortedParamString(params, true)
	return MD5HexString(webSalt + paramsString + body + webSalt)
}

// SignParamsKey computes the Concept Edition key field:
// md5(appid + salt + clientver + data).
func SignParamsKey(data string) string {
	return MD5HexString(strconv.Itoa(LiteAppID) + liteSalt + strconv.Itoa(LiteClientVer) + data)
}

// SignKey computes the request key field:
// md5(hash + liteSaltKey + appid + mid + userid).
func SignKey(hash, mid, userid, appid string) string {
	if userid == "" {
		userid = "0"
	}
	if appid == "" {
		appid = strconv.Itoa(LiteAppID)
	}
	return MD5HexString(hash + liteSignKeySalt + appid + mid + userid)
}

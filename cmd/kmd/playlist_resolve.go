package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var urlInTextRe = regexp.MustCompile(`https?://[^\s]+`)

// resolvePlaylistID extracts a global collection ID from a raw ID, share text,
// or Kugou short/page URL. Short links such as https://t1.kugou.com/xxxx redirect
// to pages whose URL contains global_specialid=collection_..., so follow a few
// redirects and scan both Location headers and limited HTML for the ID.
func resolvePlaylistID(ctx context.Context, input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	if id := collectionIDRe.FindString(input); id != "" {
		return id
	}
	raw := input
	if m := urlInTextRe.FindString(input); m != "" {
		raw = strings.TrimRight(m, "，。！？、；;,.!?)）]】\"'")
	} else if strings.HasPrefix(input, "//") {
		raw = "https:" + input
	} else if !strings.HasPrefix(input, "http://") && !strings.HasPrefix(input, "https://") {
		if strings.Contains(input, "kugou.com/") || strings.Contains(input, "kugou.cn/") {
			raw = "https://" + input
		} else {
			return input
		}
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	current := raw
	for hop := 0; hop < 8; hop++ {
		if id := collectionIDRe.FindString(current); id != "" {
			return id
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current, nil)
		if err != nil {
			return ""
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 10) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36")
		resp, err := client.Do(req)
		if err != nil {
			return ""
		}
		loc := resp.Header.Get("Location")
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			next, perr := req.URL.Parse(loc)
			if perr == nil {
				current = next.String()
			} else {
				current = loc
			}
			if id := findCollectionInURL(current); id != "" {
				return id
			}
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if id := collectionIDRe.FindString(string(body)); id != "" {
			return id
		}
		if id := findCollectionInURL(current); id != "" {
			return id
		}
		break
	}
	return ""
}

func findCollectionInURL(raw string) string {
	if id := collectionIDRe.FindString(raw); id != "" {
		return id
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	for _, key := range []string{"global_specialid", "global_collection_id", "collection_id", "specialid"} {
		if v := u.Query().Get(key); v != "" {
			if id := collectionIDRe.FindString(v); id != "" {
				return id
			}
		}
	}
	return ""
}

package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

const collectionCacheTTL = 5 * time.Minute

// CollectionInfo describes a multi-part video, Bilibili UGC season, or playlist.
type CollectionInfo struct {
	Title      string            `json:"title"`
	Kind       string            `json:"kind"` // "multipart" | "season" | "playlist"
	SourceID   string            `json:"source_id,omitempty"`
	SourceName string            `json:"source_name,omitempty"`
	URL        string            `json:"url"`
	Cover      string            `json:"cover,omitempty"`
	Author     string            `json:"author,omitempty"`
	Count      int               `json:"count"`
	Items      []store.MediaItem `json:"items"`
}

var (
	reBiliBVID = regexp.MustCompile(`(?i)\b(BV[0-9A-Za-z]{8,14})\b`)
	reBiliAVID = regexp.MustCompile(`(?i)\bav(\d+)\b`)
)

// FetchCollection inspects a video or playlist URL and returns its episode list if it belongs
// to a multi-part video, Bilibili UGC season, or playlist. When explicit is false (background
// auto-probe while playing a single video), it avoids spawning yt-dlp unless the URL looks
// like a playlist/collection.
func (r *Registry) FetchCollection(ctx context.Context, rawURL string, explicit bool) (CollectionInfo, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return CollectionInfo{}, fmt.Errorf("%w: 请提供视频或合集链接", store.ErrInvalidInput)
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return CollectionInfo{}, fmt.Errorf("%w: 仅支持 http/https 链接", store.ErrInvalidInput)
	}

	cacheKey := fmt.Sprintf("collection:%t:%s", explicit, rawURL)
	if v, ok := r.rt.CacheGet(cacheKey); ok {
		if info, ok := v.(CollectionInfo); ok {
			return info, nil
		}
	}

	host := strings.ToLower(u.Hostname())
	// 1. Bilibili fast path via web-interface/view (supports both multi-P and UGC season collections).
	if strings.Contains(host, "bilibili.com") {
		if info, ok := r.fetchBilibiliCollection(ctx, rawURL); ok {
			r.rt.CacheSet(cacheKey, info, collectionCacheTTL)
			return info, nil
		}
	}

	// 2. Playlist / channel / generic collection path via yt-dlp --flat-playlist.
	if explicit || looksLikeCollectionURL(u) {
		info, err := r.fetchYTDLPCollection(ctx, rawURL, u)
		if err != nil {
			if explicit {
				return CollectionInfo{}, err
			}
			return CollectionInfo{URL: rawURL, Items: []store.MediaItem{}}, nil
		}
		if len(info.Items) > 1 {
			r.rt.CacheSet(cacheKey, info, collectionCacheTTL)
			return info, nil
		}
	}

	empty := CollectionInfo{URL: rawURL, Items: []store.MediaItem{}}
	r.rt.CacheSet(cacheKey, empty, collectionCacheTTL)
	return empty, nil
}

func looksLikeCollectionURL(u *url.URL) bool {
	q := u.Query()
	if q.Get("list") != "" || q.Get("sid") != "" || q.Get("fid") != "" {
		return true
	}
	p := strings.ToLower(u.Path)
	for _, kw := range []string{"/playlist", "/sets/", "/collection", "/lists/", "/favlist", "/series"} {
		if strings.Contains(p, kw) {
			return true
		}
	}
	return false
}

func (r *Registry) fetchBilibiliCollection(ctx context.Context, rawURL string) (CollectionInfo, bool) {
	var apiURL string
	if m := reBiliBVID.FindStringSubmatch(rawURL); len(m) > 1 {
		apiURL = "https://api.bilibili.com/x/web-interface/view?bvid=" + url.QueryEscape(m[1])
	} else if m := reBiliAVID.FindStringSubmatch(rawURL); len(m) > 1 {
		apiURL = "https://api.bilibili.com/x/web-interface/view?aid=" + url.QueryEscape(m[1])
	} else {
		return CollectionInfo{}, false
	}

	cfg, _ := r.getSourceConfig("bilibili")
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Bvid  string `json:"bvid"`
			Title string `json:"title"`
			Pic   string `json:"pic"`
			Owner struct {
				Name string `json:"name"`
			} `json:"owner"`
			Pages []struct {
				Page     int    `json:"page"`
				Part     string `json:"part"`
				Duration int    `json:"duration"`
			} `json:"pages"`
			UGCSeason *struct {
				Title    string `json:"title"`
				Cover    string `json:"cover"`
				Sections []struct {
					Title    string `json:"title"`
					Episodes []struct {
						Bvid  string `json:"bvid"`
						Title string `json:"title"`
						Arc   struct {
							Pic      string `json:"pic"`
							Duration int    `json:"duration"`
						} `json:"arc"`
					} `json:"episodes"`
				} `json:"sections"`
			} `json:"ugc_season"`
		} `json:"data"`
	}

	hdrs := map[string]string{"Referer": "https://www.bilibili.com/"}
	if err := r.rt.DoJSON(ctx, cfg, http.MethodGet, apiURL, hdrs, nil, &resp); err != nil || resp.Code != 0 || resp.Data.Bvid == "" {
		return CollectionInfo{}, false
	}

	// Prefer multi-P pages when this video itself has multiple parts.
	if len(resp.Data.Pages) > 1 {
		items := make([]store.MediaItem, 0, len(resp.Data.Pages))
		for _, p := range resp.Data.Pages {
			partTitle := strings.TrimSpace(p.Part)
			if partTitle == "" {
				partTitle = fmt.Sprintf("第 %d 集", p.Page)
			}
			items = append(items, store.MediaItem{
				ID:         fmt.Sprintf("bilibili:%s:p%d", resp.Data.Bvid, p.Page),
				SourceID:   "bilibili",
				SourceName: "Bilibili",
				Kind:       "video",
				Title:      fmt.Sprintf("P%d %s", p.Page, partTitle),
				Artist:     resp.Data.Owner.Name,
				Cover:      normalizeCoverURL(resp.Data.Pic),
				Duration:   int64(p.Duration),
				WebURL:     fmt.Sprintf("https://www.bilibili.com/video/%s?p=%d", resp.Data.Bvid, p.Page),
				Playable:   true,
			})
		}
		return CollectionInfo{
			Title:      resp.Data.Title,
			Kind:       "multipart",
			SourceID:   "bilibili",
			SourceName: "Bilibili",
			URL:        fmt.Sprintf("https://www.bilibili.com/video/%s", resp.Data.Bvid),
			Cover:      normalizeCoverURL(resp.Data.Pic),
			Author:     resp.Data.Owner.Name,
			Count:      len(items),
			Items:      items,
		}, true
	}

	// Otherwise check Bilibili UGC season (合集).
	if resp.Data.UGCSeason != nil {
		var items []store.MediaItem
		for _, sec := range resp.Data.UGCSeason.Sections {
			for _, ep := range sec.Episodes {
				if ep.Bvid == "" {
					continue
				}
				cov := normalizeCoverURL(ep.Arc.Pic)
				if cov == "" {
					cov = normalizeCoverURL(resp.Data.UGCSeason.Cover)
				}
				items = append(items, store.MediaItem{
					ID:         fmt.Sprintf("bilibili:%s", ep.Bvid),
					SourceID:   "bilibili",
					SourceName: "Bilibili",
					Kind:       "video",
					Title:      strings.TrimSpace(ep.Title),
					Artist:     resp.Data.Owner.Name,
					Cover:      cov,
					Duration:   int64(ep.Arc.Duration),
					WebURL:     fmt.Sprintf("https://www.bilibili.com/video/%s", ep.Bvid),
					Playable:   true,
				})
			}
		}
		if len(items) > 1 {
			title := strings.TrimSpace(resp.Data.UGCSeason.Title)
			if title == "" {
				title = resp.Data.Title
			}
			return CollectionInfo{
				Title:      title,
				Kind:       "season",
				SourceID:   "bilibili",
				SourceName: "Bilibili",
				URL:        fmt.Sprintf("https://www.bilibili.com/video/%s", resp.Data.Bvid),
				Cover:      normalizeCoverURL(resp.Data.UGCSeason.Cover),
				Author:     resp.Data.Owner.Name,
				Count:      len(items),
				Items:      items,
			}, true
		}
	}

	return CollectionInfo{}, false
}

func (r *Registry) fetchYTDLPCollection(ctx context.Context, rawURL string, u *url.URL) (CollectionInfo, error) {
	host := strings.ToLower(u.Hostname())
	sourceID := ""
	sourceName := ""
	var cfg store.SourceConfig
	switch {
	case strings.Contains(host, "youtube.com") || strings.Contains(host, "youtu.be"):
		sourceID = "youtube"
		sourceName = "YouTube"
		cfg, _ = r.getSourceConfig("youtube")
	case strings.Contains(host, "bilibili.com"):
		sourceID = "bilibili"
		sourceName = "Bilibili"
		cfg, _ = r.getSourceConfig("bilibili")
	case strings.Contains(host, "soundcloud.com"):
		sourceID = "soundcloud"
		sourceName = "SoundCloud"
		cfg, _ = r.getSourceConfig("soundcloud")
	}

	// If a YouTube watch URL has a ?list=... parameter, query the playlist URL directly
	// so yt-dlp returns the full flat-playlist entries cleanly.
	targetURL := rawURL
	if sourceID == "youtube" {
		if listID := u.Query().Get("list"); listID != "" {
			targetURL = "https://www.youtube.com/playlist?list=" + url.QueryEscape(listID)
		}
	}

	out, err := r.rt.RunYTDLP(ctx, cfg, targetURL,
		"--flat-playlist",
		"--dump-single-json",
		"--playlist-end", "200",
		"--", targetURL,
	)
	if err != nil {
		return CollectionInfo{}, err
	}

	var raw struct {
		Type       string `json:"_type"`
		Title      string `json:"title"`
		Uploader   string `json:"uploader"`
		Channel    string `json:"channel"`
		WebpageURL string `json:"webpage_url"`
		Extractor  string `json:"extractor_key"`
		Thumbnails []struct {
			URL string `json:"url"`
		} `json:"thumbnails"`
		Entries []struct {
			ID         string  `json:"id"`
			Title      string  `json:"title"`
			URL        string  `json:"url"`
			WebpageURL string  `json:"webpage_url"`
			Uploader   string  `json:"uploader"`
			Channel    string  `json:"channel"`
			Duration   float64 `json:"duration"`
			Thumbnail  string  `json:"thumbnail"`
			Thumbnails []struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
			IEKey string `json:"ie_key"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return CollectionInfo{}, fmt.Errorf("解析合集元数据失败: %w", err)
	}

	if len(raw.Entries) <= 1 {
		return CollectionInfo{URL: rawURL, Items: []store.MediaItem{}}, nil
	}

	if sourceName == "" {
		sourceName = firstNonEmptyStr(raw.Extractor, u.Hostname())
	}
	if sourceID == "" {
		sourceID = strings.ToLower(sourceName)
	}

	items := make([]store.MediaItem, 0, len(raw.Entries))
	for i, ent := range raw.Entries {
		title := strings.TrimSpace(ent.Title)
		if title == "" || title == "[Deleted video]" || title == "[Private video]" {
			continue
		}
		epURL := strings.TrimSpace(ent.WebpageURL)
		if epURL == "" {
			epURL = strings.TrimSpace(ent.URL)
		}
		if epURL != "" && !strings.HasPrefix(epURL, "http://") && !strings.HasPrefix(epURL, "https://") {
			if sourceID == "youtube" || strings.Contains(strings.ToLower(ent.IEKey), "youtube") {
				epURL = "https://www.youtube.com/watch?v=" + epURL
			}
		}
		if epURL == "" && ent.ID != "" && sourceID == "youtube" {
			epURL = "https://www.youtube.com/watch?v=" + ent.ID
		}
		if epURL == "" {
			continue
		}
		cov := normalizeCoverURL(ent.Thumbnail)
		if cov == "" && len(ent.Thumbnails) > 0 {
			cov = normalizeCoverURL(ent.Thumbnails[len(ent.Thumbnails)-1].URL)
		}
		artist := firstNonEmptyStr(ent.Uploader, ent.Channel, raw.Uploader, raw.Channel)
		idPart := firstNonEmptyStr(ent.ID, fmt.Sprintf("%d", i+1))
		items = append(items, store.MediaItem{
			ID:         fmt.Sprintf("%s:%s", sourceID, idPart),
			SourceID:   sourceID,
			SourceName: sourceName,
			Kind:       "video",
			Title:      title,
			Artist:     artist,
			Cover:      cov,
			Duration:   int64(ent.Duration),
			WebURL:     epURL,
			Playable:   true,
		})
	}

	cover := ""
	if len(raw.Thumbnails) > 0 {
		cover = normalizeCoverURL(raw.Thumbnails[len(raw.Thumbnails)-1].URL)
	} else if len(items) > 0 {
		cover = items[0].Cover
	}

	return CollectionInfo{
		Title:      firstNonEmptyStr(raw.Title, "视频合集"),
		Kind:       "playlist",
		SourceID:   sourceID,
		SourceName: sourceName,
		URL:        firstNonEmptyStr(raw.WebpageURL, targetURL),
		Cover:      cover,
		Author:     firstNonEmptyStr(raw.Uploader, raw.Channel),
		Count:      len(items),
		Items:      items,
	}, nil
}

func (r *Registry) getSourceConfig(id string) (store.SourceConfig, bool) {
	if r.rt == nil || r.rt.Store == nil {
		return store.SourceConfig{}, false
	}
	cfg, err := r.rt.Store.GetSourceRaw(id)
	if err != nil {
		return store.SourceConfig{}, false
	}
	return cfg, true
}

func normalizeCoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	return raw
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

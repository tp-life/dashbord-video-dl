package sources

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type bilibiliAdapter struct{}

func (a *bilibiliAdapter) Type() string { return "bilibili" }

func (a *bilibiliAdapter) baseURL(cfg store.SourceConfig) string {
	b := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if b == "" {
		return "https://api.bilibili.com"
	}
	return b
}

func (a *bilibiliAdapter) headers() map[string]string {
	return map[string]string{
		"Referer": "https://www.bilibili.com/",
		"Origin":  "https://www.bilibili.com",
		"Accept":  "application/json, text/plain, */*",
	}
}

func (a *bilibiliAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	page, err := a.FetchFeed(ctx, cfg, rt, FeedRequest{Category: "popular", Page: 1, Limit: 5})
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{OK: false, LatencyMS: lat, Message: "Bilibili 连通性检测失败: " + err.Error()}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("Bilibili 连接正常（获取 %d 条热门视频）", len(page.Items)),
		SampleCount: len(page.Items),
	}
}

func (a *bilibiliAdapter) FeedCategories(cfg store.SourceConfig) []FeedCategory {
	return []FeedCategory{
		{ID: "popular", Name: "综合热门", SourceID: cfg.ID},
		{ID: "recommend", Name: "个性推荐", SourceID: cfg.ID},
		{ID: "ranking", Name: "全站排行", SourceID: cfg.ID},
		{ID: "music", Name: "音乐区", SourceID: cfg.ID},
		{ID: "tech", Name: "科技区", SourceID: cfg.ID},
		{ID: "game", Name: "游戏区", SourceID: cfg.ID},
	}
}

type biliVideoItem struct {
	Bvid    string `json:"bvid"`
	Aid     int64  `json:"aid"`
	Title   string `json:"title"`
	Pic     string `json:"pic"`
	Duration int64 `json:"duration"`
	PubDate int64  `json:"pubdate"`
	TName   string `json:"tname"`
	Owner   struct {
		Mid  int64  `json:"mid"`
		Name string `json:"name"`
	} `json:"owner"`
	Stat struct {
		View int64 `json:"view"`
	} `json:"stat"`
}

func (a *bilibiliAdapter) FetchFeed(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req FeedRequest) (FeedPage, error) {
	cat := req.Category
	if cat == "" {
		cat = cfg.Options["default_category"]
	}
	if cat == "" {
		cat = "popular"
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}

	base := a.baseURL(cfg)

	// Personalized feed when cookie exists; gracefully degrade to popular otherwise.
	if cat == "recommend" {
		hasCookie := rt.Store != nil && rt.Store.CookieHeaderForURL(base, cfg.CookieKey) != ""
		if hasCookie {
			endpoint := fmt.Sprintf("%s/x/web-interface/index/top/feed/rcmd?ps=%d&fresh_idx=%d", base, limit, page)
			var resp struct {
				Code int `json:"code"`
				Data struct {
					Item []struct {
						Bvid     string `json:"bvid"`
						Title    string `json:"title"`
						Pic      string `json:"pic"`
						Duration int64  `json:"duration"`
						PubDate  int64  `json:"pubdate"`
						Owner    struct {
							Mid  int64  `json:"mid"`
							Name string `json:"name"`
						} `json:"owner"`
						Stat struct {
							View int64 `json:"view"`
						} `json:"stat"`
					} `json:"item"`
				} `json:"data"`
			}
			if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil, &resp); err == nil && resp.Code == 0 && len(resp.Data.Item) > 0 {
				items := make([]store.MediaItem, 0, len(resp.Data.Item))
				for _, v := range resp.Data.Item {
					if v.Bvid == "" {
						continue
					}
					items = append(items, store.MediaItem{
						ID:          cfg.ID + ":" + v.Bvid,
						SourceID:    cfg.ID,
						SourceName:  cfg.Name,
						Kind:        "video",
						Title:       stripHTMLTags(v.Title),
						Artist:      v.Owner.Name,
						ArtistID:    strconv.FormatInt(v.Owner.Mid, 10),
						Cover:       fixHTTPS(v.Pic),
						Duration:    v.Duration,
						WebURL:      "https://www.bilibili.com/video/" + v.Bvid,
						Playable:    true,
						ViewCount:   v.Stat.View,
						PublishedAt: formatUnixDate(v.PubDate),
						Category:    "个性推荐",
					})
				}
				return FeedPage{Items: items, HasMore: true}, nil
			}
		}
		cat = "popular"
	}

	var endpoint string
	hasMore := false
	switch cat {
	case "ranking":
		endpoint = base + "/x/web-interface/ranking/v2?rid=0&type=all"
	case "music":
		endpoint = base + "/x/web-interface/ranking/v2?rid=3&type=all"
	case "tech":
		endpoint = base + "/x/web-interface/ranking/v2?rid=188&type=all"
	case "game":
		endpoint = base + "/x/web-interface/ranking/v2?rid=4&type=all"
	default:
		endpoint = fmt.Sprintf("%s/x/web-interface/popular?ps=%d&pn=%d", base, limit, page)
		hasMore = true
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List   []biliVideoItem `json:"list"`
			NoMore bool            `json:"no_more"`
		} `json:"data"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil, &resp); err != nil {
		return FeedPage{}, err
	}
	if resp.Code != 0 {
		return FeedPage{}, fmt.Errorf("B站接口返回错误 (%d): %s", resp.Code, resp.Message)
	}
	if resp.Data.NoMore {
		hasMore = false
	}

	list := resp.Data.List
	if !hasMore && page > 1 {
		start := (page - 1) * limit
		if start >= len(list) {
			return FeedPage{Items: []store.MediaItem{}, HasMore: false}, nil
		}
		list = list[start:]
	}
	if len(list) > limit {
		list = list[:limit]
	}

	items := make([]store.MediaItem, 0, len(list))
	for _, v := range list {
		if v.Bvid == "" {
			continue
		}
		items = append(items, store.MediaItem{
			ID:          cfg.ID + ":" + v.Bvid,
			SourceID:    cfg.ID,
			SourceName:  cfg.Name,
			Kind:        "video",
			Title:       stripHTMLTags(v.Title),
			Artist:      v.Owner.Name,
			ArtistID:    strconv.FormatInt(v.Owner.Mid, 10),
			Cover:       fixHTTPS(v.Pic),
			Duration:    v.Duration,
			WebURL:      "https://www.bilibili.com/video/" + v.Bvid,
			Playable:    true,
			ViewCount:   v.Stat.View,
			PublishedAt: formatUnixDate(v.PubDate),
			Category:    v.TName,
		})
	}
	return FeedPage{Items: items, HasMore: hasMore}, nil
}

func (a *bilibiliAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	if req.Kind == "artist" {
		return SearchPage{}, nil
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	q := url.QueryEscape(req.Query)
	endpoint := fmt.Sprintf("%s/x/web-interface/search/type?search_type=video&keyword=%s&page=%d&page_size=%d", a.baseURL(cfg), q, page, limit)
	if req.Kind == "music" {
		endpoint += "&tids=3"
	}

	hdrs := a.headers()
	// Provide a minimal buvid3 cookie if user has not configured Bilibili cookies yet.
	if rt.Store == nil || rt.Store.CookieHeaderForURL(endpoint, cfg.CookieKey) == "" {
		hdrs["Cookie"] = "buvid3=infoc-dashbord-vdl; b_nut=1700000000"
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			NumPages int `json:"numPages"`
			Result   []struct {
				Bvid     string `json:"bvid"`
				Title    string `json:"title"`
				Author   string `json:"author"`
				Mid      int64  `json:"mid"`
				Pic      string `json:"pic"`
				Duration string `json:"duration"`
				Play     int64  `json:"play"`
				PubDate  int64  `json:"pubdate"`
				TypeName string `json:"typename"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, hdrs, nil, &resp); err != nil {
		return SearchPage{}, err
	}
	if resp.Code != 0 {
		return SearchPage{}, fmt.Errorf("B站搜索返回错误 (%d): %s", resp.Code, resp.Message)
	}

	kind := "video"
	if req.Kind == "music" {
		kind = "music"
	}
	items := make([]store.MediaItem, 0, len(resp.Data.Result))
	for _, r := range resp.Data.Result {
		if r.Bvid == "" {
			continue
		}
		items = append(items, store.MediaItem{
			ID:          cfg.ID + ":" + r.Bvid,
			SourceID:    cfg.ID,
			SourceName:  cfg.Name,
			Kind:        kind,
			Title:       stripHTMLTags(r.Title),
			Artist:      r.Author,
			ArtistID:    strconv.FormatInt(r.Mid, 10),
			Cover:       fixHTTPS(r.Pic),
			Duration:    parseColonDuration(r.Duration),
			WebURL:      "https://www.bilibili.com/video/" + r.Bvid,
			Playable:    true,
			ViewCount:   r.Play,
			PublishedAt: formatUnixDate(r.PubDate),
			Category:    r.TypeName,
		})
	}
	return SearchPage{Items: items, HasMore: page < resp.Data.NumPages}, nil
}

var bvidRe = regexp.MustCompile(`BV[0-9A-Za-z]{10}`)

func (a *bilibiliAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, prefer string) (*ResolvedStream, error) {
	bvid := bvidRe.FindString(item.ID)
	if bvid == "" {
		bvid = bvidRe.FindString(item.WebURL)
	}
	webURL := item.WebURL
	if webURL == "" && bvid != "" {
		webURL = "https://www.bilibili.com/video/" + bvid
	}

	// Fast path: direct Bilibili HTML5 durl progressive MP4 stream for video.
	if bvid != "" && prefer != "audio" {
		if res, err := a.resolveDURL(ctx, cfg, rt, bvid); err == nil && res != nil {
			return res, nil
		}
	}

	if webURL == "" {
		return nil, fmt.Errorf("缺少 Bilibili 视频地址")
	}
	fmtExpr := "b[ext=mp4]/b"
	mimeType := "video/mp4"
	if prefer == "audio" || item.Kind == "music" {
		fmtExpr = "ba[ext=m4a]/ba/b"
		mimeType = "audio/mp4"
	}
	out, err := rt.RunYTDLP(ctx, cfg, webURL, "-g", "-f", fmtExpr, "--no-playlist", "--", webURL)
	if err != nil {
		return nil, err
	}
	firstURL := firstNonEmptyLine(string(out))
	if firstURL == "" {
		return nil, fmt.Errorf("未解析到 Bilibili 播放地址")
	}
	return &ResolvedStream{
		UpstreamURL: firstURL,
		Headers: map[string]string{
			"Referer":    "https://www.bilibili.com/",
			"User-Agent": defaultUserAgent,
		},
		Proxy:    rt.EffectiveProxy(cfg),
		MimeType: mimeType,
		Duration: item.Duration,
	}, nil
}

func (a *bilibiliAdapter) resolveDURL(ctx context.Context, cfg store.SourceConfig, rt *Runtime, bvid string) (*ResolvedStream, error) {
	base := a.baseURL(cfg)
	var pl struct {
		Code int `json:"code"`
		Data []struct {
			Cid      int64 `json:"cid"`
			Duration int64 `json:"duration"`
		} `json:"data"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, base+"/x/player/pagelist?bvid="+url.QueryEscape(bvid), a.headers(), nil, &pl); err != nil || pl.Code != 0 || len(pl.Data) == 0 {
		return nil, fmt.Errorf("无法获取分P信息")
	}
	cid := pl.Data[0].Cid
	playURL := fmt.Sprintf("%s/x/player/playurl?bvid=%s&cid=%d&qn=64&fnval=1&platform=html5&high_quality=1", base, url.QueryEscape(bvid), cid)
	var pu struct {
		Code int `json:"code"`
		Data struct {
			Durl []struct {
				URL string `json:"url"`
			} `json:"durl"`
		} `json:"data"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, playURL, a.headers(), nil, &pu); err != nil || pu.Code != 0 || len(pu.Data.Durl) == 0 || pu.Data.Durl[0].URL == "" {
		return nil, fmt.Errorf("无法获取直链")
	}
	return &ResolvedStream{
		UpstreamURL: pu.Data.Durl[0].URL,
		Headers: map[string]string{
			"Referer":    "https://www.bilibili.com/",
			"User-Agent": defaultUserAgent,
		},
		Proxy:    rt.EffectiveProxy(cfg),
		MimeType: "video/mp4",
		Duration: pl.Data[0].Duration,
	}, nil
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

func stripHTMLTags(s string) string {
	s = htmlTagRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&quot;", `"`)
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	return strings.TrimSpace(s)
}

func fixHTTPS(u string) string {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}

func formatUnixDate(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02")
}

func parseColonDuration(s string) int64 {
	parts := strings.Split(strings.TrimSpace(s), ":")
	var total int64
	for _, p := range parts {
		v, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64)
		if err != nil {
			return 0
		}
		total = total*60 + v
	}
	return total
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && (strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://")) {
			return line
		}
	}
	return ""
}

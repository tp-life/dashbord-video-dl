package sources

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type jsonFeedAdapter struct{}

func (a *jsonFeedAdapter) Type() string { return "json_feed" }

type jsonFeedResponse struct {
	Items []struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Title       string `json:"title"`
		Artist      string `json:"artist"`
		Cover       string `json:"cover"`
		Duration    int64  `json:"duration"`
		URL         string `json:"url"`
		StreamURL   string `json:"stream_url"`
		PublishedAt string `json:"published_at"`
		Category    string `json:"category"`
	} `json:"items"`
	HasMore bool `json:"has_more"`
}

func (a *jsonFeedAdapter) expandURL(base, query string, page int) string {
	u := strings.TrimSpace(base)
	if page <= 0 {
		page = 1
	}
	hasQ := strings.Contains(u, "{query}")
	hasP := strings.Contains(u, "{page}")
	u = strings.ReplaceAll(u, "{query}", url.QueryEscape(query))
	u = strings.ReplaceAll(u, "{page}", strconv.Itoa(page))
	if !hasQ && query != "" {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + "q=" + url.QueryEscape(query)
	}
	if !hasP && page > 1 {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + "page=" + strconv.Itoa(page)
	}
	return u
}

func (a *jsonFeedAdapter) fetch(ctx context.Context, cfg store.SourceConfig, rt *Runtime, query string, page, limit int) ([]store.MediaItem, bool, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, false, fmt.Errorf("未配置 JSON Feed 地址")
	}
	target := a.expandURL(cfg.BaseURL, query, page)
	var resp jsonFeedResponse
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, target, map[string]string{"Accept": "application/json"}, nil, &resp); err != nil {
		return nil, false, err
	}
	if limit <= 0 {
		limit = 20
	}
	items := make([]store.MediaItem, 0, len(resp.Items))
	for i, it := range resp.Items {
		if len(items) >= limit {
			break
		}
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = fmt.Sprintf("item_%d", i)
		}
		kind := strings.ToLower(strings.TrimSpace(it.Kind))
		if kind != "video" && kind != "music" && kind != "artist" {
			kind = "video"
		}
		var tags []string
		if it.StreamURL != "" {
			tags = append(tags, "stream:"+it.StreamURL)
		}
		items = append(items, store.MediaItem{
			ID:          cfg.ID + ":" + id,
			SourceID:    cfg.ID,
			SourceName:  cfg.Name,
			Kind:        kind,
			Title:       it.Title,
			Artist:      it.Artist,
			Cover:       fixHTTPS(it.Cover),
			Duration:    it.Duration,
			WebURL:      it.URL,
			Playable:    it.StreamURL != "" || it.URL != "",
			PublishedAt: it.PublishedAt,
			Category:    it.Category,
			Tags:        tags,
		})
	}
	return items, resp.HasMore, nil
}

func (a *jsonFeedAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	items, _, err := a.fetch(ctx, cfg, rt, "", 1, 5)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{OK: false, LatencyMS: lat, Message: "JSON Feed 检测失败: " + err.Error()}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("JSON Feed 连接正常（返回 %d 条内容）", len(items)),
		SampleCount: len(items),
	}
}

func (a *jsonFeedAdapter) FeedCategories(cfg store.SourceConfig) []FeedCategory {
	return []FeedCategory{{ID: "default", Name: cfg.Name, SourceID: cfg.ID}}
}

func (a *jsonFeedAdapter) FetchFeed(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req FeedRequest) (FeedPage, error) {
	items, more, err := a.fetch(ctx, cfg, rt, "", req.Page, req.Limit)
	if err != nil {
		return FeedPage{}, err
	}
	return FeedPage{Items: items, HasMore: more}, nil
}

func (a *jsonFeedAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	items, more, err := a.fetch(ctx, cfg, rt, req.Query, req.Page, req.Limit)
	if err != nil {
		return SearchPage{}, err
	}
	if req.Kind != "" && req.Kind != "all" {
		var filtered []store.MediaItem
		for _, it := range items {
			if it.Kind == req.Kind {
				filtered = append(filtered, it)
			}
		}
		items = filtered
	}
	return SearchPage{Items: items, HasMore: more}, nil
}

func (a *jsonFeedAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, prefer string) (*ResolvedStream, error) {
	for _, t := range item.Tags {
		if strings.HasPrefix(t, "stream:") {
			u := strings.TrimPrefix(t, "stream:")
			mt := "video/mp4"
			if item.Kind == "music" || prefer == "audio" {
				mt = "audio/mpeg"
			}
			return &ResolvedStream{
				UpstreamURL: u,
				Headers:     map[string]string{"User-Agent": defaultUserAgent},
				Proxy:       rt.EffectiveProxy(cfg),
				MimeType:    mt,
				Duration:    item.Duration,
			}, nil
		}
	}
	if item.WebURL == "" {
		return nil, fmt.Errorf("JSON Feed 条目缺少可播放地址")
	}
	fmtExpr := "b[ext=mp4][height<=720]/b"
	mt := "video/mp4"
	if prefer == "audio" || item.Kind == "music" {
		fmtExpr = "ba[ext=m4a]/ba/b"
		mt = "audio/mp4"
	}
	out, err := rt.RunYTDLP(ctx, cfg, item.WebURL, "-g", "-f", fmtExpr, "--no-playlist", "--", item.WebURL)
	if err != nil {
		return nil, err
	}
	firstURL := firstNonEmptyLine(string(out))
	if firstURL == "" {
		return nil, fmt.Errorf("无法解析 JSON Feed 播放地址")
	}
	return &ResolvedStream{
		UpstreamURL: firstURL,
		Headers:     map[string]string{"User-Agent": defaultUserAgent},
		Proxy:       rt.EffectiveProxy(cfg),
		MimeType:    mt,
		Duration:    item.Duration,
	}, nil
}

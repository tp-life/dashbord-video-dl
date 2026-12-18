package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type metingAdapter struct {
	typ string
}

func (a *metingAdapter) Type() string { return a.typ }

func (a *metingAdapter) endpoints(cfg store.SourceConfig) []string {
	var list []string
	if b := strings.TrimSpace(cfg.BaseURL); b != "" {
		list = append(list, strings.TrimRight(b, "/"))
	}
	if cfg.Builtin {
		for _, fallback := range []string{
			"https://api.i-meto.com/meting/api",
			"https://api.injahow.cn/meting/",
		} {
			f := strings.TrimRight(fallback, "/")
			dup := false
			for _, ex := range list {
				if ex == f {
					dup = true
					break
				}
			}
			if !dup {
				list = append(list, f)
			}
		}
	}
	return list
}

func (a *metingAdapter) provider(cfg store.SourceConfig) string {
	p := strings.TrimSpace(cfg.Options["provider"])
	switch p {
	case "tencent", "kugou", "kuwo", "netease":
		return p
	default:
		return "tencent"
	}
}

func (a *metingAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: "稻香", Kind: "music", Limit: 3})
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{
			OK:        false,
			LatencyMS: lat,
			Message:   "Meting 节点连接失败（可在数据源管理中配置自建 Meting 地址或切换其他源）: " + err.Error(),
		}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("%s (%s) 可用，返回 %d 首曲目", cfg.Name, a.provider(cfg), len(sp.Items)),
		SampleCount: len(sp.Items),
	}
}

type metingTrack struct {
	ID     any    `json:"id"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Artist any    `json:"artist"`
	Author string `json:"author"`
	Album  string `json:"album"`
	URL    string `json:"url"`
	Pic    string `json:"pic"`
	Lrc    string `json:"lrc"`
}

func (m metingTrack) normID() string {
	switch v := m.ID.(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%.0f", v)
	default:
		return ""
	}
}

func (m metingTrack) normArtist() string {
	if m.Author != "" {
		return m.Author
	}
	switch v := m.Artist.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, p := range v {
			if s, ok := p.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " / ")
	default:
		return ""
	}
}

func (a *metingAdapter) fetchList(ctx context.Context, cfg store.SourceConfig, rt *Runtime, queryParams string) ([]metingTrack, error) {
	var lastErr error
	for _, ep := range a.endpoints(cfg) {
		sep := "?"
		if strings.Contains(ep, "?") {
			sep = "&"
		}
		fullURL := ep + sep + queryParams
		b, _, err := rt.DoBytes(ctx, cfg, http.MethodGet, fullURL, map[string]string{"Accept": "application/json"}, nil)
		if err != nil {
			lastErr = err
			continue
		}
		var tracks []metingTrack
		if err := json.Unmarshal(b, &tracks); err != nil {
			lastErr = err
			continue
		}
		return tracks, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("未配置有效的 Meting API 地址")
	}
	return nil, lastErr
}

func (a *metingAdapter) toMediaItems(cfg store.SourceConfig, tracks []metingTrack, limit int) []store.MediaItem {
	items := make([]store.MediaItem, 0, len(tracks))
	for i, tr := range tracks {
		if limit > 0 && len(items) >= limit {
			break
		}
		title := tr.Name
		if title == "" {
			title = tr.Title
		}
		if title == "" {
			continue
		}
		rid := tr.normID()
		if rid == "" {
			rid = fmt.Sprintf("idx_%d", i)
		}
		items = append(items, store.MediaItem{
			ID:         cfg.ID + ":" + rid,
			SourceID:   cfg.ID,
			SourceName: cfg.Name,
			Kind:       "music",
			Title:      title,
			Artist:     tr.normArtist(),
			Album:      tr.Album,
			Cover:      fixHTTPS(tr.Pic),
			WebURL:     tr.URL,
			Playable:   true,
		})
	}
	return items
}

func (a *metingAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	if req.Kind == "video" {
		return SearchPage{}, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	params := fmt.Sprintf("server=%s&type=search&id=%s", url.QueryEscape(a.provider(cfg)), url.QueryEscape(strings.TrimSpace(req.Query)))
	tracks, err := a.fetchList(ctx, cfg, rt, params)
	if err != nil {
		return SearchPage{}, err
	}
	return SearchPage{Items: a.toMediaItems(cfg, tracks, limit), HasMore: false}, nil
}

func (a *metingAdapter) ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, _ string, limit int) ([]store.MediaItem, error) {
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: artistQuery, Kind: "music", Limit: limit})
	if err != nil {
		return nil, err
	}
	return sp.Items, nil
}

func (a *metingAdapter) RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error) {
	if seed.Artist != "" {
		items, err := a.ArtistTracks(ctx, cfg, rt, seed.Artist, "", seed.Limit)
		if err != nil {
			return nil, err
		}
		items = filterExcluded(items, seed.ExcludeIDs)
		rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		return items, nil
	}
	// Popular playlist via Meting (Netease hotlist fallback if tencent playlist unavailable).
	params := fmt.Sprintf("server=%s&type=playlist&id=3778678", url.QueryEscape("netease"))
	tracks, err := a.fetchList(ctx, cfg, rt, params)
	if err != nil {
		return nil, err
	}
	items := filterExcluded(a.toMediaItems(cfg, tracks, 50), seed.ExcludeIDs)
	rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	limit := seed.Limit
	if limit <= 0 {
		limit = 15
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func (a *metingAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, _ string) (*ResolvedStream, error) {
	if strings.HasPrefix(item.WebURL, "http://") || strings.HasPrefix(item.WebURL, "https://") {
		return &ResolvedStream{
			UpstreamURL: item.WebURL,
			Headers:     map[string]string{"User-Agent": defaultUserAgent},
			Proxy:       rt.EffectiveProxy(cfg),
			MimeType:    "audio/mpeg",
			Duration:    item.Duration,
		}, nil
	}
	_, rawID, ok := strings.Cut(item.ID, ":")
	if !ok || rawID == "" {
		return nil, fmt.Errorf("Meting 曲目 ID 无效")
	}
	eps := a.endpoints(cfg)
	if len(eps) == 0 {
		return nil, fmt.Errorf("未配置 Meting API 地址")
	}
	sep := "?"
	if strings.Contains(eps[0], "?") {
		sep = "&"
	}
	streamURL := fmt.Sprintf("%s%sserver=%s&type=url&id=%s", eps[0], sep, url.QueryEscape(a.provider(cfg)), url.QueryEscape(rawID))
	return &ResolvedStream{
		UpstreamURL: streamURL,
		Headers:     map[string]string{"User-Agent": defaultUserAgent},
		Proxy:       rt.EffectiveProxy(cfg),
		MimeType:    "audio/mpeg",
		Duration:    item.Duration,
	}, nil
}

func (a *metingAdapter) FetchLyrics(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem) (string, error) {
	_, rawID, ok := strings.Cut(item.ID, ":")
	if !ok || rawID == "" {
		return "", fmt.Errorf("Meting 曲目 ID 无效")
	}
	for _, ep := range a.endpoints(cfg) {
		sep := "?"
		if strings.Contains(ep, "?") {
			sep = "&"
		}
		u := fmt.Sprintf("%s%sserver=%s&type=lrc&id=%s", ep, sep, url.QueryEscape(a.provider(cfg)), url.QueryEscape(rawID))
		b, _, err := rt.DoBytes(ctx, cfg, http.MethodGet, u, nil, nil)
		if err == nil && len(strings.TrimSpace(string(b))) > 0 {
			return strings.TrimSpace(string(b)), nil
		}
	}
	return "", fmt.Errorf("未找到歌词")
}

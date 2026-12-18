package sources

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type soundcloudAdapter struct{}

func (a *soundcloudAdapter) Type() string { return "soundcloud" }

func (a *soundcloudAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	page, err := a.Search(ctx, cfg, rt, SearchRequest{Query: "ambient", Kind: "music", Limit: 3})
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{OK: false, LatencyMS: lat, Message: "SoundCloud 检测失败: " + err.Error()}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("SoundCloud 可用（返回 %d 条曲目）", len(page.Items)),
		SampleCount: len(page.Items),
	}
}

func (a *soundcloudAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	if req.Kind == "video" {
		return SearchPage{}, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 12
	}
	if limit > 20 {
		limit = 20
	}
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return SearchPage{}, nil
	}
	out, err := rt.RunYTDLP(ctx, cfg, "https://soundcloud.com/", "--flat-playlist", "--dump-json", "--", fmt.Sprintf("scsearch%d:%s", limit, q))
	if err != nil {
		return SearchPage{}, err
	}
	items := parseYTDLPFlatLines(cfg, out, "music", "")
	return SearchPage{Items: items, HasMore: false}, nil
}

func (a *soundcloudAdapter) ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, _ string, limit int) ([]store.MediaItem, error) {
	if limit <= 0 {
		limit = 15
	}
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: artistQuery, Kind: "music", Limit: limit})
	if err != nil {
		return nil, err
	}
	return sp.Items, nil
}

func (a *soundcloudAdapter) RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error) {
	genres := []string{"lofi chillhop", "electronic instrumental", "indie acoustic", "jazz beats", "synthwave"}
	q := seed.Artist
	if q == "" {
		q = genres[rand.IntN(len(genres))]
	}
	limit := seed.Limit
	if limit <= 0 {
		limit = 12
	}
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: q, Kind: "music", Limit: limit})
	if err != nil {
		return nil, err
	}
	return filterExcluded(sp.Items, seed.ExcludeIDs), nil
}

func (a *soundcloudAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, _ string) (*ResolvedStream, error) {
	if item.WebURL == "" {
		return nil, fmt.Errorf("缺少 SoundCloud 曲目链接")
	}
	out, err := rt.RunYTDLP(ctx, cfg, item.WebURL, "-g", "-f", "ba/b", "--no-playlist", "--", item.WebURL)
	if err != nil {
		return nil, err
	}
	firstURL := firstNonEmptyLine(string(out))
	if firstURL == "" {
		return nil, fmt.Errorf("未解析到 SoundCloud 音频直链")
	}
	return &ResolvedStream{
		UpstreamURL: firstURL,
		Headers:     map[string]string{"User-Agent": defaultUserAgent},
		Proxy:       rt.EffectiveProxy(cfg),
		MimeType:    "audio/mpeg",
		Duration:    item.Duration,
	}, nil
}

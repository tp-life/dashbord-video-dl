package sources

import (
	"context"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"dashbord-video-dl/internal/store"
)

// Registry orchestrates all media source adapters, aggregation, caching, lyrics, and fallback.
type Registry struct {
	rt       *Runtime
	adapters map[string]Adapter
}

// NewRegistry creates a Registry with all built-in and custom adapters registered.
func NewRegistry(st *store.Store) *Registry {
	r := &Registry{
		rt:       NewRuntime(st),
		adapters: map[string]Adapter{},
	}
	r.Register(&localAdapter{})
	r.Register(&bilibiliAdapter{})
	r.Register(&youtubeAdapter{})
	r.Register(&neteaseAdapter{typ: "netease"})
	r.Register(&neteaseAdapter{typ: "custom_netease"})
	r.Register(&metingAdapter{typ: "meting"})
	r.Register(&metingAdapter{typ: "custom_meting"})
	r.Register(&soundcloudAdapter{})
	r.Register(&subsonicAdapter{})
	r.Register(&rssAdapter{})
	r.Register(&jsonFeedAdapter{})
	return r
}

// Runtime returns the underlying shared Runtime.
func (r *Registry) Runtime() *Runtime { return r.rt }

// Register adds or replaces an adapter for its declared Type().
func (r *Registry) Register(a Adapter) {
	r.adapters[a.Type()] = a
}

func (r *Registry) adapterFor(typ string) Adapter {
	return r.adapters[typ]
}

func (r *Registry) timeoutFor(typ string) time.Duration {
	switch typ {
	case "youtube", "soundcloud":
		return ytdlpTimeout
	default:
		return defaultAPITimeout
	}
}

// CheckHealth tests connectivity of a configured source by ID.
func (r *Registry) CheckHealth(ctx context.Context, sourceID string) (HealthResult, error) {
	cfg, err := r.rt.Store.GetSourceRaw(sourceID)
	if err != nil {
		return HealthResult{}, err
	}
	ad := r.adapterFor(cfg.Type)
	if ad == nil {
		return HealthResult{OK: false, Message: "未找到对应的数据源适配器: " + cfg.Type}, nil
	}
	tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
	defer cancel()
	return ad.CheckHealth(tctx, cfg, r.rt), nil
}

// Search queries enabled sources concurrently and merges results with fault tolerance.
func (r *Registry) Search(ctx context.Context, req SearchRequest) SearchResponse {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return SearchResponse{Items: []store.MediaItem{}}
	}
	if req.Kind == "" {
		req.Kind = "all"
	}
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.Limit <= 0 {
		req.Limit = 20
	}

	srcs := r.rt.Store.ListSourcesRaw()
	var targets []store.SourceConfig
	for _, s := range srcs {
		if req.Source != "" && req.Source != "all" {
			if s.ID != req.Source {
				continue
			}
		} else if !s.Enabled {
			continue
		}
		if !sourceSupportsSearchKind(s, req.Kind) {
			continue
		}
		if _, ok := r.adapterFor(s.Type).(SearchAdapter); ok {
			targets = append(targets, s)
		}
	}

	type result struct {
		cfg  store.SourceConfig
		page SearchPage
		err  error
	}
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	perLimit := req.Limit
	if len(targets) > 1 && perLimit > 12 {
		perLimit = 12
	}
	for i, s := range targets {
		wg.Add(1)
		go func(idx int, cfg store.SourceConfig) {
			defer wg.Done()
			ad := r.adapterFor(cfg.Type).(SearchAdapter)
			tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
			defer cancel()
			subReq := req
			subReq.Limit = perLimit
			page, err := ad.Search(tctx, cfg, r.rt, subReq)
			results[idx] = result{cfg: cfg, page: page, err: err}
		}(i, s)
	}
	wg.Wait()

	var buckets [][]store.MediaItem
	var errs []SourceError
	hasMore := false
	for _, res := range results {
		if res.err != nil {
			errs = append(errs, SourceError{
				SourceID:   res.cfg.ID,
				SourceName: res.cfg.Name,
				Error:      res.err.Error(),
			})
			continue
		}
		if res.page.HasMore {
			hasMore = true
		}
		if len(res.page.Items) > 0 {
			buckets = append(buckets, res.page.Items)
		}
	}

	merged := interleaveBuckets(buckets)
	return SearchResponse{
		Items:        merged,
		SourceErrors: errs,
		HasMore:      hasMore,
	}
}

// Feed aggregates video recommendation feeds from enabled video_feed sources.
func (r *Registry) Feed(ctx context.Context, req FeedRequest) FeedResponse {
	if req.Source == "" {
		req.Source = "all"
	}
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.Limit <= 0 {
		req.Limit = 20
	}

	cacheKey := fmt.Sprintf("feed:%s:%s:%d:%d", req.Source, req.Category, req.Page, req.Limit)
	if !req.Refresh {
		if v, ok := r.rt.CacheGet(cacheKey); ok {
			if cached, ok := v.(FeedResponse); ok {
				return cached
			}
		}
	}

	srcs := r.rt.Store.ListSourcesRaw()
	var targets []store.SourceConfig
	var categories []FeedCategory

	for _, s := range srcs {
		if req.Source != "all" {
			if s.ID != req.Source {
				continue
			}
		} else if !s.Enabled {
			continue
		}
		if !slices.Contains(s.Capabilities, "video_feed") {
			continue
		}
		fa, ok := r.adapterFor(s.Type).(FeedAdapter)
		if !ok {
			continue
		}
		targets = append(targets, s)
		if req.Source != "all" {
			categories = append(categories, fa.FeedCategories(s)...)
		}
	}
	if req.Source == "all" {
		categories = []FeedCategory{
			{ID: "", Name: "全部推荐"},
			{ID: "popular", Name: "热门精选"},
			{ID: "music", Name: "音乐现场"},
			{ID: "tech", Name: "科技数码"},
		}
	}

	type result struct {
		cfg  store.SourceConfig
		page FeedPage
		err  error
	}
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	perLimit := req.Limit
	if len(targets) > 1 && perLimit > 12 {
		perLimit = 12
	}
	for i, s := range targets {
		wg.Add(1)
		go func(idx int, cfg store.SourceConfig) {
			defer wg.Done()
			fa := r.adapterFor(cfg.Type).(FeedAdapter)
			tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
			defer cancel()
			subReq := req
			subReq.Limit = perLimit
			page, err := fa.FetchFeed(tctx, cfg, r.rt, subReq)
			results[idx] = result{cfg: cfg, page: page, err: err}
		}(i, s)
	}
	wg.Wait()

	var buckets [][]store.MediaItem
	var errs []SourceError
	hasMore := false
	for _, res := range results {
		if res.err != nil {
			errs = append(errs, SourceError{
				SourceID:   res.cfg.ID,
				SourceName: res.cfg.Name,
				Error:      res.err.Error(),
			})
			continue
		}
		if res.page.HasMore {
			hasMore = true
		}
		if len(res.page.Items) > 0 {
			buckets = append(buckets, res.page.Items)
		}
	}

	out := FeedResponse{
		Items:        interleaveBuckets(buckets),
		Categories:   categories,
		SourceErrors: errs,
		HasMore:      hasMore,
	}
	if len(out.Items) > 0 {
		r.rt.CacheSet(cacheKey, out, feedCacheTTL)
	}
	return out
}

// Radio fetches a shuffled batch of tracks for "随心听" radio mode.
func (r *Registry) Radio(ctx context.Context, seed RadioSeed) ([]store.MediaItem, []SourceError) {
	if seed.Limit <= 0 {
		seed.Limit = 15
	}
	srcs := r.rt.Store.ListSourcesRaw()
	var targets []store.SourceConfig
	for _, s := range srcs {
		switch seed.Mode {
		case "local":
			if s.ID != "local" {
				continue
			}
		case "source":
			if s.ID != seed.SourceID {
				continue
			}
		default:
			if !s.Enabled {
				continue
			}
			// Skip slow yt-dlp sources in default "all" radio if faster music APIs exist,
			// unless artist mode is requested.
			if seed.Artist == "" && (s.Type == "youtube" || s.Type == "soundcloud") {
				continue
			}
		}
		if _, ok := r.adapterFor(s.Type).(RadioAdapter); ok {
			targets = append(targets, s)
		}
	}
	// Fallback: if no fast sources enabled, include all enabled radio sources.
	if len(targets) == 0 {
		for _, s := range srcs {
			if !s.Enabled {
				continue
			}
			if _, ok := r.adapterFor(s.Type).(RadioAdapter); ok {
				targets = append(targets, s)
			}
		}
	}

	type result struct {
		cfg   store.SourceConfig
		items []store.MediaItem
		err   error
	}
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	for i, s := range targets {
		wg.Add(1)
		go func(idx int, cfg store.SourceConfig) {
			defer wg.Done()
			ra := r.adapterFor(cfg.Type).(RadioAdapter)
			tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
			defer cancel()
			items, err := ra.RandomTracks(tctx, cfg, r.rt, seed)
			results[idx] = result{cfg: cfg, items: items, err: err}
		}(i, s)
	}
	wg.Wait()

	var all []store.MediaItem
	var errs []SourceError
	seen := map[string]bool{}
	for _, res := range results {
		if res.err != nil {
			errs = append(errs, SourceError{SourceID: res.cfg.ID, SourceName: res.cfg.Name, Error: res.err.Error()})
			continue
		}
		for _, it := range res.items {
			if seen[it.ID] || (seed.ExcludeIDs != nil && seed.ExcludeIDs[it.ID]) {
				continue
			}
			seen[it.ID] = true
			all = append(all, it)
		}
	}
	rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	if len(all) > seed.Limit {
		all = all[:seed.Limit]
	}
	return all, errs
}

// ArtistTracks aggregates top tracks for an artist across enabled music sources.
func (r *Registry) ArtistTracks(ctx context.Context, name, artistID, sourceID string, limit int) ([]store.MediaItem, []SourceError) {
	if limit <= 0 {
		limit = 20
	}
	srcs := r.rt.Store.ListSourcesRaw()
	var targets []store.SourceConfig
	for _, s := range srcs {
		if sourceID != "" && sourceID != "all" {
			if s.ID != sourceID {
				continue
			}
		} else if !s.Enabled {
			continue
		}
		if _, ok := r.adapterFor(s.Type).(ArtistAdapter); ok {
			targets = append(targets, s)
		}
	}

	type result struct {
		cfg   store.SourceConfig
		items []store.MediaItem
		err   error
	}
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	for i, s := range targets {
		wg.Add(1)
		go func(idx int, cfg store.SourceConfig) {
			defer wg.Done()
			aa := r.adapterFor(cfg.Type).(ArtistAdapter)
			tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
			defer cancel()
			aid := ""
			if cfg.ID == sourceID {
				aid = artistID
			}
			items, err := aa.ArtistTracks(tctx, cfg, r.rt, name, aid, limit)
			results[idx] = result{cfg: cfg, items: items, err: err}
		}(i, s)
	}
	wg.Wait()

	var buckets [][]store.MediaItem
	var errs []SourceError
	for _, res := range results {
		if res.err != nil {
			errs = append(errs, SourceError{SourceID: res.cfg.ID, SourceName: res.cfg.Name, Error: res.err.Error()})
			continue
		}
		if len(res.items) > 0 {
			buckets = append(buckets, res.items)
		}
	}
	merged := interleaveBuckets(buckets)
	if len(merged) > limit*2 {
		merged = merged[:limit*2]
	}
	return merged, errs
}

// FetchLyrics retrieves LRC lyrics for a track, falling back across enabled lyric-capable sources.
func (r *Registry) FetchLyrics(ctx context.Context, item store.MediaItem) (string, string) {
	cacheKey := fmt.Sprintf("lrc:%s:%s:%s", item.ID, strings.ToLower(item.Title), strings.ToLower(item.Artist))
	if v, ok := r.rt.CacheGet(cacheKey); ok {
		if cached, ok := v.([2]string); ok {
			return cached[0], cached[1]
		}
	}

	// 1. Try item's own source first.
	if item.SourceID != "" {
		if cfg, err := r.rt.Store.GetSourceRaw(item.SourceID); err == nil {
			if la, ok := r.adapterFor(cfg.Type).(LyricAdapter); ok {
				tctx, cancel := context.WithTimeout(ctx, defaultAPITimeout)
				lrc, err := la.FetchLyrics(tctx, cfg, r.rt, item)
				cancel()
				if err == nil && strings.TrimSpace(lrc) != "" {
					r.rt.CacheSet(cacheKey, [2]string{lrc, cfg.Name}, lyricsCacheTTL)
					return lrc, cfg.Name
				}
			}
		}
	}

	// 2. Fallback: search enabled lyric-capable sources by title + artist.
	q := strings.TrimSpace(cleanTrackText(item.Title) + " " + cleanTrackText(item.Artist))
	if q == "" {
		return "", ""
	}
	for _, cfg := range r.rt.Store.ListSourcesRaw() {
		if !cfg.Enabled || cfg.ID == item.SourceID {
			continue
		}
		la, okL := r.adapterFor(cfg.Type).(LyricAdapter)
		sa, okS := r.adapterFor(cfg.Type).(SearchAdapter)
		if !okL || !okS {
			continue
		}
		tctx, cancel := context.WithTimeout(ctx, defaultAPITimeout)
		sp, err := sa.Search(tctx, cfg, r.rt, SearchRequest{Query: q, Kind: "music", Limit: 3})
		if err == nil && len(sp.Items) > 0 {
			best := pickBestCandidate(item, sp.Items)
			if best != nil {
				if lrc, err := la.FetchLyrics(tctx, cfg, r.rt, *best); err == nil && strings.TrimSpace(lrc) != "" {
					cancel()
					r.rt.CacheSet(cacheKey, [2]string{lrc, cfg.Name}, lyricsCacheTTL)
					return lrc, cfg.Name
				}
			}
		}
		cancel()
	}
	return "", ""
}

// ResolveMedia resolves a playable stream and issues a Stream Ticket (or local task stream URL),
// performing cross-source fallback for music when enabled.
func (r *Registry) ResolveMedia(ctx context.Context, req ResolveRequest) (*ResolveResponse, error) {
	item := req.Item
	if item.ID == "" && item.WebURL == "" && item.LocalTaskID == "" {
		return nil, fmt.Errorf("%w: 缺少媒体条目信息", store.ErrInvalidInput)
	}
	prefer := req.Prefer
	if prefer == "" {
		if item.Kind == "music" {
			prefer = "audio"
		} else {
			prefer = "video"
		}
	}
	allowFallback := item.Kind == "music"
	if req.Fallback != nil {
		allowFallback = *req.Fallback
	} else if stCfg := r.rt.Store.Settings(); stCfg.AutoFallback != nil && !*stCfg.AutoFallback {
		allowFallback = false
	}

	// Local task fast path.
	if item.LocalTaskID != "" || item.SourceID == "local" {
		ad := r.adapterFor("local").(StreamAdapter)
		res, err := ad.ResolveStream(ctx, store.SourceConfig{ID: "local", Name: "本地媒体库", Type: "local"}, r.rt, item, prefer)
		if err != nil {
			return nil, err
		}
		return &ResolveResponse{
			StreamURL:      "/api/tasks/" + res.LocalTaskID + "/stream",
			MimeType:       res.MimeType,
			ResolvedSource: "本地媒体库",
		}, nil
	}

	// Check 10-min stream cache.
	cacheKey := fmt.Sprintf("stream:%s:%s:%v", item.ID, prefer, allowFallback)
	if v, ok := r.rt.CacheGet(cacheKey); ok {
		if cached, ok := v.(*ResolveResponse); ok {
			if _, valid := r.rt.LookupTicket(strings.TrimPrefix(cached.StreamURL, "/api/media/stream/")); valid {
				return cached, nil
			}
		}
	}

	var primaryErr error
	var primaryName string
	if cfg, err := r.rt.Store.GetSourceRaw(item.SourceID); err == nil {
		primaryName = cfg.Name
		if sa, ok := r.adapterFor(cfg.Type).(StreamAdapter); ok {
			tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
			res, err := sa.ResolveStream(tctx, cfg, r.rt, item, prefer)
			cancel()
			if err == nil && res != nil && !res.VIPTrial && !item.VIPOnly && res.UpstreamURL != "" {
				ticket := r.rt.IssueTicket(res)
				out := &ResolveResponse{
					StreamURL:      "/api/media/stream/" + ticket.ID,
					MimeType:       res.MimeType,
					ResolvedSource: cfg.Name,
					ExpiresAt:      ticket.ExpiresAt,
				}
				if res.AudioUpstreamURL != "" {
					audioRes := &ResolvedStream{
						UpstreamURL: res.AudioUpstreamURL,
						Headers:     res.Headers,
						Proxy:       res.Proxy,
						MimeType:    res.AudioMimeType,
					}
					audioTicket := r.rt.IssueTicket(audioRes)
					out.AudioStreamURL = "/api/media/stream/" + audioTicket.ID
					out.AudioMimeType = res.AudioMimeType
				}
				r.rt.CacheSet(cacheKey, out, streamCacheTTL)
				return out, nil
			}
			if err != nil {
				primaryErr = err
			} else if res != nil && (res.VIPTrial || item.VIPOnly) {
				primaryErr = fmt.Errorf("原音源仅提供试听或需要 VIP")
			}
		}
	}

	// Cross-source automatic fallback for music.
	if allowFallback && strings.TrimSpace(item.Title) != "" {
		fbQuery := strings.TrimSpace(cleanTrackText(item.Title) + " " + cleanTrackText(item.Artist))
		for _, cfg := range r.rt.Store.ListSourcesRaw() {
			if !cfg.Enabled || cfg.ID == item.SourceID {
				continue
			}
			if !slices.Contains(cfg.Capabilities, "music_search") {
				continue
			}
			searchAd, okSearch := r.adapterFor(cfg.Type).(SearchAdapter)
			streamAd, okStream := r.adapterFor(cfg.Type).(StreamAdapter)
			if !okSearch || !okStream {
				continue
			}
			tctx, cancel := context.WithTimeout(ctx, r.timeoutFor(cfg.Type))
			sp, err := searchAd.Search(tctx, cfg, r.rt, SearchRequest{Query: fbQuery, Kind: "music", Limit: 5})
			if err != nil || len(sp.Items) == 0 {
				cancel()
				continue
			}
			cand := pickBestCandidate(item, sp.Items)
			if cand == nil || cand.VIPOnly {
				cancel()
				continue
			}
			res, err := streamAd.ResolveStream(tctx, cfg, r.rt, *cand, "audio")
			if err != nil || res == nil || res.VIPTrial {
				cancel()
				continue
			}
			if res.LocalTaskID != "" {
				cancel()
				out := &ResolveResponse{
					StreamURL:      "/api/tasks/" + res.LocalTaskID + "/stream",
					MimeType:       res.MimeType,
					FallbackUsed:   true,
					FallbackFrom:   primaryName,
					ResolvedSource: cfg.Name,
				}
				r.rt.CacheSet(cacheKey, out, streamCacheTTL)
				return out, nil
			}
			if res.UpstreamURL != "" && r.rt.ProbeStreamURL(tctx, cfg, res) {
				cancel()
				ticket := r.rt.IssueTicket(res)
				out := &ResolveResponse{
					StreamURL:      "/api/media/stream/" + ticket.ID,
					MimeType:       res.MimeType,
					FallbackUsed:   true,
					FallbackFrom:   primaryName,
					ResolvedSource: cfg.Name,
					ExpiresAt:      ticket.ExpiresAt,
				}
				r.rt.CacheSet(cacheKey, out, streamCacheTTL)
				return out, nil
			}
			cancel()
		}
	}

	if primaryErr != nil {
		return nil, fmt.Errorf("无法解析可播音源：%v", primaryErr)
	}
	return nil, fmt.Errorf("未找到可用的播放数据源")
}

func sourceSupportsSearchKind(cfg store.SourceConfig, kind string) bool {
	switch kind {
	case "video":
		return slices.Contains(cfg.Capabilities, "video_search")
	case "music":
		return slices.Contains(cfg.Capabilities, "music_search")
	case "artist":
		return slices.Contains(cfg.Capabilities, "artist") || slices.Contains(cfg.Capabilities, "music_search")
	default:
		return slices.Contains(cfg.Capabilities, "video_search") || slices.Contains(cfg.Capabilities, "music_search")
	}
}

func interleaveBuckets(buckets [][]store.MediaItem) []store.MediaItem {
	total := 0
	for _, b := range buckets {
		total += len(b)
	}
	out := make([]store.MediaItem, 0, total)
	seen := make(map[string]bool, total)
	maxLen := 0
	for _, b := range buckets {
		if len(b) > maxLen {
			maxLen = len(b)
		}
	}
	for row := 0; row < maxLen; row++ {
		for _, b := range buckets {
			if row >= len(b) {
				continue
			}
			it := b[row]
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			out = append(out, it)
		}
	}
	return out
}

var bracketNoiseRe = regexp.MustCompile(`[\(\[（【][^)\]）】]*(live|mv|official|audio|remix|cover|伴奏|高清|无损|flac)[^)\]）】]*[\)\]）】]`)

func cleanTrackText(s string) string {
	s = strings.TrimSpace(s)
	s = bracketNoiseRe.ReplaceAllString(strings.ToLower(s), " ")
	return strings.Join(strings.Fields(s), " ")
}

// ScoreCandidate scores how well a candidate matches a target track (used in cross-source fallback).
func ScoreCandidate(target, cand store.MediaItem) int {
	score := 0
	tTitle := cleanTrackText(target.Title)
	cTitle := cleanTrackText(cand.Title)
	if tTitle != "" && cTitle != "" {
		if tTitle == cTitle {
			score += 60
		} else if strings.Contains(cTitle, tTitle) || strings.Contains(tTitle, cTitle) {
			score += 40
		}
	}
	tArtist := cleanTrackText(target.Artist)
	cArtist := cleanTrackText(cand.Artist)
	if tArtist != "" && cArtist != "" {
		if tArtist == cArtist {
			score += 30
		} else if strings.Contains(cArtist, tArtist) || strings.Contains(tArtist, cArtist) || strings.Contains(cTitle, tArtist) {
			score += 20
		}
	}
	if target.Duration > 0 && cand.Duration > 0 {
		diff := target.Duration - cand.Duration
		if diff < 0 {
			diff = -diff
		}
		if diff <= 15 {
			score += 20
		} else if diff <= 30 {
			score += 10
		}
	}
	if cand.VIPOnly {
		score -= 50
	}
	return score
}

func pickBestCandidate(target store.MediaItem, candidates []store.MediaItem) *store.MediaItem {
	if len(candidates) == 0 {
		return nil
	}
	type scored struct {
		item  store.MediaItem
		score int
	}
	list := make([]scored, len(candidates))
	for i, c := range candidates {
		list[i] = scored{item: c, score: ScoreCandidate(target, c)}
	}
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].score > list[j].score
	})
	if list[0].score < 20 {
		return nil
	}
	best := list[0].item
	return &best
}

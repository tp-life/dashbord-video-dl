package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type youtubeAdapter struct{}

func (a *youtubeAdapter) Type() string { return "youtube" }

func (a *youtubeAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	page, err := a.Search(ctx, cfg, rt, SearchRequest{Query: "lofi", Kind: "video", Limit: 3})
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{OK: false, LatencyMS: lat, Message: "YouTube 检测失败: " + err.Error()}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("YouTube 可用（返回 %d 条示例）", len(page.Items)),
		SampleCount: len(page.Items),
	}
}

func (a *youtubeAdapter) FeedCategories(cfg store.SourceConfig) []FeedCategory {
	cats := []FeedCategory{
		{ID: "trending", Name: "热门精选", SourceID: cfg.ID},
		{ID: "music", Name: "音乐热播", SourceID: cfg.ID},
		{ID: "tech", Name: "科技数码", SourceID: cfg.ID},
	}
	if strings.TrimSpace(cfg.Options["channels"]) != "" {
		cats = append([]FeedCategory{{ID: "channels", Name: "订阅频道", SourceID: cfg.ID}}, cats...)
	}
	return cats
}

func (a *youtubeAdapter) FetchFeed(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req FeedRequest) (FeedPage, error) {
	cat := req.Category
	if cat == "" {
		if strings.TrimSpace(cfg.Options["channels"]) != "" {
			cat = "channels"
		} else {
			cat = cfg.Options["default_topic"]
		}
	}
	if cat == "" {
		cat = "trending"
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 16
	}

	if cat == "channels" {
		rawCh := strings.TrimSpace(cfg.Options["channels"])
		if rawCh != "" {
			rss := &rssAdapter{}
			var all []store.MediaItem
			for _, token := range strings.Split(rawCh, ",") {
				token = strings.TrimSpace(token)
				if token == "" {
					continue
				}
				feedURL := normalizeRSSURL(token)
				subCfg := cfg
				subCfg.BaseURL = feedURL
				p, err := rss.FetchFeed(ctx, subCfg, rt, FeedRequest{Limit: 8})
				if err == nil {
					for i := range p.Items {
						p.Items[i].Category = "订阅频道"
					}
					all = append(all, p.Items...)
				}
			}
			if len(all) > limit {
				all = all[:limit]
			}
			return FeedPage{Items: all, HasMore: false}, nil
		}
	}

	query := "trending videos"
	kind := "video"
	switch cat {
	case "music":
		query = "official music video"
		kind = "music"
	case "tech":
		query = "tech review 2026"
	default:
		if region := strings.TrimSpace(cfg.Options["region"]); region != "" {
			query = "popular videos " + region
		}
	}
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: query, Kind: kind, Limit: limit})
	if err != nil {
		return FeedPage{}, err
	}
	return FeedPage{Items: sp.Items, HasMore: false}, nil
}

func (a *youtubeAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 12
	}
	if limit > 25 {
		limit = 25
	}
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return SearchPage{}, nil
	}
	searchExpr := fmt.Sprintf("ytsearch%d:%s", limit, q)
	if req.Kind == "music" {
		searchExpr = fmt.Sprintf("ytsearch%d:%s official audio", limit, q)
	}
	out, err := rt.RunYTDLP(ctx, cfg, "https://www.youtube.com/", "--flat-playlist", "--dump-json", "--", searchExpr)
	if err != nil {
		return SearchPage{}, err
	}
	kind := "video"
	if req.Kind == "music" {
		kind = "music"
	}
	items := parseYTDLPFlatLines(cfg, out, kind, "https://www.youtube.com/watch?v=")
	return SearchPage{Items: items, HasMore: false}, nil
}

func (a *youtubeAdapter) ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, _ string, limit int) ([]store.MediaItem, error) {
	if limit <= 0 {
		limit = 15
	}
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: artistQuery + " songs", Kind: "music", Limit: limit})
	if err != nil {
		return nil, err
	}
	return sp.Items, nil
}

func (a *youtubeAdapter) RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error) {
	topics := []string{"chill lofi beats", "pop hits official audio", "acoustic indie music", "mandopop hits", "city pop music"}
	q := seed.Artist
	if q == "" {
		q = topics[rand.IntN(len(topics))]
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

type ytdlpFormat struct {
	FormatID    string            `json:"format_id"`
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	Protocol    string            `json:"protocol"`
	VCodec      string            `json:"vcodec"`
	ACodec      string            `json:"acodec"`
	Height      int               `json:"height"`
	ABR         float64           `json:"abr"`
	TBR         float64           `json:"tbr"`
	HTTPHeaders map[string]string `json:"http_headers"`
}

type ytdlpInfoJSON struct {
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	Protocol    string            `json:"protocol"`
	VCodec      string            `json:"vcodec"`
	ACodec      string            `json:"acodec"`
	Duration    float64           `json:"duration"`
	HTTPHeaders map[string]string `json:"http_headers"`
	Formats     []ytdlpFormat     `json:"formats"`
}

type pickedStreams struct {
	Primary *ytdlpFormat
	Audio   *ytdlpFormat // non-nil when Primary is video-only DASH and requires companion audio
}

func (a *youtubeAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, prefer string) (*ResolvedStream, error) {
	webURL := item.WebURL
	if webURL == "" {
		if _, raw, ok := strings.Cut(item.ID, ":"); ok && raw != "" {
			webURL = "https://www.youtube.com/watch?v=" + raw
		}
	}
	if webURL == "" {
		return nil, fmt.Errorf("缺少 YouTube 链接")
	}

	wantAudio := prefer == "audio" || item.Kind == "music"
	maxHeight := 720
	if rt.Store != nil {
		switch rt.Store.Settings().StreamQuality {
		case "1080p":
			maxHeight = 1080
		case "480p":
			maxHeight = 480
		case "best":
			maxHeight = 2160
		}
	}

	// Attempt 1: default yt-dlp client (fast, supports cookies if configured).
	// Attempt 2: android_vr / tv / web_safari clients which reliably expose direct HTTPS
	// DASH and progressive streams even when web client only returns SABR/HLS.
	attempts := [][]string{
		{"--dump-single-json", "--no-playlist", "--ignore-no-formats-error", "--", webURL},
		{"--dump-single-json", "--no-playlist", "--ignore-no-formats-error", "--extractor-args", "youtube:player_client=android_vr,tv,web_safari,web", "--", webURL},
	}

	var lastErr error
	for _, args := range attempts {
		out, err := rt.RunYTDLP(ctx, cfg, webURL, args...)
		if err != nil {
			lastErr = err
			continue
		}
		var info ytdlpInfoJSON
		if err := json.Unmarshal(out, &info); err != nil {
			lastErr = fmt.Errorf("解析 YouTube 元数据失败: %w", err)
			continue
		}
		picked := pickBestYTDLPStreams(info.Formats, wantAudio, maxHeight)
		if picked.Primary == nil && isDirectHTTPProtocol(info.Protocol) && info.URL != "" {
			picked.Primary = &ytdlpFormat{
				URL:         info.URL,
				Ext:         info.Ext,
				Protocol:    info.Protocol,
				VCodec:      info.VCodec,
				ACodec:      info.ACodec,
				HTTPHeaders: info.HTTPHeaders,
			}
		}
		if picked.Primary == nil {
			lastErr = fmt.Errorf("未找到可直接流式播放的 YouTube 轨道（%s）", summarizeFormats(info.Formats))
			continue
		}
		hdrs := map[string]string{"User-Agent": defaultUserAgent}
		for k, v := range picked.Primary.HTTPHeaders {
			if v != "" {
				hdrs[k] = v
			}
		}
		dur := item.Duration
		if dur <= 0 && info.Duration > 0 {
			dur = int64(info.Duration)
		}
		rs := &ResolvedStream{
			UpstreamURL: picked.Primary.URL,
			Headers:     hdrs,
			Proxy:       rt.EffectiveProxy(cfg),
			MimeType:    mimeForYTDLPFormat(*picked.Primary, wantAudio),
			Duration:    dur,
		}
		if picked.Audio != nil {
			rs.AudioUpstreamURL = picked.Audio.URL
			rs.AudioMimeType = mimeForYTDLPFormat(*picked.Audio, true)
		}
		return rs, nil
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("未解析到 YouTube 播放直链")
}

func isDirectHTTPProtocol(proto string) bool {
	p := strings.ToLower(strings.TrimSpace(proto))
	return p == "" || p == "https" || p == "http"
}

func hasCodec(c string) bool {
	c = strings.ToLower(strings.TrimSpace(c))
	return c != "" && c != "none"
}

func summarizeFormats(formats []ytdlpFormat) string {
	if len(formats) == 0 {
		return "yt-dlp 未返回任何轨道"
	}
	seen := map[string]bool{}
	var parts []string
	for _, f := range formats {
		k := f.Protocol + "/" + f.Ext
		if !seen[k] {
			seen[k] = true
			parts = append(parts, k)
			if len(parts) >= 4 {
				break
			}
		}
	}
	return fmt.Sprintf("共 %d 条轨道，协议: %s", len(formats), strings.Join(parts, ", "))
}

// pickBestYTDLPStreams selects either a single direct HTTP muxed/audio stream,
// or a matched (video-only DASH + audio-only DASH) direct HTTP pair for HD browser playback.
func pickBestYTDLPStreams(formats []ytdlpFormat, wantAudio bool, maxHeight int) pickedStreams {
	if len(formats) == 0 {
		return pickedStreams{}
	}

	var bestAudio *ytdlpFormat
	bestAudioScore := -1
	var bestMuxed *ytdlpFormat
	bestMuxedScore := -1
	var bestVideoOnly *ytdlpFormat
	bestVideoScore := -1

	for i := range formats {
		f := &formats[i]
		if f.URL == "" || !isDirectHTTPProtocol(f.Protocol) {
			continue
		}
		ext := strings.ToLower(strings.TrimSpace(f.Ext))
		if ext == "mhtml" || ext == "jpg" || ext == "webp" || ext == "png" {
			continue
		}
		hasV := hasCodec(f.VCodec)
		hasA := hasCodec(f.ACodec)
		if !hasV && !hasA {
			continue
		}

		// Score audio-only candidates
		if hasA && !hasV {
			sc := 1000
			switch ext {
			case "m4a", "mp4":
				sc += 220
			case "mp3":
				sc += 180
			case "webm", "opus", "ogg":
				sc += 160
			}
			abr := f.ABR
			if abr <= 0 {
				abr = f.TBR
			}
			if abr > 0 {
				sc += int(min(abr, 320))
			}
			if sc > bestAudioScore {
				bestAudioScore = sc
				bestAudio = f
			}
		}

		// Score muxed (video + audio) candidates
		if hasV && hasA {
			sc := 1000
			if ext == "mp4" {
				sc += 200
			} else if ext == "webm" {
				sc += 120
			}
			if f.Height > 0 {
				if maxHeight > 0 && f.Height <= maxHeight {
					sc += f.Height
				} else if maxHeight > 0 && f.Height > maxHeight {
					sc += maxHeight - (f.Height-maxHeight)/4
				} else {
					sc += f.Height
				}
			}
			if sc > bestMuxedScore {
				bestMuxedScore = sc
				bestMuxed = f
			}
		}

		// Score video-only DASH candidates (prefer H.264/avc1 mp4 for universal browser decode)
		if hasV && !hasA {
			sc := 1000
			vc := strings.ToLower(f.VCodec)
			switch {
			case ext == "mp4" && strings.HasPrefix(vc, "avc"):
				sc += 300
			case ext == "mp4":
				sc += 200
			case ext == "webm":
				sc += 140
			}
			if f.Height > 0 {
				if maxHeight > 0 && f.Height <= maxHeight {
					sc += f.Height
				} else if maxHeight > 0 && f.Height > maxHeight {
					sc += maxHeight - (f.Height-maxHeight)/2
				} else {
					sc += f.Height
				}
			}
			if sc > bestVideoScore {
				bestVideoScore = sc
				bestVideoOnly = f
			}
		}
	}

	if wantAudio {
		if bestAudio != nil {
			return pickedStreams{Primary: bestAudio}
		}
		if bestMuxed != nil {
			return pickedStreams{Primary: bestMuxed}
		}
		return pickedStreams{}
	}

	// Video playback preference:
	// 1. High-res muxed stream (>= 720p) if available (single connection).
	if bestMuxed != nil && bestMuxed.Height >= 720 {
		return pickedStreams{Primary: bestMuxed}
	}
	// 2. Paired DASH video-only + audio-only (gives 720p/1080p HD on modern YouTube!).
	if bestVideoOnly != nil && bestAudio != nil {
		return pickedStreams{Primary: bestVideoOnly, Audio: bestAudio}
	}
	// 3. Lower-res muxed fallback (e.g. format 18 360p mp4).
	if bestMuxed != nil {
		return pickedStreams{Primary: bestMuxed}
	}
	// 4. Video-only fallback if silent clip.
	if bestVideoOnly != nil {
		return pickedStreams{Primary: bestVideoOnly}
	}
	return pickedStreams{}
}

func mimeForYTDLPFormat(f ytdlpFormat, wantAudio bool) string {
	ext := strings.ToLower(strings.TrimSpace(f.Ext))
	if wantAudio && !hasCodec(f.VCodec) {
		switch ext {
		case "webm", "opus":
			return "audio/webm"
		case "ogg":
			return "audio/ogg"
		case "mp3":
			return "audio/mpeg"
		default:
			return "audio/mp4"
		}
	}
	switch ext {
	case "webm":
		return "video/webm"
	default:
		return "video/mp4"
	}
}

func parseYTDLPFlatLines(cfg store.SourceConfig, raw []byte, kind, defaultURLPrefix string) []store.MediaItem {
	var items []store.MediaItem
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var entry struct {
			ID         string  `json:"id"`
			Title      string  `json:"title"`
			Uploader   string  `json:"uploader"`
			Channel    string  `json:"channel"`
			ChannelID  string  `json:"channel_id"`
			Duration   float64 `json:"duration"`
			ViewCount  int64   `json:"view_count"`
			URL        string  `json:"url"`
			WebpageURL string  `json:"webpage_url"`
			Thumbnail  string  `json:"thumbnail"`
			Thumbnails []struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil || entry.ID == "" {
			continue
		}
		webURL := entry.WebpageURL
		if webURL == "" {
			if strings.HasPrefix(entry.URL, "http") {
				webURL = entry.URL
			} else if defaultURLPrefix != "" {
				webURL = defaultURLPrefix + entry.ID
			}
		}
		artist := entry.Uploader
		if artist == "" {
			artist = entry.Channel
		}
		cover := entry.Thumbnail
		if cover == "" && len(entry.Thumbnails) > 0 {
			cover = entry.Thumbnails[len(entry.Thumbnails)-1].URL
		}
		items = append(items, store.MediaItem{
			ID:         cfg.ID + ":" + entry.ID,
			SourceID:   cfg.ID,
			SourceName: cfg.Name,
			Kind:       kind,
			Title:      entry.Title,
			Artist:     artist,
			ArtistID:   entry.ChannelID,
			Cover:      fixHTTPS(cover),
			Duration:   int64(entry.Duration),
			WebURL:     webURL,
			Playable:   true,
			ViewCount:  entry.ViewCount,
		})
	}
	return items
}

func filterExcluded(items []store.MediaItem, exclude map[string]bool) []store.MediaItem {
	if len(exclude) == 0 {
		return items
	}
	out := make([]store.MediaItem, 0, len(items))
	for _, it := range items {
		if !exclude[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

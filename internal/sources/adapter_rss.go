package sources

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type rssAdapter struct{}

func (a *rssAdapter) Type() string { return "rss" }

var (
	ytChannelURLRe = regexp.MustCompile(`youtube\.com/channel/(UC[A-Za-z0-9_-]+)`)
	ytChannelIDRe  = regexp.MustCompile(`^UC[A-Za-z0-9_-]{16,}$`)
)

func normalizeRSSURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if ytChannelIDRe.MatchString(raw) {
		return "https://www.youtube.com/feeds/videos.xml?channel_id=" + raw
	}
	if m := ytChannelURLRe.FindStringSubmatch(raw); len(m) == 2 {
		return "https://www.youtube.com/feeds/videos.xml?channel_id=" + m[1]
	}
	return raw
}

func (a *rssAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	page, err := a.FetchFeed(ctx, cfg, rt, FeedRequest{Page: 1, Limit: 5})
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{OK: false, LatencyMS: lat, Message: "RSS/Atom 解析失败: " + err.Error()}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("订阅流解析正常（获取 %d 条条目）", len(page.Items)),
		SampleCount: len(page.Items),
	}
}

func (a *rssAdapter) FeedCategories(cfg store.SourceConfig) []FeedCategory {
	return []FeedCategory{{ID: "default", Name: cfg.Name, SourceID: cfg.ID}}
}

type rssDocument struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title     string `xml:"title"`
			Link      string `xml:"link"`
			GUID      string `xml:"guid"`
			PubDate   string `xml:"pubDate"`
			Author    string `xml:"author"`
			Creator   string `xml:"creator"`
			Enclosure struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"enclosure"`
			MediaThumb struct {
				URL string `xml:"url,attr"`
			} `xml:"thumbnail"`
		} `xml:"item"`
	} `xml:"channel"`
}

type atomDocument struct {
	Title   string `xml:"title"`
	Entries []struct {
		ID        string `xml:"id"`
		Title     string `xml:"title"`
		Published string `xml:"published"`
		Updated   string `xml:"updated"`
		Author    struct {
			Name string `xml:"name"`
		} `xml:"author"`
		Links []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
			Type string `xml:"type,attr"`
		} `xml:"link"`
		MediaGroup struct {
			Thumbnail struct {
				URL string `xml:"url,attr"`
			} `xml:"thumbnail"`
		} `xml:"group"`
	} `xml:"entry"`
}

func (a *rssAdapter) FetchFeed(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req FeedRequest) (FeedPage, error) {
	feedURL := normalizeRSSURL(cfg.BaseURL)
	if feedURL == "" {
		return FeedPage{}, fmt.Errorf("未配置 RSS / Atom 订阅地址")
	}
	b, _, err := rt.DoBytes(ctx, cfg, http.MethodGet, feedURL, map[string]string{"Accept": "application/xml, text/xml, application/atom+xml, application/rss+xml"}, nil)
	if err != nil {
		return FeedPage{}, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}

	var items []store.MediaItem

	var rss rssDocument
	if err := xml.Unmarshal(b, &rss); err == nil && len(rss.Channel.Items) > 0 {
		for i, it := range rss.Channel.Items {
			if len(items) >= limit {
				break
			}
			id := strings.TrimSpace(it.GUID)
			if id == "" {
				id = strings.TrimSpace(it.Link)
			}
			if id == "" {
				id = fmt.Sprintf("rss_%d", i)
			}
			kind := "video"
			if strings.HasPrefix(strings.ToLower(it.Enclosure.Type), "audio/") {
				kind = "music"
			}
			webURL := strings.TrimSpace(it.Enclosure.URL)
			if webURL == "" {
				webURL = strings.TrimSpace(it.Link)
			}
			artist := strings.TrimSpace(it.Creator)
			if artist == "" {
				artist = strings.TrimSpace(it.Author)
			}
			if artist == "" {
				artist = strings.TrimSpace(rss.Channel.Title)
			}
			var tags []string
			if it.Enclosure.URL != "" {
				tags = append(tags, "enclosure:"+it.Enclosure.URL)
			}
			items = append(items, store.MediaItem{
				ID:          cfg.ID + ":" + id,
				SourceID:    cfg.ID,
				SourceName:  cfg.Name,
				Kind:        kind,
				Title:       strings.TrimSpace(it.Title),
				Artist:      artist,
				Cover:       fixHTTPS(it.MediaThumb.URL),
				WebURL:      webURL,
				Playable:    webURL != "",
				PublishedAt: strings.TrimSpace(it.PubDate),
				Tags:        tags,
			})
		}
		return FeedPage{Items: items, HasMore: false}, nil
	}

	var atom atomDocument
	if err := xml.Unmarshal(b, &atom); err == nil && len(atom.Entries) > 0 {
		for i, en := range atom.Entries {
			if len(items) >= limit {
				break
			}
			id := strings.TrimSpace(en.ID)
			if id == "" {
				id = fmt.Sprintf("atom_%d", i)
			}
			var linkURL, enclosureURL string
			kind := "video"
			for _, l := range en.Links {
				if l.Rel == "enclosure" && l.Href != "" {
					enclosureURL = l.Href
					if strings.HasPrefix(strings.ToLower(l.Type), "audio/") {
						kind = "music"
					}
				} else if linkURL == "" && l.Href != "" {
					linkURL = l.Href
				}
			}
			webURL := linkURL
			if webURL == "" {
				webURL = enclosureURL
			}
			artist := strings.TrimSpace(en.Author.Name)
			if artist == "" {
				artist = strings.TrimSpace(atom.Title)
			}
			pub := strings.TrimSpace(en.Published)
			if pub == "" {
				pub = strings.TrimSpace(en.Updated)
			}
			var tags []string
			if enclosureURL != "" {
				tags = append(tags, "enclosure:"+enclosureURL)
			}
			items = append(items, store.MediaItem{
				ID:          cfg.ID + ":" + id,
				SourceID:    cfg.ID,
				SourceName:  cfg.Name,
				Kind:        kind,
				Title:       strings.TrimSpace(en.Title),
				Artist:      artist,
				Cover:       fixHTTPS(en.MediaGroup.Thumbnail.URL),
				WebURL:      webURL,
				Playable:    webURL != "",
				PublishedAt: pub,
				Tags:        tags,
			})
		}
		return FeedPage{Items: items, HasMore: false}, nil
	}

	return FeedPage{}, fmt.Errorf("未识别到有效的 RSS 2.0 或 Atom 内容")
}

func (a *rssAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, prefer string) (*ResolvedStream, error) {
	for _, t := range item.Tags {
		if strings.HasPrefix(t, "enclosure:") {
			u := strings.TrimPrefix(t, "enclosure:")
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
		return nil, fmt.Errorf("RSS 条目缺少播放地址")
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
		return nil, fmt.Errorf("无法从订阅条目解析直链")
	}
	return &ResolvedStream{
		UpstreamURL: firstURL,
		Headers:     map[string]string{"User-Agent": defaultUserAgent},
		Proxy:       rt.EffectiveProxy(cfg),
		MimeType:    mt,
		Duration:    item.Duration,
	}, nil
}

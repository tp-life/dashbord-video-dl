package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type neteaseAdapter struct {
	typ string
}

func (a *neteaseAdapter) Type() string { return a.typ }

func (a *neteaseAdapter) isCustomAPI(cfg store.SourceConfig) bool {
	b := strings.TrimSpace(cfg.BaseURL)
	return b != "" && !strings.Contains(strings.ToLower(b), "music.163.com")
}

func (a *neteaseAdapter) baseURL(cfg store.SourceConfig) string {
	b := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if b == "" {
		return "https://music.163.com"
	}
	return b
}

func (a *neteaseAdapter) headers() map[string]string {
	return map[string]string{
		"Referer": "https://music.163.com/",
		"Origin":  "https://music.163.com",
		"Accept":  "application/json, text/plain, */*",
	}
}

func (a *neteaseAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: "晴天", Kind: "music", Limit: 3})
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return HealthResult{
			OK:        false,
			LatencyMS: lat,
			Message:   "网易云节点连接失败（可在数据源管理中配置自建 NeteaseCloudMusicApi 或切换其他源）: " + err.Error(),
		}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   lat,
		Message:     fmt.Sprintf("%s 可用（返回 %d 首示例曲目）", cfg.Name, len(sp.Items)),
		SampleCount: len(sp.Items),
	}
}

func (a *neteaseAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	if req.Kind == "video" {
		return SearchPage{}, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * limit
	q := url.QueryEscape(strings.TrimSpace(req.Query))
	searchType := 1 // 1 = songs, 100 = artists
	if req.Kind == "artist" {
		searchType = 100
	}

	base := a.baseURL(cfg)
	var endpoint string
	if a.isCustomAPI(cfg) {
		endpoint = fmt.Sprintf("%s/cloudsearch?keywords=%s&type=%d&limit=%d&offset=%d", base, q, searchType, limit, offset)
	} else {
		endpoint = fmt.Sprintf("%s/api/search/get/web?s=%s&type=%d&limit=%d&offset=%d", base, q, searchType, limit, offset)
	}

	var resp struct {
		Code   int `json:"code"`
		Result struct {
			SongCount   int               `json:"songCount"`
			ArtistCount int               `json:"artistCount"`
			Songs       []neteaseTrackRaw `json:"songs"`
			Artists     []struct {
				ID        int64  `json:"id"`
				Name      string `json:"name"`
				PicURL    string `json:"picUrl"`
				Img1v1URL string `json:"img1v1Url"`
			} `json:"artists"`
		} `json:"result"`
	}

	if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil, &resp); err != nil {
		return SearchPage{}, err
	}
	if resp.Code != 200 && resp.Code != 0 {
		return SearchPage{}, fmt.Errorf("网易云接口返回状态码 %d", resp.Code)
	}

	if req.Kind == "artist" {
		items := make([]store.MediaItem, 0, len(resp.Result.Artists))
		for _, ar := range resp.Result.Artists {
			cover := ar.PicURL
			if cover == "" {
				cover = ar.Img1v1URL
			}
			items = append(items, store.MediaItem{
				ID:         fmt.Sprintf("%s:artist:%d", cfg.ID, ar.ID),
				SourceID:   cfg.ID,
				SourceName: cfg.Name,
				Kind:       "artist",
				Title:      ar.Name,
				Artist:     ar.Name,
				ArtistID:   strconv.FormatInt(ar.ID, 10),
				Cover:      fixHTTPS(cover),
				Playable:   false,
			})
		}
		return SearchPage{Items: items, HasMore: offset+len(items) < resp.Result.ArtistCount}, nil
	}

	items := a.convertTracks(cfg, resp.Result.Songs)
	return SearchPage{Items: items, HasMore: offset+len(items) < resp.Result.SongCount}, nil
}

func (a *neteaseAdapter) convertTracks(cfg store.SourceConfig, tracks []neteaseTrackRaw) []store.MediaItem {
	const webBase = "https://music.163.com"
	items := make([]store.MediaItem, 0, len(tracks))
	for _, s := range tracks {
		if s.ID == 0 {
			continue
		}
		durMS := s.DT
		if durMS == 0 {
			durMS = s.Duration
		}
		arList := s.AR
		if len(arList) == 0 {
			arList = s.Artists
		}
		var names []string
		var firstArID string
		for _, ar := range arList {
			if ar.Name != "" {
				names = append(names, ar.Name)
			}
			if firstArID == "" && ar.ID > 0 {
				firstArID = strconv.FormatInt(ar.ID, 10)
			}
		}
		album := s.AL.Name
		cover := s.AL.PicURL
		if album == "" {
			album = s.Album.Name
		}
		if cover == "" {
			cover = s.Album.PicURL
		}
		sid := strconv.FormatInt(s.ID, 10)
		items = append(items, store.MediaItem{
			ID:         cfg.ID + ":" + sid,
			SourceID:   cfg.ID,
			SourceName: cfg.Name,
			Kind:       "music",
			Title:      s.Name,
			Artist:     strings.Join(names, " / "),
			ArtistID:   firstArID,
			Album:      album,
			Cover:      fixHTTPS(cover),
			Duration:   durMS / 1000,
			WebURL:     webBase + "/#/song?id=" + sid,
			Playable:   true,
			VIPOnly:    s.Fee == 1,
		})
	}
	return items
}

func (a *neteaseAdapter) ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, artistID string, limit int) ([]store.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	if artistID != "" && a.isCustomAPI(cfg) {
		endpoint := fmt.Sprintf("%s/artist/top/song?id=%s", a.baseURL(cfg), url.QueryEscape(artistID))
		var resp struct {
			Code  int               `json:"code"`
			Songs []neteaseTrackRaw `json:"songs"`
		}
		if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil, &resp); err == nil && len(resp.Songs) > 0 {
			items := a.convertTracks(cfg, resp.Songs)
			if len(items) > limit {
				items = items[:limit]
			}
			return items, nil
		}
	}
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: artistQuery, Kind: "music", Limit: limit})
	if err != nil {
		return nil, err
	}
	return sp.Items, nil
}

func (a *neteaseAdapter) RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error) {
	if seed.Artist != "" {
		items, err := a.ArtistTracks(ctx, cfg, rt, seed.Artist, "", seed.Limit)
		if err != nil {
			return nil, err
		}
		items = filterExcluded(items, seed.ExcludeIDs)
		rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		return items, nil
	}

	playlists := []string{"3778678", "19723756", "3779629"}
	plID := playlists[rand.IntN(len(playlists))]
	base := a.baseURL(cfg)
	var endpoint string
	if a.isCustomAPI(cfg) {
		endpoint = fmt.Sprintf("%s/playlist/track/all?id=%s&limit=50", base, plID)
	} else {
		endpoint = fmt.Sprintf("%s/api/playlist/detail?id=%s", base, plID)
	}

	b, _, err := rt.DoBytes(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Songs  []neteaseTrackRaw `json:"songs"`
		Result struct {
			Tracks []neteaseTrackRaw `json:"tracks"`
		} `json:"result"`
		Playlist struct {
			Tracks []neteaseTrackRaw `json:"tracks"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	tracks := raw.Songs
	if len(tracks) == 0 {
		tracks = raw.Playlist.Tracks
	}
	if len(tracks) == 0 {
		tracks = raw.Result.Tracks
	}
	items := filterExcluded(a.convertTracks(cfg, tracks), seed.ExcludeIDs)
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

type neteaseTrackRaw struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Duration int64  `json:"duration"`
	DT       int64  `json:"dt"`
	Fee      int    `json:"fee"`
	Artists  []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artists"`
	AR []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"ar"`
	Album struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
	AL struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"al"`
}

func (a *neteaseAdapter) ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, _ string) (*ResolvedStream, error) {
	_, rawID, ok := strings.Cut(item.ID, ":")
	if !ok || rawID == "" {
		rawID = item.ID
	}
	base := a.baseURL(cfg)
	var endpoint string
	if a.isCustomAPI(cfg) {
		endpoint = fmt.Sprintf("%s/song/url/v1?id=%s&level=exhigh", base, url.QueryEscape(rawID))
	} else {
		endpoint = fmt.Sprintf("%s/api/song/enhance/player/url?ids=[%s]&br=320000", base, url.QueryEscape(rawID))
	}

	var resp struct {
		Code int `json:"code"`
		Data []struct {
			URL           string `json:"url"`
			Type          string `json:"type"`
			Time          int64  `json:"time"`
			Fee           int    `json:"fee"`
			FreeTrialInfo any    `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil, &resp); err == nil && len(resp.Data) > 0 && resp.Data[0].URL != "" {
		d := resp.Data[0]
		durSec := d.Time / 1000
		vipTrial := d.FreeTrialInfo != nil || (item.Duration > 60 && durSec > 0 && durSec <= 35)
		mt := "audio/mpeg"
		if strings.EqualFold(d.Type, "flac") {
			mt = "audio/flac"
		} else if strings.EqualFold(d.Type, "m4a") {
			mt = "audio/mp4"
		}
		return &ResolvedStream{
			UpstreamURL: fixHTTPS(d.URL),
			Headers:     a.headers(),
			Proxy:       rt.EffectiveProxy(cfg),
			MimeType:    mt,
			Duration:    durSec,
			VIPTrial:    vipTrial,
		}, nil
	}

	if item.VIPOnly {
		return &ResolvedStream{VIPTrial: true}, fmt.Errorf("网易云 VIP 曲目，需要切换其他音源")
	}

	outer := base + "/song/media/outer/url?id=" + url.QueryEscape(rawID) + ".mp3"
	return &ResolvedStream{
		UpstreamURL: outer,
		Headers:     a.headers(),
		Proxy:       rt.EffectiveProxy(cfg),
		MimeType:    "audio/mpeg",
		Duration:    item.Duration,
	}, nil
}

func (a *neteaseAdapter) FetchLyrics(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem) (string, error) {
	_, rawID, ok := strings.Cut(item.ID, ":")
	if !ok || rawID == "" {
		return "", fmt.Errorf("无效曲目 ID")
	}
	base := a.baseURL(cfg)
	var endpoint string
	if a.isCustomAPI(cfg) {
		endpoint = fmt.Sprintf("%s/lyric?id=%s", base, url.QueryEscape(rawID))
	} else {
		endpoint = fmt.Sprintf("%s/api/song/lyric?id=%s&lv=1&tv=-1", base, url.QueryEscape(rawID))
	}
	var resp struct {
		Lrc struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, endpoint, a.headers(), nil, &resp); err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Lrc.Lyric), nil
}

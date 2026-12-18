package sources

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type subsonicAdapter struct{}

func (a *subsonicAdapter) Type() string { return "subsonic" }

func (a *subsonicAdapter) buildURL(cfg store.SourceConfig, endpoint string, extra url.Values) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("未配置 Subsonic 服务地址")
	}
	if cfg.Auth == nil || cfg.Auth.Username == "" || cfg.Auth.Password == "" {
		return "", fmt.Errorf("Subsonic 缺少用户名或密码")
	}
	saltBytes := make([]byte, 6)
	_, _ = rand.Read(saltBytes)
	salt := hex.EncodeToString(saltBytes)
	sum := md5.Sum([]byte(cfg.Auth.Password + salt))
	token := hex.EncodeToString(sum[:])

	q := url.Values{}
	for k, vals := range extra {
		q[k] = vals
	}
	q.Set("u", cfg.Auth.Username)
	q.Set("t", token)
	q.Set("s", salt)
	q.Set("v", "1.16.1")
	q.Set("c", "dashbord-vdl")
	q.Set("f", "json")

	return fmt.Sprintf("%s/rest/%s?%s", base, strings.TrimLeft(endpoint, "/"), q.Encode()), nil
}

func (a *subsonicAdapter) coverURL(cfg store.SourceConfig, coverArtID string) string {
	if coverArtID == "" {
		return ""
	}
	u, err := a.buildURL(cfg, "getCoverArt", url.Values{"id": {coverArtID}, "size": {"300"}})
	if err != nil {
		return ""
	}
	return u
}

type subsonicSong struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	ArtistID    string `json:"artistId"`
	Album       string `json:"album"`
	CoverArt    string `json:"coverArt"`
	Duration    int64  `json:"duration"`
	ContentType string `json:"contentType"`
}

func (a *subsonicAdapter) toItem(cfg store.SourceConfig, s subsonicSong) store.MediaItem {
	return store.MediaItem{
		ID:         cfg.ID + ":" + s.ID,
		SourceID:   cfg.ID,
		SourceName: cfg.Name,
		Kind:       "music",
		Title:      s.Title,
		Artist:     s.Artist,
		ArtistID:   s.ArtistID,
		Album:      s.Album,
		Cover:      a.coverURL(cfg, s.CoverArt),
		Duration:   s.Duration,
		Playable:   true,
	}
}

func (a *subsonicAdapter) CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	u, err := a.buildURL(cfg, "ping", nil)
	if err != nil {
		return HealthResult{OK: false, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	var resp struct {
		SubsonicResponse struct {
			Status        string `json:"status"`
			ServerVersion string `json:"serverVersion"`
			Type          string `json:"type"`
			Error         *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"subsonic-response"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, u, nil, nil, &resp); err != nil {
		return HealthResult{OK: false, LatencyMS: time.Since(start).Milliseconds(), Message: "Subsonic ping 失败: " + err.Error()}
	}
	sr := resp.SubsonicResponse
	if sr.Status != "ok" {
		msg := "认证或服务异常"
		if sr.Error != nil && sr.Error.Message != "" {
			msg = sr.Error.Message
		}
		return HealthResult{OK: false, LatencyMS: time.Since(start).Milliseconds(), Message: msg}
	}
	return HealthResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   fmt.Sprintf("Subsonic 连接正常（%s %s）", sr.Type, sr.ServerVersion),
	}
}

func (a *subsonicAdapter) Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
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
	params := url.Values{
		"query":       {req.Query},
		"songCount":   {strconv.Itoa(limit)},
		"songOffset":  {strconv.Itoa(offset)},
		"artistCount": {strconv.Itoa(min(limit, 10))},
		"albumCount":  {"0"},
	}
	u, err := a.buildURL(cfg, "search3", params)
	if err != nil {
		return SearchPage{}, err
	}
	var resp struct {
		SubsonicResponse struct {
			Status        string `json:"status"`
			SearchResult3 struct {
				Song   []subsonicSong `json:"song"`
				Artist []struct {
					ID       string `json:"id"`
					Name     string `json:"name"`
					CoverArt string `json:"coverArt"`
				} `json:"artist"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, u, nil, nil, &resp); err != nil {
		return SearchPage{}, err
	}
	if resp.SubsonicResponse.Status != "ok" {
		return SearchPage{}, fmt.Errorf("Subsonic search3 返回异常")
	}
	if req.Kind == "artist" {
		items := make([]store.MediaItem, 0, len(resp.SubsonicResponse.SearchResult3.Artist))
		for _, ar := range resp.SubsonicResponse.SearchResult3.Artist {
			items = append(items, store.MediaItem{
				ID:         cfg.ID + ":artist:" + ar.ID,
				SourceID:   cfg.ID,
				SourceName: cfg.Name,
				Kind:       "artist",
				Title:      ar.Name,
				Artist:     ar.Name,
				ArtistID:   ar.ID,
				Cover:      a.coverURL(cfg, ar.CoverArt),
				Playable:   false,
			})
		}
		return SearchPage{Items: items, HasMore: false}, nil
	}
	songs := resp.SubsonicResponse.SearchResult3.Song
	items := make([]store.MediaItem, 0, len(songs))
	for _, s := range songs {
		items = append(items, a.toItem(cfg, s))
	}
	return SearchPage{Items: items, HasMore: len(songs) >= limit}, nil
}

func (a *subsonicAdapter) ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, _ string, limit int) ([]store.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	u, err := a.buildURL(cfg, "getTopSongs", url.Values{
		"artist": {artistQuery},
		"count":  {strconv.Itoa(limit)},
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		SubsonicResponse struct {
			Status   string `json:"status"`
			TopSongs struct {
				Song []subsonicSong `json:"song"`
			} `json:"topSongs"`
		} `json:"subsonic-response"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, u, nil, nil, &resp); err == nil && resp.SubsonicResponse.Status == "ok" && len(resp.SubsonicResponse.TopSongs.Song) > 0 {
		items := make([]store.MediaItem, 0, len(resp.SubsonicResponse.TopSongs.Song))
		for _, s := range resp.SubsonicResponse.TopSongs.Song {
			items = append(items, a.toItem(cfg, s))
		}
		return items, nil
	}
	sp, err := a.Search(ctx, cfg, rt, SearchRequest{Query: artistQuery, Kind: "music", Limit: limit})
	if err != nil {
		return nil, err
	}
	return sp.Items, nil
}

func (a *subsonicAdapter) RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error) {
	if seed.Artist != "" {
		items, err := a.ArtistTracks(ctx, cfg, rt, seed.Artist, "", seed.Limit)
		if err != nil {
			return nil, err
		}
		return filterExcluded(items, seed.ExcludeIDs), nil
	}
	limit := seed.Limit
	if limit <= 0 {
		limit = 20
	}
	u, err := a.buildURL(cfg, "getRandomSongs", url.Values{"size": {strconv.Itoa(limit)}})
	if err != nil {
		return nil, err
	}
	var resp struct {
		SubsonicResponse struct {
			Status      string `json:"status"`
			RandomSongs struct {
				Song []subsonicSong `json:"song"`
			} `json:"randomSongs"`
		} `json:"subsonic-response"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, u, nil, nil, &resp); err != nil {
		return nil, err
	}
	if resp.SubsonicResponse.Status != "ok" {
		return nil, fmt.Errorf("Subsonic getRandomSongs 失败")
	}
	items := make([]store.MediaItem, 0, len(resp.SubsonicResponse.RandomSongs.Song))
	for _, s := range resp.SubsonicResponse.RandomSongs.Song {
		items = append(items, a.toItem(cfg, s))
	}
	return filterExcluded(items, seed.ExcludeIDs), nil
}

func (a *subsonicAdapter) ResolveStream(_ context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, _ string) (*ResolvedStream, error) {
	_, rawID, ok := strings.Cut(item.ID, ":")
	if !ok || rawID == "" {
		return nil, fmt.Errorf("Subsonic 曲目 ID 无效")
	}
	u, err := a.buildURL(cfg, "stream", url.Values{"id": {rawID}})
	if err != nil {
		return nil, err
	}
	return &ResolvedStream{
		UpstreamURL: u,
		Headers:     map[string]string{"User-Agent": defaultUserAgent},
		Proxy:       rt.EffectiveProxy(cfg),
		MimeType:    "audio/mpeg",
		Duration:    item.Duration,
	}, nil
}

func (a *subsonicAdapter) FetchLyrics(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem) (string, error) {
	u, err := a.buildURL(cfg, "getLyrics", url.Values{
		"artist": {item.Artist},
		"title":  {item.Title},
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		SubsonicResponse struct {
			Status string `json:"status"`
			Lyrics struct {
				Value string `json:"value"`
			} `json:"lyrics"`
		} `json:"subsonic-response"`
	}
	if err := rt.DoJSON(ctx, cfg, http.MethodGet, u, nil, nil, &resp); err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.SubsonicResponse.Lyrics.Value), nil
}

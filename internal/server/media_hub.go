package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dashbord-video-dl/internal/sources"
	"dashbord-video-dl/internal/store"
	"dashbord-video-dl/internal/ytdlp"
)

const maxThumbBytes = 5 << 20

func (s *Server) registerMediaHubRoutes(mux *http.ServeMux) {
	// Sources CRUD & health check
	mux.HandleFunc("GET /api/sources", s.handleListSources)
	mux.HandleFunc("POST /api/sources", s.handleCreateSource)
	mux.HandleFunc("PUT /api/sources/{id}", s.handleUpdateSource)
	mux.HandleFunc("DELETE /api/sources/{id}", s.handleDeleteSource)
	mux.HandleFunc("POST /api/sources/{id}/reset", s.handleResetSource)
	mux.HandleFunc("POST /api/sources/reorder", s.handleReorderSources)
	mux.HandleFunc("POST /api/sources/{id}/test", s.handleTestSource)

	// Unified search & video feed
	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/feed", s.handleFeed)

	// Music radio, artist, lyrics & media stream/thumb proxy
	mux.HandleFunc("GET /api/music/radio", s.handleMusicRadio)
	mux.HandleFunc("GET /api/music/artist", s.handleMusicArtist)
	mux.HandleFunc("GET /api/music/lyrics", s.handleMusicLyrics)
	mux.HandleFunc("POST /api/media/resolve", s.handleMediaResolve)
	mux.HandleFunc("POST /api/media/collection", s.handleMediaCollection)
	mux.HandleFunc("POST /api/tasks/batch", s.handleBatchCreateTasks)
	mux.HandleFunc("GET /api/media/stream/{ticket}", s.handleMediaStream)
	mux.HandleFunc("HEAD /api/media/stream/{ticket}", s.handleMediaStream)
	mux.HandleFunc("GET /api/media/thumb", s.handleMediaThumb)

	// Favorites & collections (music + video) + history
	mux.HandleFunc("GET /api/music/library", s.handleGetMusicLibrary)
	mux.HandleFunc("POST /api/music/favorites/toggle", s.handleToggleFavorite)
	mux.HandleFunc("POST /api/music/playlists", s.handleCreatePlaylist)
	mux.HandleFunc("PUT /api/music/playlists/{id}", s.handleUpdatePlaylist)
	mux.HandleFunc("DELETE /api/music/playlists/{id}", s.handleDeletePlaylist)
	mux.HandleFunc("POST /api/music/playlists/{id}/items", s.handleAddPlaylistItem)
	mux.HandleFunc("POST /api/music/playlists/{id}/items/batch", s.handleBatchAddPlaylistItems)
	mux.HandleFunc("DELETE /api/music/playlists/{id}/items/{item_id}", s.handleRemovePlaylistItem)
	mux.HandleFunc("POST /api/music/history", s.handleRecordPlayHistory)
	mux.HandleFunc("DELETE /api/music/history", s.handleClearPlayHistory)
}

// ================================================================ Sources API

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sources": s.st.ListSources()})
}

func (s *Server) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	var in store.SourceConfig
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	created, err := s.st.CreateSource(in)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, store.ErrInvalidInput) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (s *Server) handleUpdateSource(w http.ResponseWriter, r *http.Request) {
	var in store.SourceConfig
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	updated, err := s.st.UpdateSource(r.PathValue("id"), in)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "数据源不存在"})
		return
	}
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	err := s.st.DeleteSource(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "数据源不存在"})
		return
	}
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleResetSource(w http.ResponseWriter, r *http.Request) {
	reset, err := s.st.ResetSource(r.PathValue("id"))
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, reset)
}

func (s *Server) handleReorderSources(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := decodeJSON(w, r, 16<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	list, err := s.st.ReorderSources(in.IDs)
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": list})
}

func (s *Server) handleTestSource(w http.ResponseWriter, r *http.Request) {
	res, err := s.reg.CheckHealth(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "数据源不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ================================================================ Search & Feed

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res := s.reg.Search(r.Context(), sources.SearchRequest{
		Query:  q.Get("q"),
		Kind:   q.Get("kind"),
		Source: q.Get("source"),
		Page:   page,
		Limit:  limit,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	refresh := q.Get("refresh") == "1" || q.Get("refresh") == "true"
	res := s.reg.Feed(r.Context(), sources.FeedRequest{
		Source:   q.Get("source"),
		Category: q.Get("category"),
		Page:     page,
		Limit:    limit,
		Refresh:  refresh,
	})
	writeJSON(w, http.StatusOK, res)
}

// ================================================================ Music & Stream Proxy

func (s *Server) handleMusicRadio(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	excl := map[string]bool{}
	if rawEx := strings.TrimSpace(q.Get("exclude_ids")); rawEx != "" {
		for _, id := range strings.Split(rawEx, ",") {
			if id = strings.TrimSpace(id); id != "" {
				excl[id] = true
			}
		}
	}
	items, errs := s.reg.Radio(r.Context(), sources.RadioSeed{
		Mode:       q.Get("mode"),
		SourceID:   q.Get("source"),
		Artist:     q.Get("artist"),
		ExcludeIDs: excl,
		Limit:      limit,
	})
	if items == nil {
		items = []store.MediaItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":         items,
		"source_errors": errs,
	})
}

func (s *Server) handleMusicArtist(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请提供歌手名称"})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, errs := s.reg.ArtistTracks(r.Context(), name, q.Get("artist_id"), q.Get("source"), limit)
	if items == nil {
		items = []store.MediaItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":         items,
		"source_errors": errs,
	})
}

func (s *Server) handleMusicLyrics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	item := store.MediaItem{
		ID:       q.Get("id"),
		SourceID: q.Get("source_id"),
		Title:    q.Get("title"),
		Artist:   q.Get("artist"),
	}
	lrc, srcName := s.reg.FetchLyrics(r.Context(), item)
	writeJSON(w, http.StatusOK, map[string]any{
		"lrc":         lrc,
		"source_name": srcName,
	})
}

func (s *Server) handleMediaResolve(w http.ResponseWriter, r *http.Request) {
	var in sources.ResolveRequest
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	res, err := s.reg.ResolveMedia(r.Context(), in)
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, store.ErrInvalidInput) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMediaCollection(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL      string `json:"url"`
		Explicit bool   `json:"explicit"`
	}
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	info, err := s.reg.FetchCollection(r.Context(), in.URL, in.Explicit)
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, store.ErrInvalidInput) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleBatchCreateTasks(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items     []store.MediaItem `json:"items"`
		Quality   string            `json:"quality"`
		Container string            `json:"container"`
		AudioOnly bool              `json:"audio_only"`
		EmbedSubs bool              `json:"embed_subs"`
		Subdir    string            `json:"subdir"`
		CookieKey string            `json:"cookie_key"`
	}
	if err := decodeJSON(w, r, 1<<20, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	if len(in.Items) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请至少选择一集"})
		return
	}
	if len(in.Items) > 200 {
		in.Items = in.Items[:200]
	}
	subdir := sanitizeSubdirName(in.Subdir)
	created := make([]store.Task, 0, len(in.Items))
	var errs []string
	for _, item := range in.Items {
		if strings.TrimSpace(item.WebURL) == "" {
			continue
		}
		req := ytdlp.CreateRequest{
			URL:       item.WebURL,
			Title:     item.Title,
			Uploader:  item.Artist,
			Duration:  item.Duration,
			Thumbnail: item.Cover,
			Extractor: item.SourceName,
			Quality:   in.Quality,
			Container: in.Container,
			AudioOnly: in.AudioOnly,
			EmbedSubs: in.EmbedSubs,
			Subdir:    subdir,
			CookieKey: in.CookieKey,
		}
		t, err := s.mgr.Enqueue(req)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", item.Title, err))
			continue
		}
		created = append(created, t)
	}
	if len(created) == 0 && len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": errs[0]})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":  created,
		"count":  len(created),
		"subdir": subdir,
		"errors": errs,
	})
}

func sanitizeSubdirName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", "..", "_")
	s := strings.TrimSpace(replacer.Replace(raw))
	runes := []rune(s)
	if len(runes) > 64 {
		s = strings.TrimSpace(string(runes[:64]))
	}
	return s
}

// handleMediaStream proxies an authorized StreamTicket with capped 8 MiB 206 chunks.
func (s *Server) handleMediaStream(w http.ResponseWriter, r *http.Request) {
	ticketID := r.PathValue("ticket")
	tk, ok := s.reg.Runtime().LookupTicket(ticketID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "流播放票据不存在或已过期"})
		return
	}

	reqRange := capClientRange(r.Header.Get("Range"), maxStreamChunk)
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, tk.UpstreamURL, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "上游地址无效"})
		return
	}
	for k, v := range tk.Headers {
		if v != "" {
			upReq.Header.Set(k, v)
		}
	}
	if reqRange != "" {
		upReq.Header.Set("Range", reqRange)
	}

	client := s.reg.Runtime().HTTPClientFor(store.SourceConfig{Proxy: tk.Proxy}, 45*time.Second)
	resp, err := client.Do(upReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "上游媒体流连接失败: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = tk.MimeType
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, max-age=300")
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		w.Header().Set("Content-Range", cr)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.ParseInt(cl, 10, 64); err == nil && n <= maxStreamChunk {
			w.Header().Set("Content-Length", cl)
		}
	}

	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxStreamChunk))
}

func capClientRange(hdr string, maxChunk int64) string {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return fmt.Sprintf("bytes=0-%d", maxChunk-1)
	}
	if !strings.HasPrefix(hdr, "bytes=") {
		return fmt.Sprintf("bytes=0-%d", maxChunk-1)
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if i := strings.IndexByte(spec, ','); i >= 0 {
		spec = strings.TrimSpace(spec[:i])
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 || parts[0] == "" {
		return hdr
	}
	start, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || start < 0 {
		return fmt.Sprintf("bytes=0-%d", maxChunk-1)
	}
	if strings.TrimSpace(parts[1]) == "" {
		return fmt.Sprintf("bytes=%d-%d", start, start+maxChunk-1)
	}
	end, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || end < start {
		return fmt.Sprintf("bytes=%d-%d", start, start+maxChunk-1)
	}
	if end-start+1 > maxChunk {
		end = start + maxChunk - 1
	}
	return fmt.Sprintf("bytes=%d-%d", start, end)
}

func (s *Server) handleMediaThumb(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("u"))
	if sources.IsBlockedThumbURL(rawURL) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不允许代理该图片地址"})
		return
	}
	u, _ := url.Parse(rawURL)
	hdrs := map[string]string{
		"Accept": "image/avif,image/webp,image/apng,image/*,*/*;q=0.8",
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "hdslb.com") || strings.Contains(host, "bilibili.com"):
		hdrs["Referer"] = "https://www.bilibili.com/"
	case strings.Contains(host, "126.net") || strings.Contains(host, "163.com"):
		hdrs["Referer"] = "https://music.163.com/"
	}

	resp, err := s.reg.Runtime().DoRequest(r.Context(), store.SourceConfig{}, http.MethodGet, rawURL, hdrs, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "图片加载失败"})
		return
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !strings.HasPrefix(ct, "image/") {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "上游返回的不是有效图片"})
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxThumbBytes))
}

// ================================================================ Music Library API

func (s *Server) handleGetMusicLibrary(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.st.GetMusicLibrary())
}

func (s *Server) handleToggleFavorite(w http.ResponseWriter, r *http.Request) {
	var item store.MediaItem
	if err := decodeJSON(w, r, 32<<10, &item); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	fav, lib, err := s.st.ToggleFavorite(item)
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorited": fav, "library": lib})
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string `json:"name"`
		Cover string `json:"cover"`
		Kind  string `json:"kind"`
	}
	if err := decodeJSON(w, r, 16<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	pl, err := s.st.CreatePlaylist(in.Name, in.Cover, in.Kind)
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string            `json:"name"`
		Cover string            `json:"cover"`
		Kind  string            `json:"kind"`
		Items []store.MediaItem `json:"items"`
	}
	if err := decodeJSON(w, r, 256<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	pl, err := s.st.UpdatePlaylist(r.PathValue("id"), in.Name, in.Cover, in.Items, in.Kind)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "合集不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	err := s.st.DeletePlaylist(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "合集不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddPlaylistItem(w http.ResponseWriter, r *http.Request) {
	var item store.MediaItem
	if err := decodeJSON(w, r, 32<<10, &item); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	pl, err := s.st.AddPlaylistItem(r.PathValue("id"), item)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "合集不存在"})
		return
	}
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleBatchAddPlaylistItems(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items []store.MediaItem `json:"items"`
	}
	if err := decodeJSON(w, r, 1<<20, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	pl, err := s.st.AddPlaylistItems(r.PathValue("id"), in.Items)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "合集不存在"})
		return
	}
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleRemovePlaylistItem(w http.ResponseWriter, r *http.Request) {
	pl, err := s.st.RemovePlaylistItem(r.PathValue("id"), r.PathValue("item_id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "歌单不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleRecordPlayHistory(w http.ResponseWriter, r *http.Request) {
	var item store.MediaItem
	if err := decodeJSON(w, r, 32<<10, &item); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	lib, err := s.st.RecordPlayHistory(item)
	if errors.Is(err, store.ErrInvalidInput) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, lib)
}

func (s *Server) handleClearPlayHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.st.ClearPlayHistory(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

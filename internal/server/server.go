package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dashbord-video-dl/internal/sources"
	"dashbord-video-dl/internal/store"
	"dashbord-video-dl/internal/ytdlp"
)

const (
	Version        = "0.2.0"
	maxStreamChunk = 8 << 20 // 8 MiB per 206 slice so Dashbord's 64 MiB non-attachment proxy cap is never exceeded
)

// Server wires HTTP endpoints for the Dashbord media hub & video downloader connector.
type Server struct {
	st      *store.Store
	mgr     *ytdlp.Manager
	reg     *sources.Registry
	uiFS    fs.FS
	token   string
	uiRev   string
	openDir func(string) error
	handler http.Handler
}

// Options configures a Server instance.
type Options struct {
	Store    *store.Store
	Mgr      *ytdlp.Manager
	Registry *sources.Registry
	UIFS     fs.FS
	Token    string
	UIRev    string
	OpenDir  func(string) error // optional override for tests
}

// New constructs the HTTP server handler.
func New(opts Options) *Server {
	rev := opts.UIRev
	if rev == "" {
		rev = Version
	}
	openFn := opts.OpenDir
	if openFn == nil {
		openFn = openLocalDir
	}
	reg := opts.Registry
	if reg == nil && opts.Store != nil {
		reg = sources.NewRegistry(opts.Store)
	}
	s := &Server{
		st:      opts.Store,
		mgr:     opts.Mgr,
		reg:     reg,
		uiFS:    opts.UIFS,
		token:   opts.Token,
		uiRev:   rev,
		openDir: openFn,
	}
	s.handler = s.buildHandler()
	return s
}

// Registry returns the media source registry (used in tests and extensions).
func (s *Server) Registry() *sources.Registry { return s.reg }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) Manifest() map[string]any {
	return map[string]any{
		"manifest_version": 1,
		"id":               "video-dl",
		"name":             "影音中心",
		"version":          Version,
		"description":      "Dashbord 影音中心：多平台视频推荐流、跨源音视频聚合搜索、随心听与 LRC 歌词音乐中心、自定义数据源管理及 yt-dlp 高清下载队列",
		"author":           "dashbord",
		"homepage":         "https://github.com/tp-life/dashbord-video-dl",
		"health_path":      "/healthz",
		"api_prefix":       "/api",
		"ui": map[string]any{
			"mode":      "esm",
			"base_path": "/dashbord-ui",
			"entry":     "index.js",
			"style":     "style.css",
			"icon":      "icon.svg",
			"revision":  s.uiRev,
		},
		"contributes": map[string]any{
			"page": map[string]any{
				"title": "影音中心",
				"icon":  "icon.svg",
				"sub":   "发现 · 搜索 · 音乐 · 下载队列",
			},
			"right_dock": map[string]any{
				"title":         "影音中心",
				"icon":          "icon.svg",
				"default_width": 360,
				"persistent":    true,
			},
			"widgets": []any{
				map[string]any{
					"id":           "recent",
					"title":        "视频下载",
					"description":  "快速粘贴链接并查看最近下载进度",
					"default_span": 4,
					"allow_side":   true,
				},
				map[string]any{
					"id":           "music",
					"title":        "迷你音乐",
					"description":  "随心听、当前播放曲目与快捷切歌控制",
					"default_span": 4,
					"allow_side":   true,
				},
			},
		},
		"permissions":      []string{"notify", "tasks", "activity"},
		"host_permissions": []string{},
		"install": map[string]any{
			"docs": "https://github.com/tp-life/dashbord-video-dl",
			"methods": []any{
				map[string]any{
					"kind":  "docker",
					"image": "ghcr.io/tp-life/dashbord-video-dl:" + Version,
					"ports": []string{"127.0.0.1:9095:9095"},
				},
			},
		},
	}
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// Connector discovery & health
	mux.HandleFunc("GET /.well-known/dashbord-connector.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.Manifest())
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": Version})
	})

	// API routes
	mux.HandleFunc("POST /api/probe", s.handleProbe)
	mux.HandleFunc("GET /api/tasks", s.handleListTasks)
	mux.HandleFunc("POST /api/tasks", s.handleCreateTask)
	mux.HandleFunc("POST /api/tasks/clear", s.handleClearTasks)
	mux.HandleFunc("GET /api/tasks/{id}", s.handleGetTask)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", s.handleCancelTask)
	mux.HandleFunc("POST /api/tasks/{id}/retry", s.handleRetryTask)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.handleDeleteTask)
	mux.HandleFunc("GET /api/tasks/{id}/download", s.handleDownloadFile)
	mux.HandleFunc("GET /api/tasks/{id}/stream", s.handleStreamFile)
	mux.HandleFunc("HEAD /api/tasks/{id}/stream", s.handleStreamFile)
	mux.HandleFunc("POST /api/tasks/{id}/open-dir", s.handleOpenTaskDir)
	mux.HandleFunc("POST /api/open-dir", s.handleOpenDownloadDir)

	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)

	mux.HandleFunc("GET /api/cookies", s.handleListCookies)
	mux.HandleFunc("POST /api/cookies", s.handleSaveCookie)
	mux.HandleFunc("DELETE /api/cookies/{key}", s.handleDeleteCookie)

	mux.HandleFunc("GET /api/tools", s.handleToolsStatus)
	mux.HandleFunc("POST /api/tools/update-ytdlp", s.handleUpdateYTDLP)

	s.registerMediaHubRoutes(mux)

	mux.HandleFunc("GET /api/events", s.handleEvents)

	if s.uiFS != nil {
		mux.Handle("GET /dashbord-ui/", http.StripPrefix("/dashbord-ui/", http.FileServerFS(s.uiFS)))
	}

	var h http.Handler = mux
	if s.token != "" {
		want := []byte("Bearer " + s.token)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
				return
			}
			mux.ServeHTTP(w, r)
		})
	}
	return h
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL       string `json:"url"`
		CookieKey string `json:"cookie_key"`
	}
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	res, err := ytdlp.Probe(r.Context(), s.st, in.URL, in.CookieKey)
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

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	tasks := s.st.ListTasks(status)
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var in ytdlp.CreateRequest
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	task, err := s.mgr.Enqueue(in)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, store.ErrInvalidInput) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.GetTask(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.mgr.Cancel(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.mgr.Retry(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	delFile := r.URL.Query().Get("delete_file") == "1" || r.URL.Query().Get("delete_file") == "true"
	err := s.mgr.Delete(r.PathValue("id"), delFile)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClearTasks(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Scope string `json:"scope"`
	}
	_ = decodeJSON(w, r, 4<<10, &in)
	n, err := s.st.ClearTasks(in.Scope)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": n})
}

func (s *Server) openTaskFile(w http.ResponseWriter, id string) (store.Task, *os.File, os.FileInfo, bool) {
	task, err := s.st.GetTaskRaw(id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return store.Task{}, nil, nil, false
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return store.Task{}, nil, nil, false
	}
	cfg := s.st.Settings()
	if task.FilePath == "" || !store.IsWithinDir(cfg.DownloadDir, task.FilePath) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "找不到可访问的媒体文件"})
		return store.Task{}, nil, nil, false
	}
	f, err := os.Open(task.FilePath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "本地文件已不存在或被移动"})
		return store.Task{}, nil, nil, false
	}
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		_ = f.Close()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "本地文件无效"})
		return store.Task{}, nil, nil, false
	}
	return task, f, st, true
}

// handleDownloadFile sends the completed file as an attachment (unlimited size through Dashbord proxy).
func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	task, f, st, ok := s.openTaskFile(w, r.PathValue("id"))
	if !ok {
		return
	}
	defer f.Close()

	name := task.FileName
	if name == "" {
		name = filepath.Base(task.FilePath)
	}
	mimeType := task.MimeType
	if mimeType == "" {
		mimeType, _ = store.DetectMediaType(name)
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Disposition", formatAttachmentHeader(name))
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

func (s *Server) handleOpenTaskDir(w http.ResponseWriter, r *http.Request) {
	task, err := s.st.GetTaskRaw(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	cfg := s.st.Settings()
	targetDir := ""
	if task.FilePath != "" && store.IsWithinDir(cfg.DownloadDir, task.FilePath) {
		cand := filepath.Dir(task.FilePath)
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			targetDir = cand
		}
	}
	if targetDir == "" && task.Subdir != "" {
		cand := filepath.Join(cfg.DownloadDir, task.Subdir)
		if store.IsWithinDir(cfg.DownloadDir, cand) {
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				targetDir = cand
			}
		}
	}
	if targetDir == "" {
		targetDir = cfg.DownloadDir
	}
	s.launchOpenDir(w, targetDir)
}

func (s *Server) handleOpenDownloadDir(w http.ResponseWriter, r *http.Request) {
	cfg := s.st.Settings()
	s.launchOpenDir(w, cfg.DownloadDir)
}

func (s *Server) launchOpenDir(w http.ResponseWriter, dir string) {
	cfg := s.st.Settings()
	if dir == "" || !store.IsWithinDir(cfg.DownloadDir, dir) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "目标目录不在下载目录范围内"})
		return
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "下载目录不存在"})
		return
	}
	if err := s.openDir(dir); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": dir})
}

// handleStreamFile serves video/audio for inline <video>/<audio> playback with capped 206 chunks
// so large files (>64 MiB) play smoothly through Dashbord's reverse proxy without hitting proxy caps.
func (s *Server) handleStreamFile(w http.ResponseWriter, r *http.Request) {
	task, f, st, ok := s.openTaskFile(w, r.PathValue("id"))
	if !ok {
		return
	}
	defer f.Close()

	size := st.Size()
	mimeType := task.MimeType
	if mimeType == "" {
		mimeType, _ = store.DetectMediaType(task.FilePath)
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, max-age=300")

	if size == 0 {
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	}

	rangeHdr := r.Header.Get("Range")
	if rangeHdr == "" && size <= maxStreamChunk {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, f)
		}
		return
	}

	var start, end int64
	if rangeHdr == "" {
		start = 0
		end = min(size-1, maxStreamChunk-1)
	} else {
		var err error
		start, end, err = parseSingleRange(rangeHdr, size)
		if err != nil {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end-start+1 > maxStreamChunk {
			end = start + maxStreamChunk - 1
		}
	}

	chunkLen := end - start + 1
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	w.Header().Set("Content-Length", strconv.FormatInt(chunkLen, 10))
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return
	}
	_, _ = io.CopyN(w, f, chunkLen)
}

func parseSingleRange(hdr string, size int64) (int64, int64, error) {
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, errors.New("unsupported unit")
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if i := strings.IndexByte(spec, ','); i >= 0 {
		spec = strings.TrimSpace(spec[:i])
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, errors.New("bad range")
	}
	if parts[0] == "" {
		// Suffix range: bytes=-N
		n, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, errors.New("bad suffix")
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, nil
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, errors.New("bad start")
	}
	if parts[1] == "" {
		return start, size - 1, nil
	}
	end, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || end < start {
		return 0, 0, errors.New("bad end")
	}
	if end >= size {
		end = size - 1
	}
	return start, end, nil
}

func formatAttachmentHeader(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			return r
		}
		return '_'
	}, name)
	if ascii == "" {
		ascii = "video"
	}
	escaped := url.PathEscape(name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, escaped)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.st.Settings())
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in store.Settings
	if err := decodeJSON(w, r, 64<<10, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	updated, err := s.st.UpdateSettings(in)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, store.ErrInvalidInput) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	s.mgr.Schedule()
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListCookies(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListCookies()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if list == nil {
		list = []store.CookieInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cookies": list})
}

func (s *Server) handleSaveCookie(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key     string `json:"key"`
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, 4<<20+4096, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误或内容过大"})
		return
	}
	info, err := s.st.SaveCookie(in.Key, in.Content)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, store.ErrInvalidInput) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDeleteCookie(w http.ResponseWriter, r *http.Request) {
	err := s.st.DeleteCookie(r.PathValue("key"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Cookie 配置不存在"})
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

func (s *Server) handleToolsStatus(w http.ResponseWriter, r *http.Request) {
	status := ytdlp.CheckTools(r.Context(), s.st.Settings())
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleUpdateYTDLP(w http.ResponseWriter, r *http.Request) {
	output, status, err := ytdlp.UpdateYTDLP(r.Context(), s.st.Settings())
	s.st.Broadcast("tools", status)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"output": output,
			"tools":  status,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"output": output,
		"tools":  status,
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.st.Subscribe()
	defer unsub()

	_, _ = fmt.Fprint(w, ": connected\n\n")
	fl.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			payload, err := json.Marshal(ev.Data)
			if err != nil {
				payload = []byte("{}")
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload)
			fl.Flush()
		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(dst)
}

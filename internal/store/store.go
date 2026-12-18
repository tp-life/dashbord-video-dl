package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrInvalidInput = errors.New("invalid input")
)

const (
	StatusQueued      = "queued"
	StatusDownloading = "downloading"
	StatusMerging     = "merging"
	StatusCompleted   = "completed"
	StatusFailed      = "failed"
	StatusCancelled   = "cancelled"
)

// Task represents one video/audio download job.
type Task struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Uploader  string `json:"uploader,omitempty"`
	Duration  int64  `json:"duration,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Extractor string `json:"extractor,omitempty"`

	Status          string  `json:"status"`
	Stage           string  `json:"stage,omitempty"`
	Progress        float64 `json:"progress"`
	Speed           string  `json:"speed,omitempty"`
	ETA             string  `json:"eta,omitempty"`
	DownloadedBytes int64   `json:"downloaded_bytes,omitempty"`
	TotalBytes      int64   `json:"total_bytes,omitempty"`

	// Requested options
	FormatID    string `json:"format_id,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Container   string `json:"container,omitempty"`
	AudioOnly   bool   `json:"audio_only,omitempty"`
	AudioFormat string `json:"audio_format,omitempty"`
	SubLangs    string `json:"sub_langs,omitempty"`
	EmbedSubs   bool   `json:"embed_subs,omitempty"`
	Subdir      string `json:"subdir,omitempty"`
	CookieKey   string `json:"cookie_key,omitempty"`

	// Result metadata
	FilePath   string `json:"file_path,omitempty"`
	FileName   string `json:"file_name,omitempty"`
	RelPath    string `json:"rel_path,omitempty"`
	FileSize   int64  `json:"file_size,omitempty"`
	MimeType   string `json:"mime_type,omitempty"`
	MediaKind  string `json:"media_kind,omitempty"` // video | audio | other
	FileExists bool   `json:"file_exists,omitempty"`

	Error   string   `json:"error,omitempty"`
	LogTail []string `json:"log_tail,omitempty"`

	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// Settings holds persistent downloader configuration.
type Settings struct {
	DownloadDir      string `json:"download_dir"`
	MaxConcurrent    int    `json:"max_concurrent"`
	DefaultQuality   string `json:"default_quality"`
	DefaultContainer string `json:"default_container"`
	AudioFormat      string `json:"audio_format"`
	FilenameTemplate string `json:"filename_template"`
	Proxy            string `json:"proxy"`
	EmbedSubs        bool   `json:"embed_subs"`
	WriteSubs        bool   `json:"write_subs"`
	SubLangs         string `json:"sub_langs"`
	EmbedThumbnail   bool   `json:"embed_thumbnail"`
	EmbedMetadata    bool   `json:"embed_metadata"`
	RateLimit        string `json:"rate_limit"`
	YTDLPPath        string `json:"ytdlp_path"`
	FFmpegPath       string `json:"ffmpeg_path"`
	StreamQuality    string `json:"stream_quality,omitempty"`
	CacheSubdir      string `json:"cache_subdir,omitempty"`
	AutoFallback     *bool  `json:"auto_fallback,omitempty"`
}

// CookieInfo describes a saved cookie file without exposing secrets.
type CookieInfo struct {
	Key       string    `json:"key"`
	Size      int64     `json:"size"`
	Entries   int       `json:"entries"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Event is pushed over SSE to connected Dashbord UI clients.
type Event struct {
	Type string
	Data any
}

// Store persists tasks, settings, and cookies under a single data directory.
type Store struct {
	dataDir            string
	defaultDownloadDir string
	tasksPath          string
	settingsPath       string
	sourcesPath        string
	musicPath          string
	cookiesDir         string

	mu       sync.RWMutex
	tasks    []*Task
	settings Settings
	sources  []SourceConfig
	music    MusicLibrary

	subMu sync.Mutex
	subs  map[chan Event]struct{}
}

var (
	cookieKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,63}$`)
	rateLimitRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[KMGkmg]?$`)
)

// DefaultSettings returns sane defaults for a fresh installation.
func DefaultSettings(downloadDir string) Settings {
	autoFallback := true
	return Settings{
		DownloadDir:      downloadDir,
		MaxConcurrent:    2,
		DefaultQuality:   "1080p",
		DefaultContainer: "mp4",
		AudioFormat:      "m4a",
		FilenameTemplate: "%(title).120B [%(id)s].%(ext)s",
		SubLangs:         "zh-Hans,zh-CN,zh,en",
		EmbedThumbnail:   true,
		EmbedMetadata:    true,
		StreamQuality:    "720p",
		CacheSubdir:      "_cache",
		AutoFallback:     &autoFallback,
	}
}

// Open initializes the store directory and loads existing tasks/settings.
func Open(dataDir, defaultDownloadDir string) (*Store, error) {
	if dataDir == "" {
		return nil, fmt.Errorf("%w: dataDir required", ErrInvalidInput)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	cookiesDir := filepath.Join(dataDir, "cookies")
	if err := os.MkdirAll(cookiesDir, 0o700); err != nil {
		return nil, err
	}
	if defaultDownloadDir != "" {
		if err := os.MkdirAll(defaultDownloadDir, 0o755); err != nil {
			return nil, err
		}
	}

	s := &Store{
		dataDir:            dataDir,
		defaultDownloadDir: defaultDownloadDir,
		tasksPath:          filepath.Join(dataDir, "tasks.json"),
		settingsPath:       filepath.Join(dataDir, "settings.json"),
		sourcesPath:        filepath.Join(dataDir, "sources.json"),
		musicPath:          filepath.Join(dataDir, "music.json"),
		cookiesDir:         cookiesDir,
		settings:           DefaultSettings(defaultDownloadDir),
		music:              defaultMusicLibrary(),
		subs:               map[chan Event]struct{}{},
	}

	if err := s.loadSettings(); err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	if err := s.loadTasks(); err != nil {
		return nil, fmt.Errorf("load tasks: %w", err)
	}
	if err := s.loadSources(); err != nil {
		return nil, fmt.Errorf("load sources: %w", err)
	}
	if err := s.loadMusic(); err != nil {
		return nil, fmt.Errorf("load music: %w", err)
	}
	return s, nil
}

func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) loadSettings() error {
	b, err := os.ReadFile(s.settingsPath)
	if errors.Is(err, os.ErrNotExist) {
		return s.saveSettingsLocked()
	}
	if err != nil {
		return err
	}
	cfg := DefaultSettings(s.defaultDownloadDir)
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	s.settings = normalizeSettings(cfg, s.defaultDownloadDir)
	return nil
}

func (s *Store) saveSettingsLocked() error {
	b, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.settingsPath, b, 0o600)
}

func normalizeSettings(in Settings, fallbackDir string) Settings {
	in.DownloadDir = strings.TrimSpace(in.DownloadDir)
	if in.DownloadDir == "" {
		in.DownloadDir = fallbackDir
	}
	if strings.HasPrefix(in.DownloadDir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			in.DownloadDir = filepath.Join(home, in.DownloadDir[2:])
		}
	}
	in.DownloadDir = filepath.Clean(in.DownloadDir)

	if in.MaxConcurrent < 1 {
		in.MaxConcurrent = 1
	}
	if in.MaxConcurrent > 6 {
		in.MaxConcurrent = 6
	}
	switch in.DefaultQuality {
	case "best", "2160p", "1080p", "720p", "480p", "audio":
	default:
		in.DefaultQuality = "1080p"
	}
	switch in.DefaultContainer {
	case "mp4", "mkv", "webm", "auto":
	default:
		in.DefaultContainer = "mp4"
	}
	switch in.AudioFormat {
	case "m4a", "mp3", "opus", "flac", "wav":
	default:
		in.AudioFormat = "m4a"
	}
	in.FilenameTemplate = strings.TrimSpace(in.FilenameTemplate)
	if in.FilenameTemplate == "" {
		in.FilenameTemplate = "%(title).120B [%(id)s].%(ext)s"
	}
	in.Proxy = strings.TrimSpace(in.Proxy)
	in.SubLangs = strings.TrimSpace(in.SubLangs)
	in.RateLimit = strings.TrimSpace(in.RateLimit)
	if in.RateLimit != "" && !rateLimitRe.MatchString(in.RateLimit) {
		in.RateLimit = ""
	}
	in.YTDLPPath = strings.TrimSpace(in.YTDLPPath)
	in.FFmpegPath = strings.TrimSpace(in.FFmpegPath)
	switch strings.TrimSpace(in.StreamQuality) {
	case "best", "1080p", "720p", "480p":
		in.StreamQuality = strings.TrimSpace(in.StreamQuality)
	default:
		in.StreamQuality = "720p"
	}
	in.CacheSubdir = strings.TrimSpace(in.CacheSubdir)
	if in.CacheSubdir == "" {
		in.CacheSubdir = "_cache"
	} else if cleaned, err := CleanSubdir(in.CacheSubdir); err == nil {
		in.CacheSubdir = cleaned
	} else {
		in.CacheSubdir = "_cache"
	}
	if in.AutoFallback == nil {
		v := true
		in.AutoFallback = &v
	}
	return in
}

func (s *Store) loadTasks() error {
	b, err := os.ReadFile(s.tasksPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []*Task
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	changed := false
	now := time.Now().UTC()
	for _, t := range list {
		if t.Status == StatusDownloading || t.Status == StatusMerging {
			t.Status = StatusFailed
			t.Stage = ""
			t.Speed = ""
			t.ETA = ""
			t.Error = "服务重启导致下载中断，点击重试可继续（支持断点续传）"
			t.UpdatedAt = now
			changed = true
		}
	}
	s.tasks = list
	if changed {
		return s.saveTasksLocked()
	}
	return nil
}

func (s *Store) saveTasksLocked() error {
	b, err := json.MarshalIndent(s.tasks, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.tasksPath, b, 0o600)
}

// Subscribe registers an SSE subscriber.
func (s *Store) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 32)
	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	s.subMu.Unlock()
	return ch, func() {
		s.subMu.Lock()
		delete(s.subs, ch)
		s.subMu.Unlock()
	}
}

// Broadcast notifies all SSE subscribers without blocking.
func (s *Store) Broadcast(evType string, data any) {
	ev := Event{Type: evType, Data: data}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Settings returns a copy of the current settings.
func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// UpdateSettings validates, saves, and broadcasts updated settings.
func (s *Store) UpdateSettings(in Settings) (Settings, error) {
	in = normalizeSettings(in, s.defaultDownloadDir)
	if in.Proxy != "" {
		u, err := url.Parse(in.Proxy)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
			return Settings{}, fmt.Errorf("%w: 代理地址格式无效（支持 http/https/socks5）", ErrInvalidInput)
		}
	}
	if err := os.MkdirAll(in.DownloadDir, 0o755); err != nil {
		return Settings{}, fmt.Errorf("无法创建下载目录 %q: %w", in.DownloadDir, err)
	}
	s.mu.Lock()
	s.settings = in
	err := s.saveSettingsLocked()
	s.mu.Unlock()
	if err != nil {
		return Settings{}, err
	}
	s.Broadcast("settings", in)
	return in, nil
}

// CleanSubdir validates an optional relative subdirectory inside download_dir.
func CleanSubdir(sub string) (string, error) {
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return "", nil
	}
	if strings.ContainsRune(sub, '\x00') || filepath.IsAbs(sub) || strings.HasPrefix(sub, "/") || strings.HasPrefix(sub, "\\") {
		return "", fmt.Errorf("%w: 子目录必须是相对路径", ErrInvalidInput)
	}
	cleaned := filepath.Clean(sub)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: 子目录不允许越级路径", ErrInvalidInput)
	}
	return cleaned, nil
}

// IsWithinDir checks that target is inside root (after resolving symlinks where possible).
func IsWithinDir(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	if r, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = r
	}
	if t, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = t
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func cloneTask(t *Task, checkDisk bool) Task {
	cp := *t
	if len(t.LogTail) > 0 {
		cp.LogTail = append([]string(nil), t.LogTail...)
	}
	if t.CompletedAt != nil {
		ts := *t.CompletedAt
		cp.CompletedAt = &ts
	}
	if checkDisk && cp.FilePath != "" {
		if st, err := os.Stat(cp.FilePath); err == nil && !st.IsDir() {
			cp.FileExists = true
			if cp.FileSize == 0 {
				cp.FileSize = st.Size()
			}
		} else {
			cp.FileExists = false
		}
	}
	// Never leak raw server filesystem path if unnecessary; keep FileName & RelPath for UI.
	cp.FilePath = ""
	return cp
}

// ListTasks returns tasks ordered newest-first.
func (s *Store) ListTasks(statusFilter string) []Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		if statusFilter != "" && !matchesFilter(t.Status, statusFilter) {
			continue
		}
		out = append(out, cloneTask(t, t.Status == StatusCompleted))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func matchesFilter(status, filter string) bool {
	switch filter {
	case "active":
		return status == StatusQueued || status == StatusDownloading || status == StatusMerging
	case "done":
		return status == StatusCompleted
	case "failed":
		return status == StatusFailed || status == StatusCancelled
	default:
		return status == filter
	}
}

// GetTask returns a single sanitized task for API responses.
func (s *Store) GetTask(id string) (Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tasks {
		if t.ID == id {
			return cloneTask(t, t.Status == StatusCompleted), nil
		}
	}
	return Task{}, ErrNotFound
}

// GetTaskRaw returns the internal task including FilePath (server-side only).
func (s *Store) GetTaskRaw(id string) (Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tasks {
		if t.ID == id {
			cp := *t
			if len(t.LogTail) > 0 {
				cp.LogTail = append([]string(nil), t.LogTail...)
			}
			return cp, nil
		}
	}
	return Task{}, ErrNotFound
}

// CreateTask adds a new task to the store and broadcasts an update.
func (s *Store) CreateTask(t Task) (Task, error) {
	now := time.Now().UTC()
	if t.ID == "" {
		t.ID = NewID()
	}
	if t.Status == "" {
		t.Status = StatusQueued
	}
	if t.Title == "" {
		t.Title = t.URL
	}
	t.CreatedAt = now
	t.UpdatedAt = now
	cp := t

	s.mu.Lock()
	s.tasks = append(s.tasks, &cp)
	err := s.saveTasksLocked()
	s.mu.Unlock()
	if err != nil {
		return Task{}, err
	}
	pub := cloneTask(&cp, false)
	s.Broadcast("tasks", map[string]any{"action": "created", "task": pub})
	return pub, nil
}

// MutateTask updates a task in place. When persist is true it flushes to disk and emits a
// "tasks" event; when persist is false (high-frequency progress ticks) it emits "progress".
func (s *Store) MutateTask(id string, persist bool, fn func(*Task)) (Task, error) {
	s.mu.Lock()
	var target *Task
	for _, t := range s.tasks {
		if t.ID == id {
			target = t
			break
		}
	}
	if target == nil {
		s.mu.Unlock()
		return Task{}, ErrNotFound
	}
	fn(target)
	target.UpdatedAt = time.Now().UTC()
	var err error
	if persist {
		err = s.saveTasksLocked()
	}
	pub := cloneTask(target, target.Status == StatusCompleted)
	s.mu.Unlock()
	if err != nil {
		return Task{}, err
	}
	if persist {
		s.Broadcast("tasks", map[string]any{"action": "updated", "task": pub})
	} else {
		s.Broadcast("progress", pub)
	}
	return pub, nil
}

// DeleteTask removes a task and optionally deletes its downloaded file if safely inside DownloadDir.
func (s *Store) DeleteTask(id string, deleteFile bool) error {
	s.mu.Lock()
	idx := -1
	var filePath string
	dlDir := s.settings.DownloadDir
	for i, t := range s.tasks {
		if t.ID == id {
			idx = i
			filePath = t.FilePath
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.tasks = append(s.tasks[:idx], s.tasks[idx+1:]...)
	err := s.saveTasksLocked()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if deleteFile && filePath != "" && IsWithinDir(dlDir, filePath) {
		_ = os.Remove(filePath)
	}
	s.Broadcast("tasks", map[string]any{"action": "deleted", "id": id})
	return nil
}

// ClearTasks removes finished/failed/cancelled tasks (never touches active tasks).
func (s *Store) ClearTasks(scope string) (int, error) {
	s.mu.Lock()
	kept := s.tasks[:0]
	removed := 0
	for _, t := range s.tasks {
		drop := false
		switch scope {
		case "failed":
			drop = t.Status == StatusFailed || t.Status == StatusCancelled
		case "completed":
			drop = t.Status == StatusCompleted
		default:
			drop = t.Status == StatusCompleted || t.Status == StatusFailed || t.Status == StatusCancelled
		}
		if drop {
			removed++
		} else {
			kept = append(kept, t)
		}
	}
	s.tasks = kept
	err := s.saveTasksLocked()
	s.mu.Unlock()
	if err != nil {
		return 0, err
	}
	if removed > 0 {
		s.Broadcast("tasks", map[string]any{"action": "cleared", "count": removed})
	}
	return removed, nil
}

// QueuedTaskIDs returns all queued task IDs in FIFO order (oldest first).
func (s *Store) QueuedTaskIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var queued []*Task
	for _, t := range s.tasks {
		if t.Status == StatusQueued {
			queued = append(queued, t)
		}
	}
	sort.Slice(queued, func(i, j int) bool {
		return queued[i].CreatedAt.Before(queued[j].CreatedAt)
	})
	ids := make([]string, len(queued))
	for i, t := range queued {
		ids[i] = t.ID
	}
	return ids
}

// DetectMediaType determines MIME type and media kind ("video", "audio", "other") from filename.
func DetectMediaType(path string) (mimeType, kind string) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".mp4", ".m4v":
		return "video/mp4", "video"
	case ".webm":
		return "video/webm", "video"
	case ".mkv":
		return "video/x-matroska", "video"
	case ".mov":
		return "video/quicktime", "video"
	case ".m4a":
		return "audio/mp4", "audio"
	case ".mp3":
		return "audio/mpeg", "audio"
	case ".opus":
		return "audio/opus", "audio"
	case ".ogg":
		return "audio/ogg", "audio"
	case ".flac":
		return "audio/flac", "audio"
	case ".wav":
		return "audio/wav", "audio"
	}
	mt := mime.TypeByExtension(ext)
	if mt == "" {
		return "application/octet-stream", "other"
	}
	if strings.HasPrefix(mt, "video/") {
		return mt, "video"
	}
	if strings.HasPrefix(mt, "audio/") {
		return mt, "audio"
	}
	return mt, "other"
}

// ValidateCookieKey checks a cookie profile key (e.g. "default", "bilibili.com", "youtube.com").
func ValidateCookieKey(key string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.TrimPrefix(k, "www.")
	if !cookieKeyRe.MatchString(k) || strings.Contains(k, "..") {
		return "", fmt.Errorf("%w: Cookie 名称只能包含小写字母、数字、点或短横线（如 default、bilibili.com）", ErrInvalidInput)
	}
	return k, nil
}

// SaveCookie stores a Netscape cookies.txt file with 0600 permissions.
func (s *Store) SaveCookie(key, content string) (CookieInfo, error) {
	k, err := ValidateCookieKey(key)
	if err != nil {
		return CookieInfo{}, err
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if strings.TrimSpace(content) == "" {
		return CookieInfo{}, fmt.Errorf("%w: Cookie 内容不能为空", ErrInvalidInput)
	}
	if len(content) > 4<<20 {
		return CookieInfo{}, fmt.Errorf("%w: Cookie 文件超过 4 MiB 上限", ErrInvalidInput)
	}
	path := filepath.Join(s.cookiesDir, k+".txt")
	if err := writeAtomic(path, []byte(content), 0o600); err != nil {
		return CookieInfo{}, err
	}
	info, err := s.cookieInfo(k, path)
	if err != nil {
		return CookieInfo{}, err
	}
	s.Broadcast("cookies", map[string]any{"action": "saved", "key": k})
	return info, nil
}

// DeleteCookie deletes a saved cookie file.
func (s *Store) DeleteCookie(key string) error {
	k, err := ValidateCookieKey(key)
	if err != nil {
		return err
	}
	path := filepath.Join(s.cookiesDir, k+".txt")
	if err := os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	s.Broadcast("cookies", map[string]any{"action": "deleted", "key": k})
	return nil
}

// ListCookies returns metadata for all saved cookie profiles.
func (s *Store) ListCookies() ([]CookieInfo, error) {
	entries, err := os.ReadDir(s.cookiesDir)
	if err != nil {
		return nil, err
	}
	var out []CookieInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		key := strings.TrimSuffix(e.Name(), ".txt")
		info, err := s.cookieInfo(key, filepath.Join(s.cookiesDir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *Store) cookieInfo(key, path string) (CookieInfo, error) {
	st, err := os.Stat(path)
	if err != nil {
		return CookieInfo{}, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return CookieInfo{}, err
	}
	entries := 0
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.Count(line, "\t") >= 6 {
			entries++
		}
	}
	return CookieInfo{
		Key:       key,
		Size:      st.Size(),
		Entries:   entries,
		UpdatedAt: st.ModTime().UTC(),
	}, nil
}

// ResolveCookiePath picks the best cookie file for a target URL and optional explicit key.
// explicit == "none" disables cookies.
func (s *Store) ResolveCookiePath(rawURL, explicit string) (string, string) {
	explicit = strings.ToLower(strings.TrimSpace(explicit))
	if explicit == "none" {
		return "", ""
	}
	if explicit != "" {
		if k, err := ValidateCookieKey(explicit); err == nil {
			p := filepath.Join(s.cookiesDir, k+".txt")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, k
			}
		}
		return "", ""
	}
	u, err := url.Parse(rawURL)
	if err == nil && u.Hostname() != "" {
		host := strings.ToLower(u.Hostname())
		// Try full host and parent domains (e.g. www.bilibili.com -> bilibili.com)
		parts := strings.Split(host, ".")
		for i := 0; i <= len(parts)-2; i++ {
			cand := strings.Join(parts[i:], ".")
			p := filepath.Join(s.cookiesDir, cand+".txt")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, cand
			}
		}
	}
	p := filepath.Join(s.cookiesDir, "default.txt")
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p, "default"
	}
	return "", ""
}

package ytdlp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dashbord-video-dl/internal/store"
)

// CreateRequest defines parameters for queuing a new download task.
type CreateRequest struct {
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Uploader    string `json:"uploader,omitempty"`
	Duration    int64  `json:"duration,omitempty"`
	Thumbnail   string `json:"thumbnail,omitempty"`
	Extractor   string `json:"extractor,omitempty"`
	FormatID    string `json:"format_id,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Container   string `json:"container,omitempty"`
	AudioOnly   bool   `json:"audio_only,omitempty"`
	AudioFormat string `json:"audio_format,omitempty"`
	SubLangs    string `json:"sub_langs,omitempty"`
	EmbedSubs   bool   `json:"embed_subs,omitempty"`
	Subdir      string `json:"subdir,omitempty"`
	CookieKey   string `json:"cookie_key,omitempty"`
}

// Manager schedules queued downloads respecting configured concurrency.
type Manager struct {
	st *store.Store

	mu      sync.Mutex
	running map[string]context.CancelFunc
	closed  bool
	wg      sync.WaitGroup
}

// NewManager creates a download queue manager.
func NewManager(st *store.Store) *Manager {
	return &Manager{
		st:      st,
		running: map[string]context.CancelFunc{},
	}
}

// Start resumes any queued tasks left from before a restart.
func (m *Manager) Start() {
	m.Schedule()
}

// Shutdown cancels all running downloads and waits for worker goroutines to exit.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	cancels := make([]context.CancelFunc, 0, len(m.running))
	for _, fn := range m.running {
		cancels = append(cancels, fn)
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	m.wg.Wait()
}

// Enqueue validates a download request, saves the task, and kicks the scheduler.
func (m *Manager) Enqueue(req CreateRequest) (store.Task, error) {
	u, err := ValidateURL(req.URL)
	if err != nil {
		return store.Task{}, err
	}
	subdir, err := store.CleanSubdir(req.Subdir)
	if err != nil {
		return store.Task{}, err
	}
	cfg := m.st.Settings()
	quality := strings.TrimSpace(req.Quality)
	if quality == "" {
		quality = cfg.DefaultQuality
	}
	container := strings.TrimSpace(req.Container)
	if container == "" {
		container = cfg.DefaultContainer
	}
	audioFmt := strings.TrimSpace(req.AudioFormat)
	if audioFmt == "" {
		audioFmt = cfg.AudioFormat
	}

	task, err := m.st.CreateTask(store.Task{
		URL:         u,
		Title:       strings.TrimSpace(req.Title),
		Uploader:    strings.TrimSpace(req.Uploader),
		Duration:    req.Duration,
		Thumbnail:   strings.TrimSpace(req.Thumbnail),
		Extractor:   strings.TrimSpace(req.Extractor),
		Status:      store.StatusQueued,
		Stage:       "排队中",
		FormatID:    strings.TrimSpace(req.FormatID),
		Quality:     quality,
		Container:   container,
		AudioOnly:   req.AudioOnly || quality == "audio",
		AudioFormat: audioFmt,
		SubLangs:    strings.TrimSpace(req.SubLangs),
		EmbedSubs:   req.EmbedSubs,
		Subdir:      subdir,
		CookieKey:   strings.TrimSpace(req.CookieKey),
	})
	if err != nil {
		return store.Task{}, err
	}
	m.Schedule()
	return task, nil
}

// Cancel stops a running download or removes a queued task from the queue.
func (m *Manager) Cancel(id string) (store.Task, error) {
	m.mu.Lock()
	cancel, isRunning := m.running[id]
	m.mu.Unlock()

	if isRunning {
		cancel()
	}
	return m.st.MutateTask(id, true, func(t *store.Task) {
		if t.Status == store.StatusCompleted {
			return
		}
		t.Status = store.StatusCancelled
		t.Stage = "已取消"
		t.Speed = ""
		t.ETA = ""
		t.Error = ""
	})
}

// Retry puts a failed or cancelled task back into the queue.
func (m *Manager) Retry(id string) (store.Task, error) {
	t, err := m.st.GetTaskRaw(id)
	if err != nil {
		return store.Task{}, err
	}
	if t.Status == store.StatusDownloading || t.Status == store.StatusMerging || t.Status == store.StatusQueued {
		return m.st.GetTask(id)
	}
	updated, err := m.st.MutateTask(id, true, func(tk *store.Task) {
		tk.Status = store.StatusQueued
		tk.Stage = "排队中"
		tk.Progress = 0
		tk.Speed = ""
		tk.ETA = ""
		tk.Error = ""
		tk.LogTail = nil
	})
	if err != nil {
		return store.Task{}, err
	}
	m.Schedule()
	return updated, nil
}

// Delete cancels a running task (if any) and deletes its store record (and optionally disk file).
func (m *Manager) Delete(id string, deleteFile bool) error {
	m.mu.Lock()
	if cancel, ok := m.running[id]; ok {
		cancel()
	}
	m.mu.Unlock()
	return m.st.DeleteTask(id, deleteFile)
}

// Schedule starts queued tasks up to settings.MaxConcurrent.
func (m *Manager) Schedule() {
	cfg := m.st.Settings()
	limit := cfg.MaxConcurrent
	if limit < 1 {
		limit = 1
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	queued := m.st.QueuedTaskIDs()
	for _, id := range queued {
		if len(m.running) >= limit {
			break
		}
		if _, busy := m.running[id]; busy {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		m.running[id] = cancel
		m.wg.Add(1)
		go m.runTask(ctx, id)
	}
	m.mu.Unlock()
}

func (m *Manager) runTask(ctx context.Context, id string) {
	defer func() {
		m.mu.Lock()
		delete(m.running, id)
		m.mu.Unlock()
		m.wg.Done()
		m.Schedule()
	}()

	task, err := m.st.GetTaskRaw(id)
	if err != nil {
		return
	}
	cfg := m.st.Settings()
	ytPath := ResolveBinary(cfg.YTDLPPath, "yt-dlp")
	if ytPath == "" {
		_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
			t.Status = store.StatusFailed
			t.Stage = ""
			t.Error = "未找到 yt-dlp 可执行文件，请先安装或在设置中配置路径"
		})
		return
	}
	ffPath := ResolveBinary(cfg.FFmpegPath, "ffmpeg")

	outDir := cfg.DownloadDir
	if task.Subdir != "" {
		outDir = filepath.Join(cfg.DownloadDir, task.Subdir)
	}
	if !store.IsWithinDir(cfg.DownloadDir, outDir) {
		_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
			t.Status = store.StatusFailed
			t.Stage = ""
			t.Error = "目标下载目录越界"
		})
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
			t.Status = store.StatusFailed
			t.Stage = ""
			t.Error = fmt.Sprintf("创建下载目录失败: %v", err)
		})
		return
	}

	cookiePath, _ := m.st.ResolveCookiePath(task.URL, task.CookieKey)
	args := BuildDownloadArgs(task, cfg, outDir, cookiePath, ffPath)

	_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
		t.Status = store.StatusDownloading
		t.Stage = "准备下载"
		t.Progress = 0
		t.Error = ""
		t.LogTail = nil
	})

	var (
		finalPath  string
		logTail    []string
		lastEmit   time.Time
		lastErrMsg string
	)
	pushLog := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		if strings.HasPrefix(line, "ERROR:") {
			lastErrMsg = strings.TrimSpace(strings.TrimPrefix(line, "ERROR:"))
		}
		logTail = append(logTail, line)
		if len(logTail) > 25 {
			logTail = logTail[len(logTail)-25:]
		}
	}

	runErr := runCommandWithLines(ctx, ytPath, args, func(line string) {
		if meta, ok := ParseMetaLine(line); ok {
			_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
				if meta.Title != "" && (t.Title == "" || t.Title == t.URL) {
					t.Title = meta.Title
				}
				if meta.Uploader != "" && t.Uploader == "" {
					t.Uploader = meta.Uploader
				}
				if meta.Duration > 0 && t.Duration == 0 {
					t.Duration = meta.Duration
				}
				if meta.Extractor != "" && t.Extractor == "" {
					t.Extractor = meta.Extractor
				}
				if meta.Thumbnail != "" && t.Thumbnail == "" {
					t.Thumbnail = meta.Thumbnail
				}
			})
			return
		}
		if strings.HasPrefix(line, "VDL_FILE|") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "VDL_FILE|"))
			if p != "" {
				finalPath = p
			}
			return
		}
		if prog, ok := ParseProgressLine(line); ok {
			now := time.Now()
			if prog.Status == "finished" {
				_, _ = m.st.MutateTask(id, false, func(t *store.Task) {
					t.Progress = 100
					if prog.DownloadedBytes > 0 {
						t.DownloadedBytes = prog.DownloadedBytes
					}
					if prog.TotalBytes > 0 {
						t.TotalBytes = prog.TotalBytes
					}
					t.Speed = ""
					t.ETA = ""
					t.Stage = "下载完成，正在处理"
				})
				lastEmit = now
				return
			}
			if now.Sub(lastEmit) < 200*time.Millisecond && prog.Percent < 100 {
				return
			}
			lastEmit = now
			_, _ = m.st.MutateTask(id, false, func(t *store.Task) {
				t.Status = store.StatusDownloading
				t.Stage = "下载中"
				t.Progress = prog.Percent
				if prog.DownloadedBytes > 0 {
					t.DownloadedBytes = prog.DownloadedBytes
				}
				if prog.TotalBytes > 0 {
					t.TotalBytes = prog.TotalBytes
				}
				t.Speed = prog.Speed
				t.ETA = prog.ETA
			})
			return
		}

		pushLog(line)
		if strings.HasPrefix(line, "[Merger]") || strings.HasPrefix(line, "[ExtractAudio]") || strings.HasPrefix(line, "[EmbedSubtitle]") || strings.HasPrefix(line, "[VideoConvertor]") || strings.HasPrefix(line, "[Fixup") {
			_, _ = m.st.MutateTask(id, false, func(t *store.Task) {
				t.Status = store.StatusMerging
				t.Stage = "正在合并/转码"
				t.Speed = ""
				t.ETA = ""
			})
		}
	})

	if ctx.Err() != nil {
		// Cancelled by user or shutdown.
		if errors.Is(ctx.Err(), context.Canceled) {
			cur, err := m.st.GetTaskRaw(id)
			if err == nil && cur.Status != store.StatusCancelled {
				_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
					t.Status = store.StatusCancelled
					t.Stage = "已取消"
					t.Speed = ""
					t.ETA = ""
					t.LogTail = append([]string(nil), logTail...)
				})
			}
		}
		return
	}

	if runErr != nil {
		errMsg := lastErrMsg
		if errMsg == "" {
			errMsg = runErr.Error()
		}
		_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
			t.Status = store.StatusFailed
			t.Stage = ""
			t.Speed = ""
			t.ETA = ""
			t.Error = errMsg
			t.LogTail = append([]string(nil), logTail...)
		})
		return
	}

	var fileSize int64
	var fileName, relPath, mimeType, mediaKind string
	if finalPath != "" {
		if !filepath.IsAbs(finalPath) {
			finalPath = filepath.Join(outDir, finalPath)
		}
		if store.IsWithinDir(cfg.DownloadDir, finalPath) {
			if stInfo, err := os.Stat(finalPath); err == nil && !stInfo.IsDir() {
				fileSize = stInfo.Size()
				fileName = filepath.Base(finalPath)
				if rel, err := filepath.Rel(cfg.DownloadDir, finalPath); err == nil {
					relPath = filepath.ToSlash(rel)
				}
				mimeType, mediaKind = store.DetectMediaType(finalPath)
			}
		} else {
			finalPath = ""
		}
	}

	now := time.Now().UTC()
	_, _ = m.st.MutateTask(id, true, func(t *store.Task) {
		t.Status = store.StatusCompleted
		t.Stage = "已完成"
		t.Progress = 100
		t.Speed = ""
		t.ETA = ""
		t.Error = ""
		t.FilePath = finalPath
		t.FileName = fileName
		t.RelPath = relPath
		t.FileSize = fileSize
		t.MimeType = mimeType
		t.MediaKind = mediaKind
		t.CompletedAt = &now
		t.LogTail = append([]string(nil), logTail...)
	})
}

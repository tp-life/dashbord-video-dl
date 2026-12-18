package sources

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"dashbord-video-dl/internal/store"
)

type localAdapter struct{}

func (a *localAdapter) Type() string { return "local" }

func (a *localAdapter) CheckHealth(_ context.Context, _ store.SourceConfig, rt *Runtime) HealthResult {
	start := time.Now()
	if rt.Store == nil {
		return HealthResult{OK: false, LatencyMS: time.Since(start).Milliseconds(), Message: "本地存储未初始化"}
	}
	done := rt.Store.ListTasks("done")
	count := 0
	for _, t := range done {
		if t.FileExists {
			count++
		}
	}
	return HealthResult{
		OK:          true,
		LatencyMS:   time.Since(start).Milliseconds(),
		Message:     fmt.Sprintf("本地媒体库可用，共 %d 个可播放文件", count),
		SampleCount: count,
	}
}

func taskToMediaItem(cfg store.SourceConfig, t store.Task) store.MediaItem {
	kind := "video"
	if t.MediaKind == "audio" || t.AudioOnly {
		kind = "music"
	}
	return store.MediaItem{
		ID:          cfg.ID + ":" + t.ID,
		SourceID:    cfg.ID,
		SourceName:  cfg.Name,
		Kind:        kind,
		Title:       t.Title,
		Artist:      t.Uploader,
		Cover:       t.Thumbnail,
		Duration:    t.Duration,
		WebURL:      t.URL,
		Playable:    t.FileExists,
		LocalTaskID: t.ID,
		PublishedAt: t.CreatedAt.Format("2006-01-02"),
		Category:    t.Extractor,
	}
}

func (a *localAdapter) Search(_ context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error) {
	if rt.Store == nil {
		return SearchPage{}, nil
	}
	q := strings.ToLower(strings.TrimSpace(req.Query))
	done := rt.Store.ListTasks("done")
	var items []store.MediaItem
	for _, t := range done {
		if !t.FileExists {
			continue
		}
		item := taskToMediaItem(cfg, t)
		if req.Kind != "" && req.Kind != "all" {
			if req.Kind == "artist" {
				if q != "" && !strings.Contains(strings.ToLower(item.Artist), q) {
					continue
				}
			} else if item.Kind != req.Kind {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(item.Title + " " + item.Artist + " " + t.FileName + " " + t.Extractor)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		items = append(items, item)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	start := (page - 1) * limit
	if start >= len(items) {
		return SearchPage{Items: []store.MediaItem{}, HasMore: false}, nil
	}
	end := min(start+limit, len(items))
	return SearchPage{
		Items:   items[start:end],
		HasMore: end < len(items),
	}, nil
}

func (a *localAdapter) RandomTracks(_ context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error) {
	if rt.Store == nil {
		return nil, nil
	}
	done := rt.Store.ListTasks("done")
	var pool []store.MediaItem
	artistQ := strings.ToLower(strings.TrimSpace(seed.Artist))
	for _, t := range done {
		if !t.FileExists {
			continue
		}
		item := taskToMediaItem(cfg, t)
		// Prefer audio tracks in local radio; include video only if audio pool is empty.
		if seed.ExcludeIDs != nil && seed.ExcludeIDs[item.ID] {
			continue
		}
		if artistQ != "" && !strings.Contains(strings.ToLower(item.Artist+" "+item.Title), artistQ) {
			continue
		}
		if item.Kind == "music" {
			pool = append(pool, item)
		}
	}
	if len(pool) == 0 {
		for _, t := range done {
			if !t.FileExists {
				continue
			}
			item := taskToMediaItem(cfg, t)
			if seed.ExcludeIDs != nil && seed.ExcludeIDs[item.ID] {
				continue
			}
			if artistQ != "" && !strings.Contains(strings.ToLower(item.Artist+" "+item.Title), artistQ) {
				continue
			}
			pool = append(pool, item)
		}
	}
	rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	limit := seed.Limit
	if limit <= 0 {
		limit = 15
	}
	if len(pool) > limit {
		pool = pool[:limit]
	}
	return pool, nil
}

func (a *localAdapter) ResolveStream(_ context.Context, _ store.SourceConfig, rt *Runtime, item store.MediaItem, _ string) (*ResolvedStream, error) {
	taskID := item.LocalTaskID
	if taskID == "" {
		if _, raw, ok := strings.Cut(item.ID, ":"); ok {
			taskID = raw
		}
	}
	if taskID == "" || rt.Store == nil {
		return nil, fmt.Errorf("本地媒体文件 ID 无效")
	}
	t, err := rt.Store.GetTask(taskID)
	if err != nil || !t.FileExists {
		return nil, fmt.Errorf("本地媒体文件不存在或已被移动")
	}
	return &ResolvedStream{
		LocalTaskID: taskID,
		MimeType:    t.MimeType,
		Duration:    t.Duration,
	}, nil
}

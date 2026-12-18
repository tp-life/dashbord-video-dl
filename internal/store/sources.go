package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// SourceAuth holds credentials for a media source. Passwords and tokens are redacted in API responses.
type SourceAuth struct {
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Token    string `json:"token,omitempty"`
}

// SourceConfig defines a built-in or user-configured media source.
type SourceConfig struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Type         string            `json:"type"` // bilibili | youtube | netease | meting | soundcloud | local | custom_meting | custom_netease | subsonic | rss | json_feed
	Builtin      bool              `json:"builtin"`
	Enabled      bool              `json:"enabled"`
	Priority     int               `json:"priority"`
	Capabilities []string          `json:"capabilities"` // video_search | music_search | video_feed | music_feed | artist | lyrics
	BaseURL      string            `json:"base_url,omitempty"`
	Proxy        string            `json:"proxy,omitempty"`      // empty inherits global proxy; "direct" forces direct
	CookieKey    string            `json:"cookie_key,omitempty"` // empty auto-matches domain; "none" disables cookies
	Auth         *SourceAuth       `json:"auth,omitempty"`
	HasSecret    bool              `json:"has_secret,omitempty"`
	Options      map[string]string `json:"options,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

// MediaItem is the unified item model shared by search, feed, radio, playlists, and playback.
type MediaItem struct {
	ID          string   `json:"id"`
	SourceID    string   `json:"source_id"`
	SourceName  string   `json:"source_name"`
	Kind        string   `json:"kind"` // video | music | artist
	Title       string   `json:"title"`
	Artist      string   `json:"artist,omitempty"`
	ArtistID    string   `json:"artist_id,omitempty"`
	Album       string   `json:"album,omitempty"`
	Cover       string   `json:"cover,omitempty"`
	Duration    int64    `json:"duration,omitempty"`
	WebURL      string   `json:"web_url,omitempty"`
	Playable    bool     `json:"playable"`
	VIPOnly     bool     `json:"vip_only,omitempty"`
	ViewCount   int64    `json:"view_count,omitempty"`
	PublishedAt string   `json:"published_at,omitempty"`
	Category    string   `json:"category,omitempty"`
	LocalTaskID string   `json:"local_task_id,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// DefaultBuiltinSources returns the 6 built-in media sources in default priority order.
func DefaultBuiltinSources() []SourceConfig {
	now := time.Now().UTC()
	return []SourceConfig{
		{
			ID:           "bilibili",
			Name:         "Bilibili",
			Type:         "bilibili",
			Builtin:      true,
			Enabled:      true,
			Priority:     10,
			Capabilities: []string{"video_search", "music_search", "video_feed"},
			BaseURL:      "https://api.bilibili.com",
			Options: map[string]string{
				"default_category": "popular",
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:           "youtube",
			Name:         "YouTube / YT Music",
			Type:         "youtube",
			Builtin:      true,
			Enabled:      true,
			Priority:     20,
			Capabilities: []string{"video_search", "music_search", "video_feed", "music_feed", "artist"},
			Options: map[string]string{
				"default_topic": "trending",
				"region":        "US",
				"channels":      "",
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:           "netease",
			Name:         "网易云音乐",
			Type:         "netease",
			Builtin:      true,
			Enabled:      true,
			Priority:     30,
			Capabilities: []string{"music_search", "music_feed", "artist", "lyrics"},
			BaseURL:      "https://music.163.com",
			Options: map[string]string{
				"api_nodes": "",
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:           "meting",
			Name:         "QQ音乐 / 酷狗聚合",
			Type:         "meting",
			Builtin:      true,
			Enabled:      true,
			Priority:     40,
			Capabilities: []string{"music_search", "music_feed", "artist", "lyrics"},
			BaseURL:      "https://api.i-meto.com/meting/api",
			Options: map[string]string{
				"provider": "tencent",
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:           "soundcloud",
			Name:         "SoundCloud",
			Type:         "soundcloud",
			Builtin:      true,
			Enabled:      true,
			Priority:     50,
			Capabilities: []string{"music_search", "music_feed", "artist"},
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		{
			ID:           "local",
			Name:         "本地媒体库",
			Type:         "local",
			Builtin:      true,
			Enabled:      true,
			Priority:     60,
			Capabilities: []string{"video_search", "music_search", "music_feed"},
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	}
}

// DefaultCapabilitiesForType returns standard capabilities for a source type.
func DefaultCapabilitiesForType(typ string) []string {
	switch typ {
	case "bilibili":
		return []string{"video_search", "music_search", "video_feed"}
	case "youtube":
		return []string{"video_search", "music_search", "video_feed", "music_feed", "artist"}
	case "netease", "custom_netease":
		return []string{"music_search", "music_feed", "artist", "lyrics"}
	case "meting", "custom_meting":
		return []string{"music_search", "music_feed", "artist", "lyrics"}
	case "soundcloud":
		return []string{"music_search", "music_feed", "artist"}
	case "local":
		return []string{"video_search", "music_search", "music_feed"}
	case "subsonic":
		return []string{"music_search", "music_feed", "artist", "lyrics"}
	case "rss":
		return []string{"video_feed", "music_feed"}
	case "json_feed":
		return []string{"video_feed", "video_search", "music_search"}
	default:
		return nil
	}
}

func isValidCustomSourceType(typ string) bool {
	switch typ {
	case "custom_meting", "custom_netease", "subsonic", "rss", "json_feed":
		return true
	default:
		return false
	}
}

func validateHTTPURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%w: 地址不能为空", ErrInvalidInput)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%w: 仅支持 http/https 地址", ErrInvalidInput)
	}
	return nil
}

func validateSourceProxy(proxy string) error {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" || proxy == "direct" {
		return nil
	}
	u, err := url.Parse(proxy)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
		return fmt.Errorf("%w: 代理地址格式无效（支持 http/https/socks5 或 direct）", ErrInvalidInput)
	}
	return nil
}

func cloneSource(src SourceConfig, redact bool) SourceConfig {
	cp := src
	if len(src.Capabilities) > 0 {
		cp.Capabilities = append([]string(nil), src.Capabilities...)
	}
	if len(src.Options) > 0 {
		cp.Options = make(map[string]string, len(src.Options))
		for k, v := range src.Options {
			cp.Options[k] = v
		}
	}
	if src.Auth != nil {
		hasSec := src.Auth.Password != "" || src.Auth.Token != ""
		cp.HasSecret = hasSec
		if redact {
			if src.Auth.Username != "" {
				cp.Auth = &SourceAuth{Username: src.Auth.Username}
			} else {
				cp.Auth = nil
			}
		} else {
			a := *src.Auth
			cp.Auth = &a
		}
	} else {
		cp.HasSecret = false
	}
	return cp
}

func (s *Store) loadSources() error {
	b, err := os.ReadFile(s.sourcesPath)
	if errors.Is(err, os.ErrNotExist) {
		s.sources = DefaultBuiltinSources()
		return s.saveSourcesLocked()
	}
	if err != nil {
		return err
	}
	var list []SourceConfig
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	seen := make(map[string]bool, len(list))
	for i := range list {
		list[i].HasSecret = false
		seen[list[i].ID] = true
	}
	changed := false
	for _, def := range DefaultBuiltinSources() {
		if !seen[def.ID] {
			list = append(list, def)
			changed = true
		}
	}
	sortSources(list)
	s.sources = list
	if changed {
		return s.saveSourcesLocked()
	}
	return nil
}

func (s *Store) saveSourcesLocked() error {
	sortSources(s.sources)
	// Strip transient HasSecret before persisting.
	toSave := make([]SourceConfig, len(s.sources))
	for i, src := range s.sources {
		cp := cloneSource(src, false)
		cp.HasSecret = false
		toSave[i] = cp
	}
	b, err := json.MarshalIndent(toSave, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.sourcesPath, b, 0o600)
}

func sortSources(list []SourceConfig) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Priority != list[j].Priority {
			return list[i].Priority < list[j].Priority
		}
		return list[i].ID < list[j].ID
	})
}

// ListSources returns all sources ordered by priority with secrets redacted.
func (s *Store) ListSources() []SourceConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SourceConfig, len(s.sources))
	for i, src := range s.sources {
		out[i] = cloneSource(src, true)
	}
	return out
}

// ListSourcesRaw returns all sources ordered by priority including credentials (server-side only).
func (s *Store) ListSourcesRaw() []SourceConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SourceConfig, len(s.sources))
	for i, src := range s.sources {
		out[i] = cloneSource(src, false)
	}
	return out
}

// GetSource returns a single redacted source by ID.
func (s *Store) GetSource(id string) (SourceConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, src := range s.sources {
		if src.ID == id {
			return cloneSource(src, true), nil
		}
	}
	return SourceConfig{}, ErrNotFound
}

// GetSourceRaw returns a single unredacted source by ID (server-side only).
func (s *Store) GetSourceRaw(id string) (SourceConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, src := range s.sources {
		if src.ID == id {
			return cloneSource(src, false), nil
		}
	}
	return SourceConfig{}, ErrNotFound
}

// CreateSource adds a new custom media source.
func (s *Store) CreateSource(in SourceConfig) (SourceConfig, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Type = strings.TrimSpace(in.Type)
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Proxy = strings.TrimSpace(in.Proxy)
	in.CookieKey = strings.TrimSpace(in.CookieKey)

	if in.Name == "" {
		return SourceConfig{}, fmt.Errorf("%w: 数据源名称不能为空", ErrInvalidInput)
	}
	if !isValidCustomSourceType(in.Type) {
		return SourceConfig{}, fmt.Errorf("%w: 不支持的自定义数据源类型 %q", ErrInvalidInput, in.Type)
	}
	if err := validateHTTPURL(in.BaseURL); err != nil {
		return SourceConfig{}, err
	}
	if err := validateSourceProxy(in.Proxy); err != nil {
		return SourceConfig{}, err
	}
	if in.Type == "subsonic" && (in.Auth == nil || strings.TrimSpace(in.Auth.Username) == "" || in.Auth.Password == "") {
		return SourceConfig{}, fmt.Errorf("%w: Subsonic 数据源需要填写用户名和密码", ErrInvalidInput)
	}

	now := time.Now().UTC()
	in.ID = "custom_" + NewID()[:8]
	in.Builtin = false
	if len(in.Capabilities) == 0 {
		in.Capabilities = DefaultCapabilitiesForType(in.Type)
	}
	in.CreatedAt = now
	in.UpdatedAt = now

	s.mu.Lock()
	if in.Priority <= 0 {
		maxP := 0
		for _, src := range s.sources {
			if src.Priority > maxP {
				maxP = src.Priority
			}
		}
		in.Priority = maxP + 10
	}
	s.sources = append(s.sources, cloneSource(in, false))
	err := s.saveSourcesLocked()
	s.mu.Unlock()
	if err != nil {
		return SourceConfig{}, err
	}
	pub := cloneSource(in, true)
	s.Broadcast("sources", map[string]any{"action": "created", "source": pub})
	return pub, nil
}

// UpdateSource updates an existing source's mutable fields. Empty secret fields preserve existing secrets.
func (s *Store) UpdateSource(id string, in SourceConfig) (SourceConfig, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Proxy = strings.TrimSpace(in.Proxy)
	in.CookieKey = strings.TrimSpace(in.CookieKey)

	if err := validateSourceProxy(in.Proxy); err != nil {
		return SourceConfig{}, err
	}

	s.mu.Lock()
	idx := -1
	for i := range s.sources {
		if s.sources[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return SourceConfig{}, ErrNotFound
	}
	cur := s.sources[idx]
	if in.Name != "" {
		cur.Name = in.Name
	}
	cur.Enabled = in.Enabled
	if in.Priority > 0 {
		cur.Priority = in.Priority
	}
	if in.BaseURL != "" {
		if err := validateHTTPURL(in.BaseURL); err != nil {
			s.mu.Unlock()
			return SourceConfig{}, err
		}
		cur.BaseURL = in.BaseURL
	} else if !cur.Builtin {
		// Custom sources require BaseURL; keep existing if omitted.
	} else {
		// Builtin sources may clear BaseURL override.
		cur.BaseURL = ""
	}
	cur.Proxy = in.Proxy
	cur.CookieKey = in.CookieKey
	if len(in.Capabilities) > 0 && !cur.Builtin {
		cur.Capabilities = append([]string(nil), in.Capabilities...)
	}
	if in.Options != nil {
		cur.Options = make(map[string]string, len(in.Options))
		for k, v := range in.Options {
			cur.Options[k] = v
		}
	}
	if in.Auth != nil {
		merged := SourceAuth{}
		if cur.Auth != nil {
			merged = *cur.Auth
		}
		if strings.TrimSpace(in.Auth.Username) != "" {
			merged.Username = strings.TrimSpace(in.Auth.Username)
		}
		if in.Auth.Password != "" {
			merged.Password = in.Auth.Password
		}
		if in.Auth.Token != "" {
			merged.Token = in.Auth.Token
		}
		cur.Auth = &merged
	}
	cur.UpdatedAt = time.Now().UTC()
	s.sources[idx] = cur
	err := s.saveSourcesLocked()
	s.mu.Unlock()
	if err != nil {
		return SourceConfig{}, err
	}
	pub := cloneSource(cur, true)
	s.Broadcast("sources", map[string]any{"action": "updated", "source": pub})
	return pub, nil
}

// DeleteSource removes a custom source. Built-in sources cannot be deleted.
func (s *Store) DeleteSource(id string) error {
	s.mu.Lock()
	idx := -1
	for i := range s.sources {
		if s.sources[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	if s.sources[idx].Builtin {
		s.mu.Unlock()
		return fmt.Errorf("%w: 内置数据源不可删除，可选择禁用", ErrInvalidInput)
	}
	s.sources = append(s.sources[:idx], s.sources[idx+1:]...)
	err := s.saveSourcesLocked()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.Broadcast("sources", map[string]any{"action": "deleted", "id": id})
	return nil
}

// ResetSource resets a built-in source back to its default configuration.
func (s *Store) ResetSource(id string) (SourceConfig, error) {
	var def *SourceConfig
	for _, d := range DefaultBuiltinSources() {
		if d.ID == id {
			cp := d
			def = &cp
			break
		}
	}
	if def == nil {
		return SourceConfig{}, fmt.Errorf("%w: 仅内置数据源支持恢复默认设置", ErrInvalidInput)
	}
	s.mu.Lock()
	idx := -1
	for i := range s.sources {
		if s.sources[i].ID == id {
			idx = i
			break
		}
	}
	def.UpdatedAt = time.Now().UTC()
	if idx >= 0 {
		def.CreatedAt = s.sources[idx].CreatedAt
		s.sources[idx] = *def
	} else {
		s.sources = append(s.sources, *def)
	}
	err := s.saveSourcesLocked()
	s.mu.Unlock()
	if err != nil {
		return SourceConfig{}, err
	}
	pub := cloneSource(*def, true)
	s.Broadcast("sources", map[string]any{"action": "reset", "source": pub})
	return pub, nil
}

// ReorderSources updates source priorities according to the given ID order.
func (s *Store) ReorderSources(ids []string) ([]SourceConfig, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: ids 不能为空", ErrInvalidInput)
	}
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		order[id] = (i + 1) * 10
	}
	s.mu.Lock()
	nextP := (len(ids) + 1) * 10
	now := time.Now().UTC()
	for i := range s.sources {
		if p, ok := order[s.sources[i].ID]; ok {
			s.sources[i].Priority = p
		} else {
			s.sources[i].Priority = nextP
			nextP += 10
		}
		s.sources[i].UpdatedAt = now
	}
	err := s.saveSourcesLocked()
	out := make([]SourceConfig, len(s.sources))
	for i, src := range s.sources {
		out[i] = cloneSource(src, true)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.Broadcast("sources", map[string]any{"action": "reordered", "sources": out})
	return out, nil
}

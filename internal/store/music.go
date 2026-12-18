package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const maxPlayHistory = 200

// MusicLibrary stores user favorites, custom playlists, and recent playback history.
type MusicLibrary struct {
	Favorites []MediaItem `json:"favorites"`
	Playlists []Playlist  `json:"playlists"`
	History   []PlayEntry `json:"history"`
}

// Playlist is a user-created collection of online or local tracks and/or videos.
type Playlist struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Kind      string      `json:"kind,omitempty"` // "" | "mixed" | "video" | "music"
	Cover     string      `json:"cover,omitempty"`
	Items     []MediaItem `json:"items"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
}

// PlayEntry records one played track and timestamp.
type PlayEntry struct {
	Item     MediaItem `json:"item"`
	PlayedAt time.Time `json:"played_at"`
}

func defaultMusicLibrary() MusicLibrary {
	return MusicLibrary{
		Favorites: []MediaItem{},
		Playlists: []Playlist{},
		History:   []PlayEntry{},
	}
}

func cloneMusicLibrary(lib MusicLibrary) MusicLibrary {
	out := MusicLibrary{
		Favorites: make([]MediaItem, len(lib.Favorites)),
		Playlists: make([]Playlist, len(lib.Playlists)),
		History:   make([]PlayEntry, len(lib.History)),
	}
	copy(out.Favorites, lib.Favorites)
	for i, p := range lib.Playlists {
		cp := p
		cp.Items = make([]MediaItem, len(p.Items))
		copy(cp.Items, p.Items)
		out.Playlists[i] = cp
	}
	copy(out.History, lib.History)
	return out
}

func (s *Store) loadMusic() error {
	b, err := os.ReadFile(s.musicPath)
	if errors.Is(err, os.ErrNotExist) {
		s.music = defaultMusicLibrary()
		return s.saveMusicLocked()
	}
	if err != nil {
		return err
	}
	lib := defaultMusicLibrary()
	if err := json.Unmarshal(b, &lib); err != nil {
		return err
	}
	if lib.Favorites == nil {
		lib.Favorites = []MediaItem{}
	}
	if lib.Playlists == nil {
		lib.Playlists = []Playlist{}
	}
	for i := range lib.Playlists {
		if lib.Playlists[i].Items == nil {
			lib.Playlists[i].Items = []MediaItem{}
		}
	}
	if lib.History == nil {
		lib.History = []PlayEntry{}
	}
	s.music = lib
	return nil
}

func (s *Store) saveMusicLocked() error {
	b, err := json.MarshalIndent(s.music, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.musicPath, b, 0o600)
}

// GetMusicLibrary returns a snapshot of favorites, playlists, and play history.
func (s *Store) GetMusicLibrary() MusicLibrary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMusicLibrary(s.music)
}

// ToggleFavorite adds or removes a track from favorites. Returns whether it is now favorited.
func (s *Store) ToggleFavorite(item MediaItem) (bool, MusicLibrary, error) {
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" || strings.TrimSpace(item.Title) == "" {
		return false, MusicLibrary{}, fmt.Errorf("%w: 曲目 ID 与标题不能为空", ErrInvalidInput)
	}
	s.mu.Lock()
	idx := -1
	for i, f := range s.music.Favorites {
		if f.ID == item.ID {
			idx = i
			break
		}
	}
	var favorited bool
	if idx >= 0 {
		s.music.Favorites = append(s.music.Favorites[:idx], s.music.Favorites[idx+1:]...)
		favorited = false
	} else {
		s.music.Favorites = append([]MediaItem{item}, s.music.Favorites...)
		favorited = true
	}
	err := s.saveMusicLocked()
	snap := cloneMusicLibrary(s.music)
	s.mu.Unlock()
	if err != nil {
		return false, MusicLibrary{}, err
	}
	s.Broadcast("music_library", map[string]any{"action": "favorite_toggled", "id": item.ID, "favorited": favorited})
	return favorited, snap, nil
}

// CreatePlaylist creates a new empty custom playlist / collection.
func (s *Store) CreatePlaylist(name, cover string, kind ...string) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Playlist{}, fmt.Errorf("%w: 合集名称不能为空", ErrInvalidInput)
	}
	colKind := ""
	if len(kind) > 0 {
		switch strings.TrimSpace(strings.ToLower(kind[0])) {
		case "video", "music", "mixed":
			colKind = strings.TrimSpace(strings.ToLower(kind[0]))
		}
	}
	now := time.Now().UTC()
	pl := Playlist{
		ID:        "pl_" + NewID()[:8],
		Name:      name,
		Kind:      colKind,
		Cover:     strings.TrimSpace(cover),
		Items:     []MediaItem{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.mu.Lock()
	s.music.Playlists = append([]Playlist{pl}, s.music.Playlists...)
	err := s.saveMusicLocked()
	s.mu.Unlock()
	if err != nil {
		return Playlist{}, err
	}
	s.Broadcast("music_library", map[string]any{"action": "playlist_created", "playlist": pl})
	return pl, nil
}

// UpdatePlaylist renames a playlist, updates its cover, or replaces its ordered items.
func (s *Store) UpdatePlaylist(id, name, cover string, items []MediaItem, kind ...string) (Playlist, error) {
	s.mu.Lock()
	idx := -1
	for i := range s.music.Playlists {
		if s.music.Playlists[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return Playlist{}, ErrNotFound
	}
	pl := s.music.Playlists[idx]
	if n := strings.TrimSpace(name); n != "" {
		pl.Name = n
	}
	if cover != "" {
		pl.Cover = strings.TrimSpace(cover)
	}
	if len(kind) > 0 {
		switch strings.TrimSpace(strings.ToLower(kind[0])) {
		case "video", "music", "mixed":
			pl.Kind = strings.TrimSpace(strings.ToLower(kind[0]))
		}
	}
	if items != nil {
		pl.Items = make([]MediaItem, len(items))
		copy(pl.Items, items)
	}
	pl.UpdatedAt = time.Now().UTC()
	s.music.Playlists[idx] = pl
	err := s.saveMusicLocked()
	s.mu.Unlock()
	if err != nil {
		return Playlist{}, err
	}
	s.Broadcast("music_library", map[string]any{"action": "playlist_updated", "playlist": pl})
	return pl, nil
}

// DeletePlaylist removes a custom playlist by ID.
func (s *Store) DeletePlaylist(id string) error {
	s.mu.Lock()
	idx := -1
	for i := range s.music.Playlists {
		if s.music.Playlists[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.music.Playlists = append(s.music.Playlists[:idx], s.music.Playlists[idx+1:]...)
	err := s.saveMusicLocked()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.Broadcast("music_library", map[string]any{"action": "playlist_deleted", "id": id})
	return nil
}

// AddPlaylistItem appends an item to a playlist/collection (deduplicating by item ID).
func (s *Store) AddPlaylistItem(playlistID string, item MediaItem) (Playlist, error) {
	return s.AddPlaylistItems(playlistID, []MediaItem{item})
}

// AddPlaylistItems appends one or more items to a playlist/collection (deduplicating by item ID).
func (s *Store) AddPlaylistItems(playlistID string, items []MediaItem) (Playlist, error) {
	valid := make([]MediaItem, 0, len(items))
	for _, it := range items {
		it.ID = strings.TrimSpace(it.ID)
		if it.ID == "" || strings.TrimSpace(it.Title) == "" {
			continue
		}
		valid = append(valid, it)
	}
	if len(valid) == 0 {
		return Playlist{}, fmt.Errorf("%w: 条目 ID 与标题不能为空", ErrInvalidInput)
	}
	s.mu.Lock()
	idx := -1
	for i := range s.music.Playlists {
		if s.music.Playlists[i].ID == playlistID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return Playlist{}, ErrNotFound
	}
	pl := s.music.Playlists[idx]
	seen := make(map[string]bool, len(pl.Items))
	for _, it := range pl.Items {
		seen[it.ID] = true
	}
	changed := false
	for _, item := range valid {
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		pl.Items = append(pl.Items, item)
		if pl.Cover == "" && item.Cover != "" {
			pl.Cover = item.Cover
		}
		changed = true
	}
	if changed {
		pl.UpdatedAt = time.Now().UTC()
		s.music.Playlists[idx] = pl
	}
	err := s.saveMusicLocked()
	s.mu.Unlock()
	if err != nil {
		return Playlist{}, err
	}
	s.Broadcast("music_library", map[string]any{"action": "playlist_updated", "playlist": pl})
	return pl, nil
}

// RemovePlaylistItem removes a track by item ID from a playlist.
func (s *Store) RemovePlaylistItem(playlistID, itemID string) (Playlist, error) {
	s.mu.Lock()
	idx := -1
	for i := range s.music.Playlists {
		if s.music.Playlists[i].ID == playlistID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return Playlist{}, ErrNotFound
	}
	pl := s.music.Playlists[idx]
	filtered := make([]MediaItem, 0, len(pl.Items))
	for _, it := range pl.Items {
		if it.ID != itemID {
			filtered = append(filtered, it)
		}
	}
	pl.Items = filtered
	pl.UpdatedAt = time.Now().UTC()
	s.music.Playlists[idx] = pl
	err := s.saveMusicLocked()
	s.mu.Unlock()
	if err != nil {
		return Playlist{}, err
	}
	s.Broadcast("music_library", map[string]any{"action": "playlist_updated", "playlist": pl})
	return pl, nil
}

// RecordPlayHistory inserts a track at the head of play history, deduplicating and capping at 200 entries.
func (s *Store) RecordPlayHistory(item MediaItem) (MusicLibrary, error) {
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" || strings.TrimSpace(item.Title) == "" {
		return MusicLibrary{}, fmt.Errorf("%w: 曲目 ID 与标题不能为空", ErrInvalidInput)
	}
	entry := PlayEntry{
		Item:     item,
		PlayedAt: time.Now().UTC(),
	}
	s.mu.Lock()
	next := make([]PlayEntry, 0, min(len(s.music.History)+1, maxPlayHistory))
	next = append(next, entry)
	for _, h := range s.music.History {
		if h.Item.ID == item.ID {
			continue
		}
		if len(next) >= maxPlayHistory {
			break
		}
		next = append(next, h)
	}
	s.music.History = next
	err := s.saveMusicLocked()
	snap := cloneMusicLibrary(s.music)
	s.mu.Unlock()
	if err != nil {
		return MusicLibrary{}, err
	}
	s.Broadcast("music_library", map[string]any{"action": "history_updated"})
	return snap, nil
}

// ClearPlayHistory clears all playback history entries.
func (s *Store) ClearPlayHistory() error {
	s.mu.Lock()
	s.music.History = []PlayEntry{}
	err := s.saveMusicLocked()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.Broadcast("music_library", map[string]any{"action": "history_cleared"})
	return nil
}

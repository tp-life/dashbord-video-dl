package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSourcesCRUDRedactionReorderAndBuiltinGuard(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Default 6 builtin sources initialized.
	srcs := st.ListSources()
	if len(srcs) != 6 {
		t.Fatalf("expected 6 builtin sources, got %d", len(srcs))
	}

	// Builtin source cannot be deleted.
	if err := st.DeleteSource("bilibili"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput deleting builtin source, got %v", err)
	}

	// Create custom subsonic source with secret.
	created, err := st.CreateSource(SourceConfig{
		Name:    "My Navidrome",
		Type:    "subsonic",
		Enabled: true,
		BaseURL: "https://navidrome.example.com",
		Auth:    &SourceAuth{Username: "alice", Password: "secret-password"},
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	if !created.HasSecret {
		t.Fatalf("expected has_secret=true")
	}
	if created.Auth == nil || created.Auth.Username != "alice" || created.Auth.Password != "" {
		t.Fatalf("expected redacted password in public response, got %+v", created.Auth)
	}

	// Raw getter still has password.
	raw, err := st.GetSourceRaw(created.ID)
	if err != nil || raw.Auth == nil || raw.Auth.Password != "secret-password" {
		t.Fatalf("expected raw secret preserved, got %+v, err=%v", raw.Auth, err)
	}

	// Updating without password preserves secret.
	updated, err := st.UpdateSource(created.ID, SourceConfig{
		Name:    "Home Navidrome",
		Enabled: true,
		BaseURL: "https://navidrome.example.com",
		Auth:    &SourceAuth{Username: "alice"},
	})
	if err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	if !updated.HasSecret || updated.Name != "Home Navidrome" {
		t.Fatalf("unexpected updated source: %+v", updated)
	}
	raw, _ = st.GetSourceRaw(created.ID)
	if raw.Auth.Password != "secret-password" {
		t.Fatalf("expected secret preserved after update without password")
	}

	// Reorder puts custom source first.
	reordered, err := st.ReorderSources([]string{created.ID, "local", "bilibili"})
	if err != nil {
		t.Fatalf("ReorderSources: %v", err)
	}
	if reordered[0].ID != created.ID || reordered[1].ID != "local" {
		t.Fatalf("unexpected order: %s, %s", reordered[0].ID, reordered[1].ID)
	}

	// Reset builtin source restores default name and enabled state.
	_, err = st.UpdateSource("bilibili", SourceConfig{Name: "Custom Bili", Enabled: false})
	if err != nil {
		t.Fatalf("UpdateSource builtin: %v", err)
	}
	reset, err := st.ResetSource("bilibili")
	if err != nil {
		t.Fatalf("ResetSource: %v", err)
	}
	if reset.Name != "Bilibili" || !reset.Enabled {
		t.Fatalf("reset failed: %+v", reset)
	}

	// Delete custom source succeeds.
	if err := st.DeleteSource(created.ID); err != nil {
		t.Fatalf("DeleteSource custom: %v", err)
	}
	if _, err := st.GetSource(created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	// Verify 0600 permissions on sources.json.
	info, err := os.Stat(filepath.Join(dir, "sources.json"))
	if err != nil {
		t.Fatalf("stat sources.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perm, got %o", info.Mode().Perm())
	}
}

func TestMusicLibraryFavoritesPlaylistsHistory(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	track1 := MediaItem{ID: "netease:1", SourceID: "netease", SourceName: "网易云音乐", Kind: "music", Title: "晴天", Artist: "周杰伦", Playable: true}
	track2 := MediaItem{ID: "local:abc", SourceID: "local", SourceName: "本地媒体库", Kind: "music", Title: "稻香", Artist: "周杰伦", Playable: true}

	fav, lib, err := st.ToggleFavorite(track1)
	if err != nil || !fav || len(lib.Favorites) != 1 {
		t.Fatalf("ToggleFavorite add failed: fav=%v len=%d err=%v", fav, len(lib.Favorites), err)
	}
	fav, lib, err = st.ToggleFavorite(track1)
	if err != nil || fav || len(lib.Favorites) != 0 {
		t.Fatalf("ToggleFavorite remove failed: fav=%v len=%d err=%v", fav, len(lib.Favorites), err)
	}

	pl, err := st.CreatePlaylist("通勤歌单", "")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	pl, err = st.AddPlaylistItem(pl.ID, track1)
	if err != nil || len(pl.Items) != 1 {
		t.Fatalf("AddPlaylistItem 1: %v", err)
	}
	pl, err = st.AddPlaylistItem(pl.ID, track2)
	if err != nil || len(pl.Items) != 2 {
		t.Fatalf("AddPlaylistItem 2: %v", err)
	}
	pl, err = st.RemovePlaylistItem(pl.ID, track1.ID)
	if err != nil || len(pl.Items) != 1 || pl.Items[0].ID != track2.ID {
		t.Fatalf("RemovePlaylistItem: %+v, err=%v", pl.Items, err)
	}
	if err := st.DeletePlaylist(pl.ID); err != nil {
		t.Fatalf("DeletePlaylist: %v", err)
	}

	// History deduplication & ordering.
	_, _ = st.RecordPlayHistory(track1)
	_, _ = st.RecordPlayHistory(track2)
	lib, err = st.RecordPlayHistory(track1)
	if err != nil || len(lib.History) != 2 || lib.History[0].Item.ID != track1.ID {
		t.Fatalf("unexpected history: %+v, err=%v", lib.History, err)
	}
	if err := st.ClearPlayHistory(); err != nil {
		t.Fatalf("ClearPlayHistory: %v", err)
	}
	if len(st.GetMusicLibrary().History) != 0 {
		t.Fatalf("expected empty history after clear")
	}
}

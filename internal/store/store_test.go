package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreTasksAndCookies(t *testing.T) {
	dir := t.TempDir()
	dlDir := filepath.Join(dir, "downloads")

	st, err := Open(filepath.Join(dir, "data"), dlDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Settings validation & persistence
	cfg := st.Settings()
	if cfg.DownloadDir != dlDir || cfg.MaxConcurrent != 2 {
		t.Fatalf("unexpected default settings: %+v", cfg)
	}
	cfg.Proxy = "http://127.0.0.1:7890"
	cfg.MaxConcurrent = 3
	if _, err := st.UpdateSettings(cfg); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if _, err := st.UpdateSettings(Settings{DownloadDir: dlDir, Proxy: "ftp://bad"}); err == nil {
		t.Fatal("expected invalid proxy error")
	}

	// Cookies matching
	cookieBody := "# Netscape HTTP Cookie File\n.bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tabc\n"
	info, err := st.SaveCookie("www.bilibili.com", cookieBody)
	if err != nil {
		t.Fatalf("SaveCookie: %v", err)
	}
	if info.Key != "bilibili.com" || info.Entries != 1 {
		t.Fatalf("unexpected cookie info: %+v", info)
	}
	p, k := st.ResolveCookiePath("https://www.bilibili.com/video/BV1xx411c7mD", "")
	if k != "bilibili.com" || p == "" {
		t.Fatalf("expected bilibili.com match, got %q %q", k, p)
	}
	if p2, _ := st.ResolveCookiePath("https://www.bilibili.com/video/BV1xx411c7mD", "none"); p2 != "" {
		t.Fatalf("expected none to disable cookies, got %q", p2)
	}

	// Tasks CRUD & reload recovery
	created, err := st.CreateTask(Task{URL: "https://example.com/v", Title: "Demo"})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := st.MutateTask(created.ID, true, func(tk *Task) {
		tk.Status = StatusDownloading
		tk.Progress = 42
	}); err != nil {
		t.Fatalf("MutateTask: %v", err)
	}

	// Re-open should mark interrupted downloading task as failed
	st2, err := Open(filepath.Join(dir, "data"), dlDir)
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	got, err := st2.GetTask(created.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Status != StatusFailed {
		t.Fatalf("expected interrupted task to become failed, got %q", got.Status)
	}

	// Subdir safety
	if _, err := CleanSubdir("../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if s, err := CleanSubdir("shows/2026"); err != nil || s != filepath.Join("shows", "2026") {
		t.Fatalf("CleanSubdir valid failed: %q %v", s, err)
	}

	// File deletion stays within download dir
	sample := filepath.Join(dlDir, "test.mp4")
	_ = os.WriteFile(sample, []byte("ok"), 0o644)
	_, _ = st2.MutateTask(created.ID, true, func(tk *Task) { tk.FilePath = sample })
	if err := st2.DeleteTask(created.ID, true); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	if _, err := os.Stat(sample); !os.IsNotExist(err) {
		t.Fatal("expected downloaded file to be deleted")
	}
}

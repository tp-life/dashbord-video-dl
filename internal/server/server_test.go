package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dashbord-video-dl/internal/store"
	"dashbord-video-dl/internal/ytdlp"
)

func TestManifestAuthAndStreamChunking(t *testing.T) {
	dir := t.TempDir()
	dlDir := filepath.Join(dir, "dl")
	st, err := store.Open(filepath.Join(dir, "data"), dlDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	mgr := ytdlp.NewManager(st)
	defer mgr.Shutdown()

	srv := New(Options{Store: st, Mgr: mgr, Token: "secret-token"})

	// Auth required
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Manifest valid with Bearer token
	req := httptest.NewRequest("GET", "/.well-known/dashbord-connector.json", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 manifest, got %d", rec.Code)
	}
	var mf map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &mf); err != nil {
		t.Fatalf("invalid manifest json: %v", err)
	}
	if mf["id"] != "video-dl" || mf["api_prefix"] != "/api" {
		t.Fatalf("unexpected manifest: %+v", mf)
	}

	// Streaming caps 206 chunk to maxStreamChunk (8 MiB)
	bigPath := filepath.Join(dlDir, "big.mp4")
	bigBuf := bytes.Repeat([]byte("A"), maxStreamChunk+1024)
	if err := os.WriteFile(bigPath, bigBuf, 0o644); err != nil {
		t.Fatalf("write big file: %v", err)
	}
	tk, err := st.CreateTask(store.Task{
		URL:       "https://example.com/big",
		Title:     "Big Video",
		Status:    store.StatusCompleted,
		FilePath:  bigPath,
		FileName:  "big.mp4",
		FileSize:  int64(len(bigBuf)),
		MimeType:  "video/mp4",
		MediaKind: "video",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	streamReq := httptest.NewRequest("GET", "/api/tasks/"+tk.ID+"/stream", nil)
	streamReq.Header.Set("Authorization", "Bearer secret-token")
	streamReq.Header.Set("Range", "bytes=0-")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, streamReq)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", rec.Code)
	}
	if rec.Body.Len() != maxStreamChunk {
		t.Fatalf("expected chunk len %d, got %d", maxStreamChunk, rec.Body.Len())
	}

	// Attachment download sets Content-Disposition: attachment
	dlReq := httptest.NewRequest("GET", "/api/tasks/"+tk.ID+"/download", nil)
	dlReq.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, dlReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 download, got %d", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("expected attachment header, got %q", rec.Header().Get("Content-Disposition"))
	}
}

func TestOpenDirEndpoints(t *testing.T) {
	dir := t.TempDir()
	dlDir := filepath.Join(dir, "dl")
	subDir := filepath.Join(dlDir, "courses")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	st, err := store.Open(filepath.Join(dir, "data"), dlDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	mgr := ytdlp.NewManager(st)
	defer mgr.Shutdown()

	var opened []string
	srv := New(Options{
		Store: st,
		Mgr:   mgr,
		OpenDir: func(d string) error {
			opened = append(opened, d)
			return nil
		},
	})

	filePath := filepath.Join(subDir, "lesson1.mp4")
	if err := os.WriteFile(filePath, []byte("vid"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	tk, err := st.CreateTask(store.Task{
		URL:      "https://example.com/1",
		Title:    "Lesson 1",
		Status:   store.StatusCompleted,
		Subdir:   "courses",
		FilePath: filePath,
		FileName: "lesson1.mp4",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Task open-dir opens the task's subdirectory
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("POST", "/api/tasks/"+tk.ID+"/open-dir", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 open task dir, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(opened) != 1 || opened[0] != subDir {
		t.Fatalf("expected opened [%s], got %v", subDir, opened)
	}

	// Global open-dir opens the root download dir
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("POST", "/api/open-dir", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 open download dir, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(opened) != 2 || opened[1] != dlDir {
		t.Fatalf("expected opened [..., %s], got %v", dlDir, opened)
	}
}

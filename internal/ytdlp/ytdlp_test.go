package ytdlp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"dashbord-video-dl/internal/store"
)

func TestParseProgressAndMeta(t *testing.T) {
	p, ok := ParseProgressLine("VDL_PROG|downloading| 45.2%|10485760|23192823|NA| 3.45MiB/s|00:04")
	if !ok {
		t.Fatal("expected progress line to parse")
	}
	if p.Status != "downloading" || p.Percent != 45.2 || p.DownloadedBytes != 10485760 || p.TotalBytes != 23192823 || p.Speed != "3.45MiB/s" || p.ETA != "00:04" {
		t.Fatalf("unexpected progress: %+v", p)
	}

	// Approximate percent (~) and Unknown B/s speed
	pApprox, ok := ParseProgressLine("VDL_PROG|downloading|~ 62.5%|500|800|NA| Unknown B/s|Unknown|5|8")
	if !ok || pApprox.Percent != 62.5 || pApprox.Speed != "" || pApprox.ETA != "" {
		t.Fatalf("unexpected approx progress: %+v", pApprox)
	}

	// Fragment ratio fallback when percent & total bytes are NA (HLS/DASH)
	pFrag, ok := ParseProgressLine("VDL_PROG|downloading|N/A|1024|NA|NA| 1.2MiB/s|NA|3|10")
	if !ok || pFrag.Percent != 30 {
		t.Fatalf("expected 30%% from fragments, got %+v", pFrag)
	}

	// Byte ratio fallback when percent is N/A
	pBytes, ok := ParseProgressLine("VDL_PROG|downloading|N/A|500|1000|NA| 1.2MiB/s|00:01|NA|NA")
	if !ok || pBytes.Percent != 50 {
		t.Fatalf("expected 50%% from bytes, got %+v", pBytes)
	}

	m, ok := ParseMetaLine(`VDL_META|{"title":"Hello | World","uploader":"Tester","duration":125,"extractor":"Youtube","thumbnail":"https://img.example/1.jpg"}`)
	if !ok {
		t.Fatal("expected meta line to parse")
	}
	if m.Title != "Hello | World" || m.Uploader != "Tester" || m.Duration != 125 || m.Extractor != "Youtube" {
		t.Fatalf("unexpected meta: %+v", m)
	}
}

func TestBuildDownloadArgsSafety(t *testing.T) {
	cfg := store.DefaultSettings("/tmp/dl")
	cfg.Proxy = "http://127.0.0.1:7890"
	task := store.Task{
		URL:       "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		Quality:   "1080p",
		Container: "mp4",
	}
	args := BuildDownloadArgs(task, cfg, "/tmp/dl", "/tmp/c.txt", "/usr/bin/ffmpeg")
	if !slices.Contains(args, "--") {
		t.Fatalf("expected -- separator in args: %v", args)
	}
	if args[len(args)-1] != task.URL || args[len(args)-2] != "--" {
		t.Fatalf("expected URL after --, got tail %v", args[len(args)-2:])
	}
	for _, flag := range []string{"--no-quiet", "--progress", "--no-simulate", "--merge-output-format", "mp4", "--cookies"} {
		if !slices.Contains(args, flag) {
			t.Fatalf("expected %s in %v", flag, args)
		}
	}
}

func TestValidateURL(t *testing.T) {
	if _, err := ValidateURL("https://bilibili.com/video/BV123"); err != nil {
		t.Fatalf("valid url rejected: %v", err)
	}
	for _, bad := range []string{"", "--exec=rm", "file:///etc/passwd", "javascript:alert(1)"} {
		if _, err := ValidateURL(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestLiveDownloadEmitsProgressEvents(t *testing.T) {
	if ResolveBinary("", "yt-dlp") == "" {
		t.Skip("yt-dlp not installed")
	}
	payload := bytes.Repeat([]byte("a"), 1024*1024) // 1 MiB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "1048576")
		fl, _ := w.(http.Flusher)
		for off := 0; off < len(payload); off += 128 * 1024 {
			_, _ = w.Write(payload[off : off+128*1024])
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(40 * time.Millisecond)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "data"), filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	cfg := st.Settings()
	cfg.EmbedMetadata = false
	cfg.EmbedThumbnail = false
	if _, err := st.UpdateSettings(cfg); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	ch, unsub := st.Subscribe()
	defer unsub()

	mgr := NewManager(st)
	defer mgr.Shutdown()

	task, err := mgr.Enqueue(CreateRequest{URL: srv.URL + "/sample.mp4"})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	progressEvents := 0
	var maxProgress float64
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == "progress" {
				progressEvents++
				if tk, ok := ev.Data.(store.Task); ok && tk.Progress > maxProgress {
					maxProgress = tk.Progress
				}
			}
			if ev.Type == "tasks" {
				got, err := st.GetTask(task.ID)
				if err == nil && got.Status == store.StatusCompleted {
					if progressEvents == 0 || maxProgress <= 0 {
						t.Fatalf("expected live progress events (>0%%), got count=%d max=%.1f", progressEvents, maxProgress)
					}
					if got.Title != "sample" {
						t.Fatalf("expected VDL_META title 'sample', got %q", got.Title)
					}
					return
				}
				if err == nil && got.Status == store.StatusFailed {
					t.Fatalf("download failed: %s (logs: %v)", got.Error, got.LogTail)
				}
			}
		case <-deadline:
			got, _ := st.GetTask(task.ID)
			t.Fatalf("timed out waiting for download completion (status=%s, progressEvents=%d, err=%s)", got.Status, progressEvents, got.Error)
		}
	}
}

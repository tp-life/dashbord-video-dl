package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"dashbord-video-dl/internal/sources"
	"dashbord-video-dl/internal/store"
	"dashbord-video-dl/internal/ytdlp"
)

const testHubURL = "https://music-api.example.com"

type mockRT func(*http.Request) (*http.Response, error)

func (f mockRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir, filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	mgr := ytdlp.NewManager(st)
	srv := New(Options{Store: st, Mgr: mgr})
	return srv, st
}

func TestManifestV02AndSourcesAPI(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/dashbord-connector.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest status %d", rec.Code)
	}
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m["id"] != "video-dl" || m["name"] != "影音中心" || m["version"] != "0.2.0" {
		t.Fatalf("unexpected manifest: %+v", m)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sources", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list sources status %d", rec.Code)
	}
	var listResp struct {
		Sources []store.SourceConfig `json:"sources"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Sources) != 6 {
		t.Fatalf("expected 6 sources, got %d", len(listResp.Sources))
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/sources/bilibili", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting builtin, got %d", rec.Code)
	}

	body := `{"name":"Test Feed","type":"json_feed","enabled":true,"base_url":"` + testHubURL + `/feed"}`
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/sources", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("create source status %d: %s", rec.Code, rec.Body.String())
	}
	var created store.SourceConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == "" {
		t.Fatalf("expected custom source ID")
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/sources/"+created.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete custom source status %d", rec.Code)
	}
}

func TestStreamTicket8MiBRangeCapAndInvalidTicket(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/stream/nonexistent", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown ticket, got %d", rec.Code)
	}

	var gotRange string
	var gotReferer string
	srv.Registry().Runtime().BaseTransport = mockRT(func(r *http.Request) (*http.Response, error) {
		gotRange = r.Header.Get("Range")
		gotReferer = r.Header.Get("Referer")
		payload := bytes.Repeat([]byte("A"), 1024)
		return &http.Response{
			StatusCode: http.StatusPartialContent,
			Header: http.Header{
				"Content-Type":   []string{"video/mp4"},
				"Content-Range":  []string{"bytes 0-1023/100000000"},
				"Content-Length": []string{"1024"},
			},
			Body: io.NopCloser(bytes.NewReader(payload)),
		}, nil
	})

	tk := srv.Registry().Runtime().IssueTicket(&sources.ResolvedStream{
		UpstreamURL: testHubURL + "/video.mp4",
		Headers:     map[string]string{"Referer": "https://www.bilibili.com/"},
		MimeType:    "video/mp4",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/media/stream/"+tk.ID, nil)
	req.Header.Set("Range", "bytes=0-99999999")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", rec.Code)
	}
	wantRange := "bytes=0-8388607"
	if gotRange != wantRange {
		t.Fatalf("expected capped upstream Range %s, got %s", wantRange, gotRange)
	}
	if gotReferer != "https://www.bilibili.com/" {
		t.Fatalf("expected Referer forwarded, got %s", gotReferer)
	}
}

func TestMusicLibraryAPI(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/music/playlists", strings.NewReader(`{"name":"晚安轻音乐"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("create playlist: %d %s", rec.Code, rec.Body.String())
	}
	var pl store.Playlist
	_ = json.Unmarshal(rec.Body.Bytes(), &pl)
	if pl.ID == "" || pl.Name != "晚安轻音乐" {
		t.Fatalf("unexpected playlist: %+v", pl)
	}

	trackJSON := `{"id":"netease:1","source_id":"netease","source_name":"网易云音乐","kind":"music","title":"夜曲","artist":"周杰伦","playable":true}`
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/music/playlists/"+pl.ID+"/items", strings.NewReader(trackJSON)))
	if rec.Code != http.StatusOK {
		t.Fatalf("add item: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/music/favorites/toggle", strings.NewReader(trackJSON)))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle favorite: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/music/library", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get library: %d", rec.Code)
	}
	var lib store.MusicLibrary
	_ = json.Unmarshal(rec.Body.Bytes(), &lib)
	if len(lib.Favorites) != 1 || len(lib.Playlists) != 1 || len(lib.Playlists[0].Items) != 1 {
		t.Fatalf("unexpected library state: %+v", lib)
	}
}

package sources

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dashbord-video-dl/internal/store"
)

const testBase = "https://music-api.example.com"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func httpJSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func httpXMLResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/xml"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSubsonicAuthAndParsing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	reg := NewRegistry(st)
	var seenSalt, seenToken string
	reg.Runtime().BaseTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		seenSalt = q.Get("s")
		seenToken = q.Get("t")
		if strings.HasSuffix(r.URL.Path, "/rest/ping") {
			return httpJSONResp(200, `{"subsonic-response":{"status":"ok","type":"navidrome","serverVersion":"0.53.0"}}`), nil
		}
		if strings.HasSuffix(r.URL.Path, "/rest/search3") {
			return httpJSONResp(200, `{"subsonic-response":{"status":"ok","searchResult3":{"song":[{"id":"s1","title":"晴天","artist":"周杰伦","album":"叶惠美","duration":269}]}}}`), nil
		}
		return httpJSONResp(404, `{}`), nil
	})

	created, err := st.CreateSource(store.SourceConfig{
		Name:    "Navidrome",
		Type:    "subsonic",
		Enabled: true,
		BaseURL: testBase,
		Auth:    &store.SourceAuth{Username: "alice", Password: "mypassword"},
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}

	hr, err := reg.CheckHealth(context.Background(), created.ID)
	if err != nil || !hr.OK {
		t.Fatalf("CheckHealth failed: %+v, err=%v", hr, err)
	}
	sum := md5.Sum([]byte("mypassword" + seenSalt))
	if hex.EncodeToString(sum[:]) != seenToken {
		t.Fatalf("Subsonic token mismatch: got %s", seenToken)
	}

	sr := reg.Search(context.Background(), SearchRequest{Query: "晴天", Kind: "music", Source: created.ID})
	if len(sr.Items) != 1 || sr.Items[0].Title != "晴天" || sr.Items[0].Duration != 269 {
		t.Fatalf("unexpected search result: %+v", sr)
	}
}

func TestRSSAndAtomParsing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	reg := NewRegistry(st)
	reg.Runtime().BaseTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "rss") {
			return httpXMLResp(200, `<?xml version="1.0"?><rss version="2.0"><channel><title>Tech Cast</title><item><title>Ep 1</title><guid>ep1</guid><enclosure url="`+testBase+`/ep1.mp3" type="audio/mpeg"/></item></channel></rss>`), nil
		}
		return httpXMLResp(200, `<?xml version="1.0"?><feed><title>YT Chan</title><entry><id>yt:video:abc</id><title>Demo Video</title><link href="`+testBase+`/watch?v=abc"/><author><name>Creator</name></author></entry></feed>`), nil
	})

	rssSrc, err := st.CreateSource(store.SourceConfig{
		Name:    "Podcast RSS",
		Type:    "rss",
		Enabled: true,
		BaseURL: testBase + "/rss.xml",
	})
	if err != nil {
		t.Fatalf("CreateSource rss: %v", err)
	}
	feed := reg.Feed(context.Background(), FeedRequest{Source: rssSrc.ID})
	if len(feed.Items) != 1 || feed.Items[0].Kind != "music" || feed.Items[0].Title != "Ep 1" {
		t.Fatalf("unexpected RSS items: %+v", feed.Items)
	}

	atomSrc, err := st.CreateSource(store.SourceConfig{
		Name:    "Atom Channel",
		Type:    "rss",
		Enabled: true,
		BaseURL: testBase + "/atom.xml",
	})
	if err != nil {
		t.Fatalf("CreateSource atom: %v", err)
	}
	feed2 := reg.Feed(context.Background(), FeedRequest{Source: atomSrc.ID})
	if len(feed2.Items) != 1 || feed2.Items[0].Kind != "video" || feed2.Items[0].Artist != "Creator" {
		t.Fatalf("unexpected Atom items: %+v", feed2.Items)
	}

	if got := normalizeRSSURL("UC1234567890abcdef"); !strings.Contains(got, "channel_id=UC1234567890abcdef") {
		t.Fatalf("normalizeRSSURL failed: %s", got)
	}
}

func TestJSONFeedAndCrossSourceVIPFallback(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, filepath.Join(dir, "dl"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, s := range st.ListSources() {
		if s.ID != "netease" {
			s.Enabled = false
			_, _ = st.UpdateSource(s.ID, s)
		}
	}
	jf, err := st.CreateSource(store.SourceConfig{
		Name:    "Backup Music",
		Type:    "json_feed",
		Enabled: true,
		BaseURL: testBase + "/search?q={query}&page={page}",
	})
	if err != nil {
		t.Fatalf("CreateSource json_feed: %v", err)
	}

	reg := NewRegistry(st)
	reg.Runtime().BaseTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Host, "music.163.com"):
			return httpJSONResp(200, `{"code":200,"data":[{"url":"`+testBase+`/trial.mp3","type":"mp3","time":30000,"freeTrialInfo":{"start":0,"end":30}}]}`), nil
		case strings.HasPrefix(r.URL.Path, "/search"):
			return httpJSONResp(200, `{"items":[{"id":"bk1","kind":"music","title":"晴天","artist":"周杰伦","duration":269,"stream_url":"`+testBase+`/qingtian.mp3"}],"has_more":false}`), nil
		case strings.HasPrefix(r.URL.Path, "/qingtian.mp3"):
			return &http.Response{
				StatusCode: http.StatusPartialContent,
				Header:     http.Header{"Content-Type": []string{"audio/mpeg"}},
				Body:       io.NopCloser(strings.NewReader("ID3")),
			}, nil
		default:
			return httpJSONResp(404, `{}`), nil
		}
	})

	resolved, err := reg.ResolveMedia(context.Background(), ResolveRequest{
		Item: store.MediaItem{
			ID:         "netease:186016",
			SourceID:   "netease",
			SourceName: "网易云音乐",
			Kind:       "music",
			Title:      "晴天",
			Artist:     "周杰伦",
			Duration:   269,
			VIPOnly:    true,
		},
		Prefer: "audio",
	})
	if err != nil {
		t.Fatalf("ResolveMedia fallback failed: %v", err)
	}
	if !resolved.FallbackUsed || resolved.ResolvedSource != jf.Name {
		t.Fatalf("expected fallback to %s, got %+v", jf.Name, resolved)
	}
	if !strings.HasPrefix(resolved.StreamURL, "/api/media/stream/") {
		t.Fatalf("expected stream ticket URL, got %s", resolved.StreamURL)
	}
}

func TestTicketExpiryAndThumbSSRFGuard(t *testing.T) {
	rt := NewRuntime(nil)
	tk := rt.IssueTicket(&ResolvedStream{UpstreamURL: testBase + "/a.mp3", MimeType: "audio/mpeg"})
	if _, ok := rt.LookupTicket(tk.ID); !ok {
		t.Fatalf("expected valid ticket")
	}
	rt.ticketMu.Lock()
	expired := rt.tickets[tk.ID]
	expired.ExpiresAt = time.Now().Add(-1 * time.Minute)
	rt.tickets[tk.ID] = expired
	rt.ticketMu.Unlock()
	if _, ok := rt.LookupTicket(tk.ID); ok {
		t.Fatalf("expected expired ticket to be rejected")
	}

	if !IsBlockedThumbURL("http://" + "localhost:8080/x.png") {
		t.Fatalf("expected localhost blocked")
	}
	if !IsBlockedThumbURL("ftp" + "://invalid/a.png") {
		t.Fatalf("expected non-http scheme blocked")
	}
	if IsBlockedThumbURL(testBase + "/thumb.jpg") {
		t.Fatalf("expected public https image URL allowed")
	}
}

func TestPickBestYTDLPStreams(t *testing.T) {
	formats := []ytdlpFormat{
		{FormatID: "sb0", URL: testBase + "/sb.mhtml", Ext: "mhtml", Protocol: "mhtml", VCodec: "none", ACodec: "none"},
		{FormatID: "hls", URL: testBase + "/index.m3u8", Ext: "mp4", Protocol: "m3u8_native", VCodec: "avc1", ACodec: "mp4a", Height: 1080},
		{FormatID: "136", URL: testBase + "/720v.mp4", Ext: "mp4", Protocol: "https", VCodec: "avc1.4d401f", ACodec: "none", Height: 720},
		{FormatID: "18", URL: testBase + "/360.mp4", Ext: "mp4", Protocol: "https", VCodec: "avc1", ACodec: "mp4a", Height: 360, ABR: 96},
		{FormatID: "22", URL: testBase + "/720.mp4", Ext: "mp4", Protocol: "https", VCodec: "avc1", ACodec: "mp4a", Height: 720, ABR: 192},
		{FormatID: "140", URL: testBase + "/140.m4a", Ext: "m4a", Protocol: "https", VCodec: "none", ACodec: "mp4a", ABR: 128},
		{FormatID: "251", URL: testBase + "/251.webm", Ext: "webm", Protocol: "https", VCodec: "none", ACodec: "opus", ABR: 160},
	}

	gotAudio := pickBestYTDLPStreams(formats, true, 720)
	if gotAudio.Primary == nil || gotAudio.Primary.FormatID != "140" {
		t.Fatalf("expected format 140 (m4a) for audio, got %+v", gotAudio)
	}
	if mime := mimeForYTDLPFormat(*gotAudio.Primary, true); mime != "audio/mp4" {
		t.Fatalf("expected audio/mp4, got %s", mime)
	}

	// High-res muxed (720p) preferred as single stream when present
	gotVideo := pickBestYTDLPStreams(formats, false, 720)
	if gotVideo.Primary == nil || gotVideo.Primary.FormatID != "22" || gotVideo.Audio != nil {
		t.Fatalf("expected format 22 (720p muxed mp4) for video, got %+v", gotVideo)
	}

	// Separated DASH (no 720p muxed): should pair 720p avc1 video + 140 m4a audio
	dashOnly := []ytdlpFormat{formats[0], formats[1], formats[2], formats[5], formats[6]}
	gotDash := pickBestYTDLPStreams(dashOnly, false, 720)
	if gotDash.Primary == nil || gotDash.Primary.FormatID != "136" || gotDash.Audio == nil || gotDash.Audio.FormatID != "140" {
		t.Fatalf("expected DASH pair 136+140, got %+v", gotDash)
	}

	// Fallback when only 360p muxed mp4 exists
	onlyMuxed := []ytdlpFormat{formats[0], formats[1], formats[3]}
	gotFallbackAudio := pickBestYTDLPStreams(onlyMuxed, true, 720)
	if gotFallbackAudio.Primary == nil || gotFallbackAudio.Primary.FormatID != "18" {
		t.Fatalf("expected fallback to muxed format 18 for audio, got %+v", gotFallbackAudio)
	}
	gotFallbackVideo := pickBestYTDLPStreams(onlyMuxed, false, 720)
	if gotFallbackVideo.Primary == nil || gotFallbackVideo.Primary.FormatID != "18" {
		t.Fatalf("expected fallback to muxed format 18 for video, got %+v", gotFallbackVideo)
	}
}

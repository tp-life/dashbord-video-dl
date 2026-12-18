package sources

import (
	"context"
	"time"

	"dashbord-video-dl/internal/store"
)

// Adapter is the base interface implemented by every media source adapter.
type Adapter interface {
	Type() string
	CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult
}

// SearchAdapter supports searching videos, music, or artists.
type SearchAdapter interface {
	Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error)
}

// FeedAdapter supports browsing video/music recommendation feeds.
type FeedAdapter interface {
	FeedCategories(cfg store.SourceConfig) []FeedCategory
	FetchFeed(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req FeedRequest) (FeedPage, error)
}

// ArtistAdapter supports fetching tracks for a specific artist.
type ArtistAdapter interface {
	ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, artistID string, limit int) ([]store.MediaItem, error)
}

// RadioAdapter supports fetching random tracks for "随心听" radio mode.
type RadioAdapter interface {
	RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]store.MediaItem, error)
}

// StreamAdapter resolves a playable upstream media URL.
type StreamAdapter interface {
	ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem, prefer string) (*ResolvedStream, error)
}

// LyricAdapter fetches synchronized LRC lyrics for a music track.
type LyricAdapter interface {
	FetchLyrics(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item store.MediaItem) (string, error)
}

// HealthResult is returned by POST /api/sources/{id}/test.
type HealthResult struct {
	OK          bool   `json:"ok"`
	LatencyMS   int64  `json:"latency_ms"`
	Message     string `json:"message"`
	SampleCount int    `json:"sample_count,omitempty"`
}

// SearchRequest specifies parameters for unified search.
type SearchRequest struct {
	Query  string
	Kind   string // all | video | music | artist
	Source string // empty = all enabled sources
	Page   int
	Limit  int
}

// SearchPage is a single adapter's search output.
type SearchPage struct {
	Items   []store.MediaItem
	HasMore bool
}

// SourceError reports a non-fatal per-source failure during aggregation.
type SourceError struct {
	SourceID   string `json:"source_id"`
	SourceName string `json:"source_name"`
	Error      string `json:"error"`
}

// SearchResponse is returned by GET /api/search.
type SearchResponse struct {
	Items        []store.MediaItem `json:"items"`
	SourceErrors []SourceError     `json:"source_errors,omitempty"`
	HasMore      bool              `json:"has_more"`
}

// FeedCategory describes a selectable category/channel tab in the video feed.
type FeedCategory struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	SourceID string `json:"source_id,omitempty"`
}

// FeedRequest specifies parameters for GET /api/feed.
type FeedRequest struct {
	Source   string // "all" or source ID
	Category string
	Page     int
	Limit    int
	Refresh  bool
}

// FeedPage is a single adapter's feed output.
type FeedPage struct {
	Items   []store.MediaItem
	HasMore bool
}

// FeedResponse is returned by GET /api/feed.
type FeedResponse struct {
	Items        []store.MediaItem `json:"items"`
	Categories   []FeedCategory    `json:"categories"`
	SourceErrors []SourceError     `json:"source_errors,omitempty"`
	HasMore      bool              `json:"has_more"`
}

// RadioSeed parameterizes random radio generation.
type RadioSeed struct {
	Mode       string // all | source | local | artist
	SourceID   string
	Artist     string
	ExcludeIDs map[string]bool
	Limit      int
}

// ResolvedStream describes an upstream media stream ready to be proxied via a Stream Ticket.
type ResolvedStream struct {
	UpstreamURL      string
	AudioUpstreamURL string // optional companion audio stream for separated DASH video playback
	LocalTaskID      string // set when media is served from /api/tasks/{id}/stream
	Headers          map[string]string
	Proxy            string
	MimeType         string
	AudioMimeType    string
	Duration         int64
	VIPTrial         bool // true when upstream only returned a 30s VIP preview
}

// StreamTicket is a short-lived server-side token authorizing /api/media/stream/{ticket}.
type StreamTicket struct {
	ID          string
	UpstreamURL string
	Headers     map[string]string
	Proxy       string
	MimeType    string
	ExpiresAt   time.Time
}

// ResolveRequest is the JSON payload for POST /api/media/resolve.
type ResolveRequest struct {
	Item     store.MediaItem `json:"item"`
	Prefer   string          `json:"prefer,omitempty"`   // audio | video
	Fallback *bool           `json:"fallback,omitempty"` // default true for music
}

// ResolveResponse is returned by POST /api/media/resolve.
type ResolveResponse struct {
	StreamURL      string    `json:"stream_url"`
	AudioStreamURL string    `json:"audio_stream_url,omitempty"`
	MimeType       string    `json:"mime_type,omitempty"`
	AudioMimeType  string    `json:"audio_mime_type,omitempty"`
	FallbackUsed   bool      `json:"fallback_used,omitempty"`
	FallbackFrom   string    `json:"fallback_from,omitempty"`
	ResolvedSource string    `json:"resolved_source,omitempty"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
}

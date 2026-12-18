package sources

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"dashbord-video-dl/internal/store"
	"dashbord-video-dl/internal/ytdlp"
)

const (
	defaultUserAgent  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	ticketTTL         = 30 * time.Minute
	feedCacheTTL      = 3 * time.Minute
	streamCacheTTL    = 10 * time.Minute
	lyricsCacheTTL    = 30 * time.Minute
	ytdlpMaxConc      = 2
	maxUpstreamBytes  = 8 << 20
	maxThumbBytes     = 5 << 20
	defaultAPITimeout = 8 * time.Second
	ytdlpTimeout      = 25 * time.Second
)

type cacheEntry struct {
	val       any
	expiresAt time.Time
}

// Runtime provides shared HTTP clients, caching, yt-dlp execution limits, and stream tickets.
type Runtime struct {
	Store         *store.Store
	BaseTransport http.RoundTripper // optional override for tests

	ytdlpSem chan struct{}

	cacheMu sync.RWMutex
	cache   map[string]cacheEntry

	ticketMu sync.RWMutex
	tickets  map[string]StreamTicket
}

// NewRuntime initializes a Runtime bound to the given Store.
func NewRuntime(st *store.Store) *Runtime {
	return &Runtime{
		Store:    st,
		ytdlpSem: make(chan struct{}, ytdlpMaxConc),
		cache:    make(map[string]cacheEntry),
		tickets:  make(map[string]StreamTicket),
	}
}

// EffectiveProxy resolves the proxy URL for a source config ("direct" disables proxy).
func (rt *Runtime) EffectiveProxy(cfg store.SourceConfig) string {
	p := strings.TrimSpace(cfg.Proxy)
	if p == "direct" {
		return ""
	}
	if p != "" {
		return p
	}
	if rt.Store != nil {
		return strings.TrimSpace(rt.Store.Settings().Proxy)
	}
	return ""
}

// HTTPClientFor builds an *http.Client honoring per-source proxy and timeout settings.
func (rt *Runtime) HTTPClientFor(cfg store.SourceConfig, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultAPITimeout
	}
	if rt.BaseTransport != nil {
		return &http.Client{
			Transport: rt.BaseTransport,
			Timeout:   timeout,
		}
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   6 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	proxyStr := rt.EffectiveProxy(cfg)
	if strings.TrimSpace(cfg.Proxy) == "direct" {
		tr.Proxy = nil
	} else if proxyStr != "" {
		if pu, err := url.Parse(proxyStr); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

// DoRequest performs an HTTP request with source headers, cookies, and optional auth token.
func (rt *Runtime) DoRequest(ctx context.Context, cfg store.SourceConfig, method, rawURL string, headers map[string]string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	if rt.Store != nil {
		if ck := rt.Store.CookieHeaderForURL(rawURL, cfg.CookieKey); ck != "" {
			req.Header.Set("Cookie", ck)
		}
	}
	if cfg.Auth != nil && cfg.Auth.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Auth.Token)
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	client := rt.HTTPClientFor(cfg, defaultAPITimeout)
	return client.Do(req)
}

// DoBytes fetches a URL and returns its body bytes (capped at 8 MiB).
func (rt *Runtime) DoBytes(ctx context.Context, cfg store.SourceConfig, method, rawURL string, headers map[string]string, body io.Reader) ([]byte, int, error) {
	resp, err := rt.DoRequest(ctx, cfg, method, rawURL, headers, body)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBytes))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return b, resp.StatusCode, fmt.Errorf("上游返回 HTTP %d", resp.StatusCode)
	}
	return b, resp.StatusCode, nil
}

// DoJSON fetches a URL and unmarshals the JSON response into dst.
func (rt *Runtime) DoJSON(ctx context.Context, cfg store.SourceConfig, method, rawURL string, headers map[string]string, body io.Reader, dst any) error {
	b, _, err := rt.DoBytes(ctx, cfg, method, rawURL, headers, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// RunYTDLP runs yt-dlp with bounded concurrency (max 2) and returns stdout lines.
func (rt *Runtime) RunYTDLP(ctx context.Context, cfg store.SourceConfig, targetURL string, extraArgs ...string) ([]byte, error) {
	var stCfg store.Settings
	if rt.Store != nil {
		stCfg = rt.Store.Settings()
	}
	ytPath := ytdlp.ResolveBinary(stCfg.YTDLPPath, "yt-dlp")
	if ytPath == "" {
		return nil, errors.New("未检测到 yt-dlp，请先安装或在设置中配置路径")
	}

	select {
	case rt.ytdlpSem <- struct{}{}:
		defer func() { <-rt.ytdlpSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	args := make([]string, 0, len(extraArgs)+8)
	args = append(args, "--no-warnings")
	if proxy := rt.EffectiveProxy(cfg); proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	if rt.Store != nil && targetURL != "" {
		if cookiePath, _ := rt.Store.ResolveCookiePath(targetURL, cfg.CookieKey); cookiePath != "" {
			args = append(args, "--cookies", cookiePath)
		}
	}
	args = append(args, extraArgs...)

	cctx, cancel := context.WithTimeout(ctx, ytdlpTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, ytPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errTxt := strings.TrimSpace(stderr.String())
		if errTxt != "" {
			lines := strings.Split(errTxt, "\n")
			errTxt = strings.TrimSpace(lines[len(lines)-1])
		}
		if errTxt == "" {
			errTxt = err.Error()
		}
		return nil, fmt.Errorf("yt-dlp 执行失败: %s", errTxt)
	}
	return stdout.Bytes(), nil
}

// CacheGet retrieves a non-expired value from the in-memory TTL cache.
func (rt *Runtime) CacheGet(key string) (any, bool) {
	rt.cacheMu.RLock()
	ent, ok := rt.cache[key]
	rt.cacheMu.RUnlock()
	if !ok || time.Now().After(ent.expiresAt) {
		return nil, false
	}
	return ent.val, true
}

// CacheSet stores a value in the in-memory TTL cache.
func (rt *Runtime) CacheSet(key string, val any, ttl time.Duration) {
	rt.cacheMu.Lock()
	if len(rt.cache) > 512 {
		now := time.Now()
		for k, v := range rt.cache {
			if now.After(v.expiresAt) {
				delete(rt.cache, k)
			}
		}
	}
	rt.cache[key] = cacheEntry{val: val, expiresAt: time.Now().Add(ttl)}
	rt.cacheMu.Unlock()
}

// IssueTicket creates a short-lived stream ticket authorizing /api/media/stream/{ticket}.
func (rt *Runtime) IssueTicket(res *ResolvedStream) StreamTicket {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	hdrs := make(map[string]string, len(res.Headers))
	for k, v := range res.Headers {
		hdrs[k] = v
	}
	t := StreamTicket{
		ID:          id,
		UpstreamURL: res.UpstreamURL,
		Headers:     hdrs,
		Proxy:       res.Proxy,
		MimeType:    res.MimeType,
		ExpiresAt:   time.Now().UTC().Add(ticketTTL),
	}
	rt.ticketMu.Lock()
	now := time.Now().UTC()
	if len(rt.tickets) > 256 {
		for k, v := range rt.tickets {
			if now.After(v.ExpiresAt) {
				delete(rt.tickets, k)
			}
		}
	}
	rt.tickets[id] = t
	rt.ticketMu.Unlock()
	return t
}

// LookupTicket retrieves a valid, non-expired stream ticket.
func (rt *Runtime) LookupTicket(id string) (StreamTicket, bool) {
	rt.ticketMu.RLock()
	t, ok := rt.tickets[id]
	rt.ticketMu.RUnlock()
	if !ok || time.Now().UTC().After(t.ExpiresAt) {
		return StreamTicket{}, false
	}
	return t, true
}

// IsBlockedThumbURL rejects non-http(s) URLs and private/loopback/link-local targets (SSRF guard).
func IsBlockedThumbURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isPrivateIP(ip)
	}
	return false
}

func isPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	return false
}

// ProbeStreamURL verifies that an upstream stream URL responds with 200 or 206.
func (rt *Runtime) ProbeStreamURL(ctx context.Context, cfg store.SourceConfig, res *ResolvedStream) bool {
	if res == nil {
		return false
	}
	if res.LocalTaskID != "" {
		return true
	}
	if res.UpstreamURL == "" {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hdrs := map[string]string{"Range": "bytes=0-1"}
	for k, v := range res.Headers {
		hdrs[k] = v
	}
	resp, err := rt.DoRequest(pctx, cfg, http.MethodGet, res.UpstreamURL, hdrs, nil)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 16)
	return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent
}

package ytdlp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dashbord-video-dl/internal/store"
)

// ToolInfo reports the availability and version of an external binary.
type ToolInfo struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ToolsStatus reports both yt-dlp and ffmpeg status.
type ToolsStatus struct {
	YTDLP  ToolInfo `json:"ytdlp"`
	FFmpeg ToolInfo `json:"ffmpeg"`
}

// FormatOption is one selectable stream returned by Probe.
type FormatOption struct {
	FormatID   string  `json:"format_id"`
	Ext        string  `json:"ext"`
	Resolution string  `json:"resolution,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	FPS        float64 `json:"fps,omitempty"`
	VCodec     string  `json:"vcodec,omitempty"`
	ACodec     string  `json:"acodec,omitempty"`
	ABR        float64 `json:"abr,omitempty"`
	TBR        float64 `json:"tbr,omitempty"`
	Filesize   int64   `json:"filesize,omitempty"`
	HasVideo   bool    `json:"has_video"`
	HasAudio   bool    `json:"has_audio"`
	Note       string  `json:"note,omitempty"`
}

// SubtitleOption describes an available subtitle language.
type SubtitleOption struct {
	Lang string `json:"lang"`
	Name string `json:"name,omitempty"`
	Auto bool   `json:"auto,omitempty"`
}

// ProbeResult is the normalized metadata returned for a video URL.
type ProbeResult struct {
	URL           string           `json:"url"`
	Title         string           `json:"title"`
	Uploader      string           `json:"uploader,omitempty"`
	Duration      int64            `json:"duration,omitempty"`
	Thumbnail     string           `json:"thumbnail,omitempty"`
	Extractor     string           `json:"extractor,omitempty"`
	Description   string           `json:"description,omitempty"`
	CookieMatched string           `json:"cookie_matched,omitempty"`
	VideoFormats  []FormatOption   `json:"video_formats"`
	AudioFormats  []FormatOption   `json:"audio_formats"`
	Subtitles     []SubtitleOption `json:"subtitles"`
}

// ValidateURL ensures only http/https URLs are passed to yt-dlp.
func ValidateURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: 请输入视频链接", store.ErrInvalidInput)
	}
	if strings.HasPrefix(raw, "-") {
		return "", fmt.Errorf("%w: 链接格式无效", store.ErrInvalidInput)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: 仅支持 http/https 链接", store.ErrInvalidInput)
	}
	return raw, nil
}

// ResolveBinary finds a tool from explicit override, PATH, or common user bin locations.
func ResolveBinary(override, name string) string {
	if override = strings.TrimSpace(override); override != "" {
		if strings.HasPrefix(override, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				override = filepath.Join(home, override[2:])
			}
		}
		if st, err := os.Stat(override); err == nil && !st.IsDir() {
			return override
		}
		if p, err := exec.LookPath(override); err == nil {
			return p
		}
		return ""
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	// Fallback paths common under systemd/launchd where PATH may be minimal.
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, ".local", "bin", name),
		"/usr/local/bin/" + name,
		"/opt/homebrew/bin/" + name,
		"/usr/bin/" + name,
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// CheckTools inspects installed yt-dlp and ffmpeg binaries.
func CheckTools(ctx context.Context, cfg store.Settings) ToolsStatus {
	var out ToolsStatus

	ytPath := ResolveBinary(cfg.YTDLPPath, "yt-dlp")
	if ytPath != "" {
		out.YTDLP.Installed = true
		out.YTDLP.Path = ytPath
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		b, err := exec.CommandContext(cctx, ytPath, "--version").CombinedOutput()
		cancel()
		if err != nil {
			out.YTDLP.Error = strings.TrimSpace(string(b))
			if out.YTDLP.Error == "" {
				out.YTDLP.Error = err.Error()
			}
		} else {
			out.YTDLP.Version = strings.TrimSpace(string(b))
		}
	}

	ffPath := ResolveBinary(cfg.FFmpegPath, "ffmpeg")
	if ffPath != "" {
		out.FFmpeg.Installed = true
		out.FFmpeg.Path = ffPath
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		b, err := exec.CommandContext(cctx, ffPath, "-version").CombinedOutput()
		cancel()
		if err != nil {
			out.FFmpeg.Error = err.Error()
		} else {
			first := strings.SplitN(strings.TrimSpace(string(b)), "\n", 2)[0]
			out.FFmpeg.Version = strings.TrimPrefix(first, "ffmpeg version ")
			if idx := strings.Index(out.FFmpeg.Version, " Copyright"); idx > 0 {
				out.FFmpeg.Version = strings.TrimSpace(out.FFmpeg.Version[:idx])
			}
		}
	}
	return out
}

// UpdateYTDLP runs `yt-dlp -U` and returns its output.
func UpdateYTDLP(ctx context.Context, cfg store.Settings) (string, ToolsStatus, error) {
	ytPath := ResolveBinary(cfg.YTDLPPath, "yt-dlp")
	if ytPath == "" {
		return "", CheckTools(ctx, cfg), errors.New("未找到 yt-dlp 可执行文件")
	}
	args := []string{"-U"}
	if cfg.Proxy != "" {
		args = append(args, "--proxy", cfg.Proxy)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, ytPath, args...)
	b, err := cmd.CombinedOutput()
	out := strings.TrimSpace(string(b))
	status := CheckTools(ctx, cfg)
	if err != nil {
		return out, status, fmt.Errorf("yt-dlp 更新退出异常: %v", err)
	}
	return out, status, nil
}

// Probe runs yt-dlp metadata extraction without downloading media.
func Probe(ctx context.Context, st *store.Store, rawURL, cookieKey string) (*ProbeResult, error) {
	u, err := ValidateURL(rawURL)
	if err != nil {
		return nil, err
	}
	cfg := st.Settings()
	ytPath := ResolveBinary(cfg.YTDLPPath, "yt-dlp")
	if ytPath == "" {
		return nil, errors.New("未找到 yt-dlp，请先安装或在设置中指定路径")
	}

	args := []string{
		"--dump-single-json",
		"--no-playlist",
		"--no-warnings",
		"--skip-download",
	}
	if cfg.Proxy != "" {
		args = append(args, "--proxy", cfg.Proxy)
	}
	cookiePath, matchedKey := st.ResolveCookiePath(u, cookieKey)
	if cookiePath != "" {
		args = append(args, "--cookies", cookiePath)
	}
	args = append(args, "--", u)

	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, ytPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := firstErrLine(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("解析链接失败: %s", msg)
	}

	res, err := parseProbeJSON(stdout.Bytes(), u)
	if err != nil {
		return nil, err
	}
	res.CookieMatched = matchedKey
	return res, nil
}

type rawProbe struct {
	Title       string `json:"title"`
	Uploader    string `json:"uploader"`
	Channel     string `json:"channel"`
	Duration    any    `json:"duration"`
	Thumbnail   string `json:"thumbnail"`
	Extractor   string `json:"extractor_key"`
	Extractor2  string `json:"extractor"`
	WebpageURL  string `json:"webpage_url"`
	Description string `json:"description"`
	Formats     []struct {
		FormatID       string  `json:"format_id"`
		Ext            string  `json:"ext"`
		Width          int     `json:"width"`
		Height         int     `json:"height"`
		FPS            float64 `json:"fps"`
		VCodec         string  `json:"vcodec"`
		ACodec         string  `json:"acodec"`
		ABR            float64 `json:"abr"`
		TBR            float64 `json:"tbr"`
		Filesize       int64   `json:"filesize"`
		FilesizeApprox int64   `json:"filesize_approx"`
		FormatNote     string  `json:"format_note"`
		Resolution     string  `json:"resolution"`
	} `json:"formats"`
	Subtitles map[string][]struct {
		Name string `json:"name"`
	} `json:"subtitles"`
	AutoCaptions map[string][]struct {
		Name string `json:"name"`
	} `json:"automatic_captions"`
}

func parseProbeJSON(raw []byte, fallbackURL string) (*ProbeResult, error) {
	var p rawProbe
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("解析 yt-dlp JSON 失败: %w", err)
	}
	uploader := p.Uploader
	if uploader == "" {
		uploader = p.Channel
	}
	ext := p.Extractor
	if ext == "" {
		ext = p.Extractor2
	}
	webURL := p.WebpageURL
	if webURL == "" {
		webURL = fallbackURL
	}
	desc := strings.TrimSpace(p.Description)
	if len([]rune(desc)) > 240 {
		desc = string([]rune(desc)[:240]) + "…"
	}

	var videos, audios []FormatOption
	for _, f := range p.Formats {
		if f.FormatID == "" || f.Ext == "mhtml" {
			continue
		}
		hasV := f.VCodec != "" && f.VCodec != "none"
		hasA := f.ACodec != "" && f.ACodec != "none"
		if !hasV && !hasA {
			continue
		}
		sz := f.Filesize
		if sz == 0 {
			sz = f.FilesizeApprox
		}
		res := f.Resolution
		if res == "" && f.Width > 0 && f.Height > 0 {
			res = fmt.Sprintf("%dx%d", f.Width, f.Height)
		}
		opt := FormatOption{
			FormatID:   f.FormatID,
			Ext:        f.Ext,
			Resolution: res,
			Width:      f.Width,
			Height:     f.Height,
			FPS:        f.FPS,
			VCodec:     cleanCodec(f.VCodec),
			ACodec:     cleanCodec(f.ACodec),
			ABR:        f.ABR,
			TBR:        f.TBR,
			Filesize:   sz,
			HasVideo:   hasV,
			HasAudio:   hasA,
			Note:       f.FormatNote,
		}
		if hasV {
			videos = append(videos, opt)
		} else if hasA {
			audios = append(audios, opt)
		}
	}

	sort.Slice(videos, func(i, j int) bool {
		if videos[i].Height != videos[j].Height {
			return videos[i].Height > videos[j].Height
		}
		if videos[i].FPS != videos[j].FPS {
			return videos[i].FPS > videos[j].FPS
		}
		return videos[i].TBR > videos[j].TBR
	})
	sort.Slice(audios, func(i, j int) bool {
		if audios[i].ABR != audios[j].ABR {
			return audios[i].ABR > audios[j].ABR
		}
		return audios[i].TBR > audios[j].TBR
	})

	// Deduplicate noisy identical video formats; keep top 24.
	if len(videos) > 24 {
		videos = videos[:24]
	}
	if len(audios) > 12 {
		audios = audios[:12]
	}

	var subs []SubtitleOption
	seenSub := map[string]bool{}
	for lang, tracks := range p.Subtitles {
		if lang == "live_chat" {
			continue
		}
		name := ""
		if len(tracks) > 0 {
			name = tracks[0].Name
		}
		subs = append(subs, SubtitleOption{Lang: lang, Name: name, Auto: false})
		seenSub[lang] = true
	}
	for lang, tracks := range p.AutoCaptions {
		if seenSub[lang] || lang == "live_chat" {
			continue
		}
		name := ""
		if len(tracks) > 0 {
			name = tracks[0].Name
		}
		subs = append(subs, SubtitleOption{Lang: lang, Name: name, Auto: true})
	}
	sort.Slice(subs, func(i, j int) bool {
		if subs[i].Auto != subs[j].Auto {
			return !subs[i].Auto
		}
		return subs[i].Lang < subs[j].Lang
	})
	if len(subs) > 30 {
		subs = subs[:30]
	}

	return &ProbeResult{
		URL:          webURL,
		Title:        p.Title,
		Uploader:     uploader,
		Duration:     toInt64(p.Duration),
		Thumbnail:    p.Thumbnail,
		Extractor:    ext,
		Description:  desc,
		VideoFormats: videos,
		AudioFormats: audios,
		Subtitles:    subs,
	}, nil
}

func cleanCodec(c string) string {
	if c == "" || c == "none" {
		return ""
	}
	if i := strings.IndexByte(c, '.'); i > 0 {
		return c[:i]
	}
	return c
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return int64(f)
	default:
		return 0
	}
}

func firstErrLine(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "ERROR:") {
			return strings.TrimSpace(strings.TrimPrefix(l, "ERROR:"))
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

// BuildDownloadArgs constructs the safe argument vector (never invoked via shell) for yt-dlp.
func BuildDownloadArgs(task store.Task, cfg store.Settings, outDir, cookiePath, ffmpegPath string) []string {
	hasFFmpeg := ffmpegPath != ""
	args := []string{
		"--newline",
		"--no-playlist",
		"--continue",
		"--no-colors",
		"--progress-template",
		"download:VDL_PROG|%(progress.status)s|%(progress._percent_str)s|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress.fragment_index)s|%(progress.fragment_count)s",
		"--print", `before_dl:VDL_META|{"title":%(title|null)j,"uploader":%(uploader|null)j,"duration":%(duration|0)j,"extractor":%(extractor_key|null)j,"thumbnail":%(thumbnail|null)j}`,
		"--print", "after_move:VDL_FILE|%(filepath)s",
		// --print implies --quiet (and can imply --simulate); explicitly re-enable progress & download.
		"--no-quiet",
		"--progress",
		"--no-simulate",
		"-P", outDir,
		"-o", cfg.FilenameTemplate,
	}

	if hasFFmpeg {
		args = append(args, "--ffmpeg-location", ffmpegPath)
	}
	if cfg.Proxy != "" {
		args = append(args, "--proxy", cfg.Proxy)
	}
	if cfg.RateLimit != "" {
		args = append(args, "--limit-rate", cfg.RateLimit)
	}
	if cookiePath != "" {
		args = append(args, "--cookies", cookiePath)
	}

	audioOnly := task.AudioOnly || task.Quality == "audio"
	container := task.Container
	if container == "" {
		container = cfg.DefaultContainer
	}
	audioFmt := task.AudioFormat
	if audioFmt == "" {
		audioFmt = cfg.AudioFormat
	}

	if audioOnly {
		if task.FormatID != "" {
			args = append(args, "-f", task.FormatID)
		} else {
			args = append(args, "-f", "bestaudio/best")
		}
		if hasFFmpeg {
			args = append(args, "-x", "--audio-format", audioFmt)
		}
	} else {
		formatExpr := buildVideoFormatSelector(task.FormatID, task.Quality, cfg.DefaultQuality, hasFFmpeg)
		args = append(args, "-f", formatExpr)
		if hasFFmpeg && (container == "mp4" || container == "mkv" || container == "webm") {
			args = append(args, "--merge-output-format", container)
		}
	}

	subLangs := strings.TrimSpace(task.SubLangs)
	if subLangs == "" {
		subLangs = cfg.SubLangs
	}
	embedSubs := task.EmbedSubs || cfg.EmbedSubs
	if (embedSubs || cfg.WriteSubs) && subLangs != "" {
		args = append(args, "--write-subs", "--write-auto-subs", "--sub-langs", subLangs)
		if embedSubs && hasFFmpeg && !audioOnly {
			args = append(args, "--embed-subs")
		}
	}

	if cfg.EmbedMetadata && hasFFmpeg {
		args = append(args, "--embed-metadata")
	}
	if cfg.EmbedThumbnail && hasFFmpeg {
		if audioOnly {
			if audioFmt == "m4a" || audioFmt == "mp3" || audioFmt == "opus" || audioFmt == "flac" {
				args = append(args, "--embed-thumbnail")
			}
		} else if container == "mp4" || container == "mkv" {
			args = append(args, "--embed-thumbnail")
		}
	}

	args = append(args, "--", task.URL)
	return args
}

var safeFormatIDRe = regexp.MustCompile(`^[A-Za-z0-9_+./-]{1,64}$`)

func buildVideoFormatSelector(formatID, quality, defaultQuality string, hasFFmpeg bool) string {
	formatID = strings.TrimSpace(formatID)
	if formatID != "" && safeFormatIDRe.MatchString(formatID) {
		if strings.Contains(formatID, "+") || !hasFFmpeg {
			return formatID
		}
		return formatID + "+bestaudio/best/" + formatID
	}
	q := quality
	if q == "" {
		q = defaultQuality
	}
	if !hasFFmpeg {
		switch q {
		case "2160p":
			return "b[height<=2160]/b"
		case "1080p":
			return "b[height<=1080]/b"
		case "720p":
			return "b[height<=720]/b"
		case "480p":
			return "b[height<=480]/b"
		default:
			return "b"
		}
	}
	switch q {
	case "2160p":
		return "bv*[height<=2160]+ba/b[height<=2160]/b"
	case "1080p":
		return "bv*[height<=1080]+ba/b[height<=1080]/b"
	case "720p":
		return "bv*[height<=720]+ba/b[height<=720]/b"
	case "480p":
		return "bv*[height<=480]+ba/b[height<=480]/b"
	default:
		return "bv*+ba/b"
	}
}

// ProgressUpdate represents one parsed line from yt-dlp output.
type ProgressUpdate struct {
	Status          string
	Percent         float64
	DownloadedBytes int64
	TotalBytes      int64
	Speed           string
	ETA             string
}

// MetaUpdate holds metadata emitted by yt-dlp before downloading starts.
type MetaUpdate struct {
	Title     string
	Uploader  string
	Duration  int64
	Extractor string
	Thumbnail string
}

// ParseProgressLine parses a VDL_PROG line.
func ParseProgressLine(line string) (ProgressUpdate, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "VDL_PROG|") {
		return ProgressUpdate{}, false
	}
	parts := strings.Split(line, "|")
	if len(parts) < 8 {
		return ProgressUpdate{}, false
	}
	pctStr := strings.TrimSpace(parts[2])
	pctStr = strings.TrimSpace(strings.TrimPrefix(pctStr, "~"))
	pctStr = strings.TrimSpace(strings.TrimSuffix(pctStr, "%"))
	pct, pctErr := strconv.ParseFloat(pctStr, 64)
	dl := parseOptInt(parts[3])
	tot := parseOptInt(parts[4])
	if tot == 0 {
		tot = parseOptInt(parts[5])
	}
	if pctErr != nil || (pct == 0 && dl > 0) {
		if dl > 0 && tot > 0 {
			pct = float64(dl) * 100 / float64(tot)
		} else if len(parts) >= 10 {
			fragIdx := parseOptInt(parts[8])
			fragCnt := parseOptInt(parts[9])
			if fragIdx > 0 && fragCnt > 0 {
				pct = float64(fragIdx) * 100 / float64(fragCnt)
			}
		}
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return ProgressUpdate{
		Status:          strings.TrimSpace(parts[1]),
		Percent:         pct,
		DownloadedBytes: dl,
		TotalBytes:      tot,
		Speed:           cleanNA(parts[6]),
		ETA:             cleanNA(parts[7]),
	}, true
}

// ParseMetaLine parses a VDL_META JSON line.
func ParseMetaLine(line string) (MetaUpdate, bool) {
	if !strings.HasPrefix(line, "VDL_META|") {
		return MetaUpdate{}, false
	}
	raw := strings.TrimPrefix(line, "VDL_META|")
	var m struct {
		Title     string `json:"title"`
		Uploader  string `json:"uploader"`
		Duration  any    `json:"duration"`
		Extractor string `json:"extractor"`
		Thumbnail string `json:"thumbnail"`
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return MetaUpdate{}, false
	}
	return MetaUpdate{
		Title:     cleanNA(m.Title),
		Uploader:  cleanNA(m.Uploader),
		Duration:  toInt64(m.Duration),
		Extractor: cleanNA(m.Extractor),
		Thumbnail: cleanNA(m.Thumbnail),
	}, true
}

func parseOptInt(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" || s == "NA" || s == "None" {
		return 0
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(f)
	}
	return 0
}

func cleanNA(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "NA" || s == "N/A" || s == "None" || strings.HasPrefix(s, "Unknown") {
		return ""
	}
	return s
}

func runCommandWithLines(ctx context.Context, bin string, args []string, onLine func(string)) error {
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")
	// Own process group so cancelling kills yt-dlp and any spawned ffmpeg child cleanly.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return err
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				}
			}
		case <-done:
		}
	}()

	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			onLine(sc.Text())
		}
	}()

	waitErr := cmd.Wait()
	close(done)
	_ = pw.Close()
	<-scanDone
	_ = pr.Close()
	return waitErr
}

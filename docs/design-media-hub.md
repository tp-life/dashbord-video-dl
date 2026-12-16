# Dashbord 影音中心（`video-dl` 扩展）设计文档

> **版本**：v0.2 规划稿  
> **状态**：设计已确认  
> **约束**：保持零第三方 Go 依赖（Go 1.24 标准库）、零构建原生 ESM 前端（`go:embed ui`）、外部工具仍仅依赖 `yt-dlp` + `ffmpeg`；连接器 `id` 保持 `video-dl` 以完全兼容已有 Dashbord 部署。

---

## 1. 背景与目标

当前 `dashbord-video-dl` 定位为“粘贴链接 → 解析画质 → 队列下载 → 本地媒体库预览”的独立 Dashbord 外部连接器。本次扩展将其升级为 **「影音中心」**，在完整保留原有下载器能力的基础上，新增四大核心模块：

1. **统一搜索音乐与视频**：支持全局智能顶栏（输关键词搜索，贴链接解析/下载），跨多数据源并发检索视频、音乐、歌手与本地媒体库。
2. **音乐播放中心**：支持随心听/随机电台、指定歌手连播/随机播、指定歌曲点播、跨源自动回退、同步 LRC 歌词、收藏与自建歌单；提供跨 Dashbord 页面不断流的全局音频引擎，并与阅读模块等其他音视频源自动互斥避让。
3. **多平台视频推荐流**：支持多平台聚合流与按源/分类切换，页内原生 `<video>` 秒开播放，随时一键下载高清到本地或先缓存后播。
4. **数据源管理**：内置 6 个开箱即用数据源（含本地媒体库），并支持新增 4 类标准协议自定义数据源，支持启停、优先级排序、参数配置与连通性检测。

---

## 2. 系统总体架构

### 2.1 模块分层

```mermaid
flowchart TB
    subgraph Host["Dashbord 宿主"]
        Page["主页面（6 栏导航 + 顶栏 + 底栏播放器）"]
        Dock["右侧栏（快捷下载 + 迷你音乐播放器）"]
        W1["Widget: 最近下载"]
        W2["Widget: 迷你音乐"]
        Cmd["⌘K 命令面板"]
        OtherMod["其他模块（如阅读模块博客音视频）"]
    end

    subgraph UI["原生 ESM 前端（cmd/video-dl/ui/）"]
        Index["index.js 入口与路由状态"]
        Player["player.js 全局单例音频引擎 + 跨模块互斥"]
        Views["views/（feed / search / music / queue / library / sources / settings）"]
    end

    subgraph Server["Go HTTP / SSE 服务（internal/server）"]
        API["REST API + SSE 事件推送"]
        Proxy["流代理 /api/media/stream（8 MiB 206 分片）"]
    end

    subgraph Core["核心业务层"]
        Sources["internal/sources（数据源注册表 / 适配器 / 聚合 / 跨源回退 / 缓存）"]
        YTDLP["internal/ytdlp（下载队列 / Probe / 搜索与流解析辅助）"]
        Store["internal/store（tasks / settings / cookies / sources / music）"]
    end

    Page & Dock & W1 & W2 & Cmd --> Index
    OtherMod -.->|全局 play 捕获通知暂停| Player
    Index --> Player
    Index --> Views
    Views & Player -->|ctx.connector.fetch| API
    Player & Views -->|<audio>/<video> src| Proxy
    API --> Sources & YTDLP & Store
    Proxy --> Sources & Store
    Sources --> YTDLP & Store
```

### 2.2 关键架构原则

- **在线流式播放为主 + 一键下载到本地 + 兼容本地媒体库**：搜索与推荐结果均可直接页内播放；任意音视频条目一键加入 `yt-dlp` 下载队列；已下载文件作为“本地媒体库”数据源无缝参与搜索与音乐歌单混排。
- **绕开 Dashbord 代理体积上限**：Dashbord 反向代理对非附件响应存在 64 MiB 上限。所有在线音视频流代理均复用现有 `handleStreamFile` 的 **8 MiB `206 Partial Content` 分片透传** 策略。
- **不引入重型转码**：在线视频播放优先选取可直播单流（MP4 / WebM）以实现秒开与低 CPU 占用；1080p+/4K 音画分离 DASH 流引导使用「一键下载到本地」或「先缓存后播放」。
- **零第三方 Go 依赖**：HTTP 请求、RSS/Atom 解析（`encoding/xml`）、JSON 编解码、HMAC 签名（`crypto/hmac` + `crypto/sha256`）均使用 Go 标准库实现。

---

## 3. Dashbord 集成与 Manifest 变更

更新 [internal/server/server.go](file:///home/tp/Work/dashbord-video-dl/internal/server/server.go) 中的 `Manifest()`：

- `id`：保持 `"video-dl"`（保证存量用户的连接器配置与路由 `/api/x/video-dl/...` 无缝升级）。
- `name`：更新为 `"影音中心"`。
- `version`：升级至 `"0.2.0"`。
- `contributes.page`：`title: "影音中心"`，`sub: "发现 · 搜索 · 音乐 · 下载队列"`。
- `contributes.right_dock`：`title: "影音中心"`，`persistent: true`（保证侧栏迷你音乐播放器常驻）。
- `contributes.widgets`：
  1. `id: "recent"`：保留原有「最近下载」组件。
  2. `id: "music"`（新增）：「迷你音乐」工作台组件（`default_span: 4`，`allow_side: true`），展示当前曲目/封面/进度、播停/切歌、一键“随心听”。
- `⌘K` 命令扩展：
  - 打开推荐流 / 搜索 / 音乐中心 / 下载队列 / 媒体库 / 数据源与设置
  - 音乐快捷操作：随机播放音乐（随心听）、播放/暂停当前音乐、下一首、上一首

---

## 4. 数据模型与持久化设计（`internal/store`）

继续沿用 `~/.dashbord-video-dl/`（`VDL_DATA_DIR`）目录与 `writeAtomic`（`0600` 权限）持久化，不引入 SQLite/外部数据库，新增两个 JSON 存储文件：

| 文件路径 | 职责 | 权限 |
| --- | --- | --- |
| `tasks.json` | 原有下载任务与已完成媒体库（不变） | `0600` |
| `settings.json` | 原有下载/代理/工具设置，新增默认播放与缓存选项 | `0600` |
| `cookies/*.txt` | 原有按域名隔离的 Netscape Cookies（供下载与数据源复用） | `0600` |
| `sources.json` | **新增**：内置与自定义数据源配置、启停状态、优先级顺序 | `0600` |
| `music.json` | **新增**：收藏曲目、自建歌单、播放历史、最近随心听配置 | `0600` |

### 4.1 数据源模型（`SourceConfig`）

```go
type SourceConfig struct {
    ID           string            `json:"id"`                      // 内置源固定 ID（如 "bilibili"），自定义源为 "custom_<rand>"
    Name         string            `json:"name"`                    // 显示名称
    Type         string            `json:"type"`                    // bilibili | youtube | netease | meting | soundcloud | local | custom_meting | custom_netease | subsonic | rss | json_feed
    Builtin      bool              `json:"builtin"`                 // 内置源不可删除，仅可禁用/编辑参数/重置默认
    Enabled      bool              `json:"enabled"`                 // 是否启用
    Priority     int               `json:"priority"`                // 越小优先级越高（决定聚合排序与跨源回退顺序）
    Capabilities []string          `json:"capabilities"`            // video_search | music_search | video_feed | music_feed | artist | lyrics
    BaseURL      string            `json:"base_url,omitempty"`      // 上游 API / Subsonic / RSS / JSON 端点地址
    Proxy        string            `json:"proxy,omitempty"`         // 留空继承全局 settings.Proxy；"direct" 强制直连
    CookieKey    string            `json:"cookie_key,omitempty"`    // 绑定 cookies/ 中的配置名；留空按域名自动匹配；"none" 禁用
    Auth         *SourceAuth       `json:"auth,omitempty"`          // Subsonic 用户名密码或 Bearer Token（对外 API 脱敏返回 has_secret）
    Options      map[string]string `json:"options,omitempty"`       // 扩展参数（如 B站默认分区、YouTube 主题/地区、Meting provider=tencent/kugou、频道列表）
    CreatedAt    time.Time         `json:"created_at"`
    UpdatedAt    time.Time         `json:"updated_at"`
}

type SourceAuth struct {
    Username string `json:"username,omitempty"`
    Password string `json:"password,omitempty"`
    Token    string `json:"token,omitempty"`
}
```

**初始化与升级策略**：首次启动或升级时，若 `sources.json` 中缺少某个内置源 ID，自动按默认模板补齐且不覆盖用户已修改项；提供“恢复默认参数”接口重置单个内置源。

### 4.2 统一媒体条目模型（`MediaItem`）

搜索结果、推荐流条目、歌手曲目、歌单条目与播放队列统一使用规范化结构：

```go
type MediaItem struct {
    ID           string   `json:"id"`                      // 全局唯一键："{source_id}:{raw_id}"
    SourceID     string   `json:"source_id"`               // 数据源 ID
    SourceName   string   `json:"source_name"`             // 数据源展示名
    Kind         string   `json:"kind"`                    // video | music | artist
    Title        string   `json:"title"`                   // 标题 / 歌名 / 歌手名
    Artist       string   `json:"artist,omitempty"`        // 歌手 / UP主 / 频道名
    ArtistID     string   `json:"artist_id,omitempty"`     // 用于点击进入歌手页
    Album        string   `json:"album,omitempty"`         // 专辑名（音乐）
    Cover        string   `json:"cover,omitempty"`         // 封面 URL（可走图片防盗链代理）
    Duration     int64    `json:"duration,omitempty"`      // 秒
    WebURL       string   `json:"web_url,omitempty"`       // 原站链接（可用于 yt-dlp 下载或外链打开）
    Playable     bool     `json:"playable"`                // 是否可直接解析播放
    VIPOnly      bool     `json:"vip_only,omitempty"`      // 标记试听/VIP，触发跨源回退
    ViewCount    int64    `json:"view_count,omitempty"`    // 播放量（视频推荐流展示）
    PublishedAt  string   `json:"published_at,omitempty"`  // 发布时间文本或 ISO8601
    Category     string   `json:"category,omitempty"`      // 分区 / 分类标签
    LocalTaskID  string   `json:"local_task_id,omitempty"` // 若来自本地媒体库，对应 task.ID
    Tags         []string `json:"tags,omitempty"`
}
```

### 4.3 音乐库模型（`music.json`）

```go
type MusicLibrary struct {
    Favorites []MediaItem `json:"favorites"` // 收藏曲目（最新在前）
    Playlists []Playlist  `json:"playlists"` // 自定义歌单（可混合在线源与本地音频）
    History   []PlayEntry `json:"history"`   // 最近播放记录（上限 200 条，去重前置）
}

type Playlist struct {
    ID        string      `json:"id"`
    Name      string      `json:"name"`
    Cover     string      `json:"cover,omitempty"`
    Items     []MediaItem `json:"items"`
    CreatedAt time.Time   `json:"created_at"`
    UpdatedAt time.Time   `json:"updated_at"`
}

type PlayEntry struct {
    Item     MediaItem `json:"item"`
    PlayedAt time.Time `json:"played_at"`
}
```

---

## 5. 数据源体系与适配器设计（`internal/sources`）

### 5.1 统一适配器接口

每个数据源类型实现一组按需组合的 Go 接口，由 `Registry` 统一调度与并发聚合：

```go
type Adapter interface {
    Type() string
    CheckHealth(ctx context.Context, cfg store.SourceConfig, rt *Runtime) HealthResult
}

type SearchAdapter interface {
    Search(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req SearchRequest) (SearchPage, error)
}

type FeedAdapter interface {
    FeedCategories(cfg store.SourceConfig) []FeedCategory
    FetchFeed(ctx context.Context, cfg store.SourceConfig, rt *Runtime, req FeedRequest) (FeedPage, error)
}

type ArtistAdapter interface {
    ArtistTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, artistQuery, artistID string, limit int) ([]MediaItem, error)
}

type RadioAdapter interface {
    RandomTracks(ctx context.Context, cfg store.SourceConfig, rt *Runtime, seed RadioSeed) ([]MediaItem, error)
}

type StreamAdapter interface {
    ResolveStream(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item MediaItem, prefer string) (*ResolvedStream, error)
}

type LyricAdapter interface {
    FetchLyrics(ctx context.Context, cfg store.SourceConfig, rt *Runtime, item MediaItem) (string, error) // 返回 LRC 文本
}
```

`Runtime` 封装公共能力：按源配置的 `*http.Client`（自动注入代理、Cookie、超时）、`yt-dlp` 调用器、`store.Store` 引用、以及内存 TTL 缓存（防止刷新/翻页频繁冲击上游）。

### 5.2 六大内置数据源规格

| 内置 ID | 名称 | 支持能力 | 数据获取与解析策略 |
| --- | --- | --- | --- |
| `bilibili` | Bilibili | 视频搜索、视频推荐流、音乐搜索、流解析 | 推荐流支持「综合热门 / 排行榜 / 分区 / 个性化推荐（有 `bilibili.com` Cookie 时调用首页推荐接口，无 Cookie 降级热门）」；搜索走 B站公开搜索接口（携带 WBI/buvid 签名与 Cookie）；在线播放优先解析单流 `durl`（或通过 `yt-dlp -f "b[ext=mp4]/b"`），音乐区音频解析 `bestaudio`。 |
| `youtube` | YouTube / YT Music | 视频搜索、视频推荐流、音乐搜索、歌手曲目、随心听、流解析 | 搜索通过 `yt-dlp --flat-playlist --dump-json "ytsearchN:..."`（支持按音乐追加关键词或过滤）；推荐流支持「预设主题/地区热门（可配默认关键词/趋势）+ 用户配置的频道 RSS（`youtube.com/feeds/videos.xml?channel_id=...`）」；在线播放通过 `yt-dlp -g` 解析单流（视频选 `b[ext=mp4][height<=720]/b`，音频选 `ba[ext=m4a]/ba`）。 |
| `netease` | 网易云音乐 | 音乐搜索、歌手搜索与热歌、随心听（热歌/飙升/新歌榜随机）、LRC 歌词、流解析 | 默认走内置公开接口（可配置多个备用节点），支持在数据源设置中填入自建 `NeteaseCloudMusicApi` 地址与 `music.163.com` Cookie；遇 VIP/试听（30s）自动标记 `vip_only` 并触发跨源回退。 |
| `meting` | QQ音乐 / 酷狗聚合 | 音乐搜索、歌手热歌、榜单随机、LRC 歌词、流解析 | 基于标准 Meting API 协议（`?server=tencent|kugou&type=search|url|lrc|playlist`），默认配置公开可用镜像并允许用户随时切换自建 Meting 地址与默认平台（QQ / 酷狗 / 酷我）。 |
| `soundcloud` | SoundCloud | 音乐搜索、歌手/创作者曲目、随心听、流解析 | 免登录，通过 `yt-dlp --flat-playlist "scsearchN:..."` 搜索并用 `yt-dlp -g` 解析音频流，作为海外/纯音乐/独立音乐与跨源回退的稳定兜底。 |
| `local` | 本地媒体库 | 视频搜索、音乐搜索、随心听（仅本地）、流解析 | 直接检索 `store.ListTasks("done")` 中 `file_exists == true` 的记录；音频文件直接走 `/api/tasks/{id}/stream`，零外网依赖。 |

### 5.3 四类自定义数据源协议规格

用户在「数据源管理」中可一键新建以下 4 类自定义数据源：

1. **自建 Meting / 网易云 API（`custom_meting` / `custom_netease`）**
   - 必填：`base_url`（如 `https://music-api.example.com`）、可选 `token` / `cookie_key` / 平台子类型（`netease` / `tencent` / `kugou`）。
   - 复用内置网易云 / Meting 适配器逻辑，仅替换上游基地址与鉴权头。
2. **Subsonic / Navidrome 私有曲库（`subsonic`）**
   - 必填：`base_url`、`username`、`password`（使用 Subsonic 标准 `u` + `t=md5(password+salt)` + `s=salt` + `v=1.16.1` + `c=dashbord-vdl` + `f=json` 认证）。
   - 支持：`search3`（歌曲/歌手搜索）、`getRandomSongs`（随心听）、`getArtist` + `getTopSongs`（指定歌手）、`stream`（代理直出音频）、`getLyrics`（歌词）、`ping`（连通性检测）。
3. **RSS / Atom / 频道订阅流（`rss`）**
   - 必填：`base_url`（支持标准 RSS 2.0 / Atom XML，也支持直接输入 YouTube 频道 ID/链接或 B站 UP 主 UID 自动转为对应 Feed）。
   - 解析为视频/播客推荐流条目；条目内含 `<enclosure>` 直链则直接代理播放，含网页链接（YouTube/B站）则交给 `yt-dlp` 解析播放或下载。
4. **标准 JSON Feed / Search 接口（`json_feed`）**
   - 必填：`base_url`、可选 `token`（Bearer）、可选模式（推荐流 / 搜索，支持 `{query}` 与 `{page}` 占位符）。
   - 约定简洁通用的 JSON 返回契约：
     ```json
     {
       "items": [
         {
           "id": "123",
           "kind": "video",
           "title": "标题",
           "artist": "作者",
           "cover": "https://...",
           "duration": 240,
           "url": "https://...",
           "stream_url": "https://..."
         }
       ],
       "has_more": true
     }
     ```
   - 方便用户用极简脚本或第三方微服务对接任意个人内容源。

### 5.4 并发聚合、缓存与降级

- **并发聚合**：搜索与多平台聚合推荐流为每个启用源开启独立 goroutine，单源硬超时控制（API 类源 8s，`yt-dlp` 类源 15s）。
- **容错返回**：响应结构同时返回 `items` 与 `source_errors: [{source_id, source_name, error}]`；单个数据源失败或超时不阻塞其他源结果，前端顶部轻量提示失败源。
- **聚合排序策略**：
  - 搜索结果按数据源 `priority` 与关键词相关度加权交错，避免单一源霸屏。
  - 推荐流聚合模式按数据源轮询交错（Round-Robin Interleave），保证首页同时看到多个平台内容。
- **内存 TTL 缓存**：推荐流缓存 3 分钟（用户点“刷新/换一批”带 `refresh=1` 绕过缓存）、流解析直链缓存 10 分钟（低于上游签名过期时间）、歌词缓存 30 分钟。

---

## 6. 在线流代理与跨源自动回退

### 6.1 流解析与防开放代理设计（Stream Ticket）

为防止连接器被滥用为任意 URL 的开放 HTTP 代理（Open Proxy），`/api/media/stream` **不接受客户端直接传入任意上游媒体 URL**，而是采用两步或签名 Ticket 机制：

1. 前端请求 `POST /api/media/resolve`（传入 `{ item, prefer: "audio"|"video", fallback: true }`）。
2. 后端调用对应适配器解析出真实上游直链 `UpstreamURL` 及所需请求头（`Referer`、`User-Agent`、`Cookie`）和代理设置，在服务端内存签发一个短生命周期的随机 `ticket`（有效期 30 分钟，绑定 `UpstreamURL`、Headers、Proxy、MimeType）。
3. 返回 `{ stream_url: "/api/media/stream/{ticket}", fallback_used, resolved_source, mime_type, expires_at }`。
4. 前端 `<audio>` / `<video>` 直接加载 `proxyUrl("media/stream/" + ticket)`。
5. `GET/HEAD /api/media/stream/{ticket}`：
   - 解析客户端 `Range` 请求头，将单次向上游拉取的分片限制为 **最大 8 MiB**（`maxStreamChunk = 8 << 20`），返回 `206 Partial Content` + 正确的 `Content-Range` / `Content-Length` / `Accept-Ranges`。
   - 服务端注入对应源的代理、Cookie 与 `Referer`（如 B站 `https://www.bilibili.com/`），彻底解决浏览器跨域、防盗链和代理不一致问题。
6. 封面图片同样提供受限图片代理 `/api/media/thumb?u=...`（仅校验 `http/https` 且限制响应 `Content-Type: image/*`、上限 5 MiB、禁止内网 SSRF 地址），解决 B站/网易云部分封面防盗链裂图问题。

### 6.2 音乐跨源自动回退算法

当播放音乐且 `fallback: true` 时：

1. 首先尝试曲目所属原数据源的 `ResolveStream`：
   - 若成功且非试听/非 VIP 截断（例如时长校验与原曲目相差不超过阈值，且未标记 `vip_only`），直接签发 Ticket 返回。
2. 若原源失败、返回 403/无版权、或仅返回 VIP 30 秒试听：
   - 按 `Priority` 升序遍历其他已启用且具备 `music_search` + `StreamAdapter` 能力的数据源（排除原源）。
   - 以规范化查询词 `"{cleanTitle} {cleanArtist}"` 搜索前 5 条候选。
   - 按匹配打分规则选取最佳候选（歌名完全/包含匹配 + 歌手名匹配 + 时长误差 ≤ 15 秒优先），并调用 `ResolveStream` 验证直链可用（HEAD/前字节探测状态码 200/206）。
   - 命中首个可播音源后返回，并在响应中附带 `fallback_used: true, fallback_from, resolved_source`，前端在播放条展示轻提示（如 `已自动切换至 SoundCloud 音源`）。
3. 全部源均失败时返回清晰原因，前端自动提示并按需跳至队列下一首（防死循环：连续失败 3 首停止自动跳曲）。

### 6.3 在线视频高画质处理（先缓存后播 / 一键下载）

- **默认秒开**：解析单流直链（如 B站 `durl` 720p/1080p MP4、YouTube progressive stream）直接走 `/api/media/stream/{ticket}` 播放。
- **高画质选项**：视频播放器工具栏提供两个快捷动作：
  - **下载到本地**：直接复用 `POST /api/tasks`（带入标题、封面、UP主、URL）加入 `yt-dlp` 后台队列，或弹出原有「解析画质」面板精挑流与字幕。
  - **高清缓存后播**：创建下载任务（可标记子目录 `_cache` 或默认下载目录），监听 SSE 完成后自动切换本地 `/api/tasks/{id}/stream` 播放。

---

## 7. HTTP API 与 SSE 协议设计（`internal/server`）

所有 `/api/*` 路由复用现有 Bearer Token 鉴权中间件。

### 7.1 数据源管理 API

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/sources` | 获取所有内置与自定义数据源列表（按 `priority` 排序；密码/Token 脱敏为 `has_secret: true`） |
| `POST /api/sources` | 新增自定义数据源（校验协议类型、URL 合法性与 SSRF 规则） |
| `PUT /api/sources/{id}` | 更新数据源名称、启停、参数、Cookie/代理绑定（不传密钥则保留原密钥） |
| `DELETE /api/sources/{id}` | 删除自定义数据源（内置源返回 `400`，拒绝删除） |
| `POST /api/sources/{id}/reset` | 将指定内置数据源恢复为默认配置 |
| `POST /api/sources/reorder` | 批量更新优先级顺序（Body: `{ ids: [...] }`） |
| `POST /api/sources/{id}/test` | 连通性检测，返回 `{ ok, latency_ms, message, sample_count }` |

### 7.2 统一搜索与推荐流 API

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/search` | 参数：`q`（关键词）、`kind`（`all\|video\|music\|artist`）、`source`（空=全部启用源，或指定源 ID）、`page`、`limit`。返回 `{ items, source_errors, has_more }` |
| `GET /api/feed` | 参数：`source`（`all` 或指定视频源 ID）、`category`（分区/主题 ID）、`page`、`refresh`（`1` 跳过缓存）。返回 `{ items, categories, source_errors, has_more }` |

### 7.3 音乐中心、歌词与流代理 API

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/music/radio` | 随心听/电台：参数 `mode`（`all\|source\|local\|artist`）、`source`、`artist`、`exclude_ids`、`limit`。返回一批随机曲目供队列续播 |
| `GET /api/music/artist` | 指定歌手曲目：参数 `name`、`artist_id`、`source`、`limit`。聚合返回该歌手热门歌曲列表 |
| `GET /api/music/lyrics` | 参数：`source_id`、`id`、`title`、`artist`。返回 `{ lrc, source_name }`（原源无歌词时自动向网易云/Meting 回退检索歌词） |
| `POST /api/media/resolve` | 解析音视频直链并签发流 Ticket（支持音乐跨源回退） |
| `GET/HEAD /api/media/stream/{ticket}` | 8 MiB `206` 分片流代理 |
| `GET /api/media/thumb` | 受限图片防盗链代理 |

### 7.4 音乐收藏、歌单与播放历史 API

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/music/library` | 返回 `{ favorites, playlists, history }` |
| `POST /api/music/favorites/toggle` | 收藏 / 取消收藏曲目（Body: `MediaItem`） |
| `POST /api/music/playlists` | 新建自定义歌单 |
| `PUT /api/music/playlists/{id}` | 重命名歌单或更新曲目顺序 |
| `DELETE /api/music/playlists/{id}` | 删除歌单 |
| `POST /api/music/playlists/{id}/items` | 向歌单追加曲目 |
| `DELETE /api/music/playlists/{id}/items/{item_id}` | 从歌单移除曲目 |
| `POST /api/music/history` | 记录一次播放历史 |
| `DELETE /api/music/history` | 清空播放历史 |

### 7.5 SSE 事件扩展（`GET /api/events`）

保留现有 `tasks`、`progress`、`settings`、`cookies`、`tools` 事件，新增：
- `sources`：数据源增删改/排序后推送，同步主页面筛选器与数据源页。
- `music_library`：收藏、歌单、播放历史变更后推送，保持多标签/侧栏同步。

---

## 8. 前端架构与交互设计（`cmd/video-dl/ui/`）

### 8.1 原生 ESM 模块拆分

将现有 1262 行的单文件 [cmd/video-dl/ui/index.js](file:///home/tp/Work/dashbord-video-dl/cmd/video-dl/ui/index.js) 拆分为清晰的无构建 ESM 模块，全部通过 `//go:embed ui` 随单一二进制分发：

```text
cmd/video-dl/ui/
├── icon.svg
├── style.css                 # 主题变量延续 --color-*，新增网格卡片、底栏播放条、歌词抽屉样式
├── index.js                  # activate(ctx) 入口：全局状态、SSE、路由、Dock/Widget/Commands 注册
├── lib/
│   ├── api.js                # ctx.connector.fetch 封装与 proxyUrl 辅助
│   ├── dom.js                # el() 构造器、格式化函数（时长/字节/播放量）
│   └── lrc.js                # LRC 歌词解析器与当前行二分查找
├── player/
│   ├── audio-engine.js       # 全局单例音乐引擎（队列/模式/跨源回退/随心听续播/跨模块互斥/MediaSession）
│   └── mini-bar.js           # 底部常驻迷你播放条 + 播放队列抽屉 + 同步歌词抽屉
└── views/
    ├── smart-bar.js          # 顶部全局智能输入栏（关键词搜 / URL 直链解析下载）
    ├── video-player.js       # 页内视频播放弹窗/卡片（原生 <video> + 画质下载/缓存）
    ├── feed.js               # 推荐流视图（多平台聚合 + 按源/分区筛选 + 刷新/加载更多）
    ├── search.js             # 统一搜索视图（全部/视频/音乐/歌手 + 数据源筛选）
    ├── music.js              # 音乐中心视图（随心听/指定歌手/歌单/收藏/播放历史）
    ├── queue.js              # 原有下载队列视图
    ├── library.js            # 原有本地媒体库视图（新增“加入音乐播放队列”）
    ├── sources.js            # 数据源管理视图（启停/排序/测试/参数编辑/新增自定义源）
    └── settings.js           # 原有下载/代理/Cookies/工具设置视图（与 sources 同属「数据源与设置」子页签）
```

### 8.2 页面导航与全局交互

1. **主页面 6 栏导航（`ctx.setPageNav`）**：
   - `feed`：**推荐流**（默认首屏）
   - `search`：**搜索**
   - `music`：**音乐**
   - `queue`：**下载队列**（保留活跃任务角标）
   - `library`：**媒体库**
   - `settings`：**数据源与设置**（顶部提供子页签切换：`数据源管理` | `下载与代理` | `站点 Cookies` | `依赖工具`）
2. **全局智能顶栏（`smart-bar.js`）**：
   - 展示在主页面顶部（除纯设置外常驻，或在全部页面常驻）。
   - 智能识别输入内容：
     - 匹配 `^https?://`：自动展开/触发原有「解析画质 / 立即下载」操作。
     - 其他文本：回车直接跳转 `search` 视图并发起全源搜索（同时提供快捷按钮「搜视频」「搜音乐」「播此歌手」）。
3. **右侧栏（`right_dock`，`persistent: true`）**：
   - 上半区：**迷你音乐播放器**（封面、歌名/歌手、进度条、上一首/播停/下一首、随机随心听按钮、快速点歌输入框）。
   - 下半区：保留原有快捷粘贴链接下载表单 + 活跃下载进度列表。
4. **首页双 Widget**：
   - `recent`：保持原有最近下载列表与快贴下载。
   - `music`：紧凑音乐卡片，支持一键启动随心听、显示当前曲目与播停/切歌控制、点击跳转音乐中心。

### 8.3 全局单例音频引擎与跨模块互斥避让（`player/audio-engine.js`）

`audio-engine.js` 在 `activate(ctx)` 初始化一次，内部持有唯一的 `new Audio()` 实例，所有页面视图、底部播放条、右侧栏与 Widget 均订阅其状态事件，实现**切到 Dashbord 任意页面不断流**。

#### 关键能力
- **播放模式**：顺序播放、列表循环、单曲循环、随机播放（Fisher-Yates 洗牌队列）。
- **随心听 / 电台自动续播**：处于电台模式且队列剩余 ≤ 2 首时，后台静默请求 `GET /api/music/radio` 追加新曲目并自动去重。
- **指定歌手 / 指定歌曲**：
  - `playArtist(name, { shuffle, source })`：拉取歌手热歌列表，替换当前队列并立即开播。
  - `playTrack(item)`：立即解析并播放，若为单曲点播不销毁原队列（插入当前位置）；`enqueueNext(item)` 插播至下一首。
- **同步歌词（LRC）**：切换曲目时异步拉取 `GET /api/music/lyrics`，绑定 `timeupdate` 驱动底栏单行歌词与歌词抽屉滚动高亮，支持点击歌词行跳转进度。
- **OS 媒体键集成**：使用 `navigator.mediaSession` 同步标题、歌手、封面及 `play/pause/previoustrack/nexttrack` 回调。

#### 跨模块音视频互斥避让机制（重点）
为确保当用户在 Dashbord **阅读模块播放博客音频/视频** 或在本插件内播放视频时，背景音乐能可靠暂停且**不自动抢回播放权**，采用三层协同检测：

1. **宿主全局捕获监听（覆盖 Light DOM 原生播放，如阅读模块博客 `<audio>` / `<video>`）**：
   - 在 `window` 与 `document` 上以捕获阶段注册监听：`window.addEventListener('play', onExternalMediaPlay, true)`。
   - 回调中判断 `event.target instanceof HTMLMediaElement && event.target !== ownAudio`，一旦触发且当前音乐处于播放态，立即调用 `ownAudio.pause()`，状态标记 `pausedByExternal = true`（仅用于 UI 弱提示“已为其他媒体暂停”，**不监听对方 `ended`/`pause` 去自动恢复**，需用户手动点继续）。
2. **原型级安全拦截（兜底 Shadow DOM 内部其他扩展的程序化 `.play()`）**：
   - 由于浏览器原生 `play` 事件的 `composed` 为 `false`，其他独立 Shadow DOM 内触发的 `<audio>`/`<video>` 播放不会冒泡到外层 `document`。
   - 可在 `activate` 时对 `HTMLMediaElement.prototype.play` 做轻量非侵入包装（若 `this !== ownAudio` 且正在播音乐则暂停音乐，再调用原方法），并在 `deactivate()` 时无痕还原原引用；同时检测自身 Shadow DOM 容器内的所有 `<video>` 播放事件。
3. **本插件视频播放器显式联动**：
   - `views/video-player.js` 及本地媒体库预览 `<video>` 在触发播放前显式调用 `audioEngine.pauseForExternal()`。
4. **生命周期清理**：
   - `activate(ctx)` 返回的销毁函数中，彻底停止音频、移除 `window` 捕获监听、恢复原型包装并清理 `MediaSession`，防止开发模式热重载产生内存泄漏或重复监听。

---

## 9. 安全、稳定性与边界处理

1. **SSRF 防护**：
   - 自定义数据源保存与测试时，校验 URL 协议仅允许 `http` / `https`。
   - 图片代理 `/api/media/thumb` 拒绝指向回环/内网保留网段（`127.0.0.0/8`, `169.254.0.0/16`, `::1` 等），防止借连接器探测内网；用户显式配置的自定义数据源（如局域网 NAS 上的 Navidrome/Meting）允许局域网地址。
2. **密钥与 Cookie 隔离**：
   - `sources.json` 文件权限固定 `0600`；`GET /api/sources` 永不明文返回 `password` / `token`，仅返回 `has_secret: true`。
   - 数据源直接复用现有 `cookies/` 目录，无需重复上传 B站/YouTube Cookies。
3. **上游不稳定兜底**：
   - 内置网易云/Meting 公共节点内置多备选列表；上游失败时返回清晰中文错误并提示“可在数据源管理中配置自建 API 或切换其他源”。
   - `yt-dlp` 搜索并发设信号量上限（默认最多 2 个并发探查进程），避免频繁输入触发大量 Python 子进程占满 CPU。
4. **前端防抖与取消**：
   - 搜索、切换分类、切歌均使用 `AbortController` 取消前一次未完成请求，防止快速连点导致竞态覆盖。

---

## 10. 分阶段实施与验证计划

建议按依赖关系分为 5 个可独立构建与测试的阶段落地：

### Phase 1：存储扩展与数据源框架
- **后端**：扩展 [internal/store/store.go](file:///home/tp/Work/dashbord-video-dl/internal/store/store.go)（新增 `sources.json`、`music.json` 读写与原子保存）；新建 `internal/sources`（核心接口、`Registry`、TTL 缓存、内置默认源初始化、连通性检测）。
- **API**：实现 `/api/sources*` CRUD、排序、重置与连通性测试接口及 SSE `sources` 事件。
- **验证**：`go test ./internal/store/... ./internal/sources/...` 单元测试覆盖持久化、脱敏、排序与内置源防删除。

### Phase 2：内置数据源适配器 + 统一搜索 + 视频推荐流
- **后端**：实现 `local`、`bilibili`、`youtube`、`netease`、`meting`、`soundcloud` 适配器核心能力（搜索、视频推荐流、流解析）；实现 `/api/search`、`/api/feed`、`/api/media/resolve`、`/api/media/stream/{ticket}`（8 MiB 206 分片）、`/api/media/thumb`。
- **验证**：`httptest` 覆盖聚合并发、单源超时降级、Stream Ticket 过期/非法拒绝、8 MiB Range 分片透传。

### Phase 3：音乐专有能力（电台 / 歌手 / 歌词 / 跨源回退 / 歌单）
- **后端**：实现跨源自动回退逻辑、`/api/music/radio`、`/api/music/artist`、`/api/music/lyrics` 及 `/api/music/library`（收藏/歌单/历史）接口。
- **自定义源**：实现 `custom_meting`、`custom_netease`、`subsonic`、`rss`、`json_feed` 适配器。
- **验证**：单元测试覆盖 VIP 曲目跨源回退打分、Subsonic 签名与解析、RSS/Atom XML 解析、歌单增删改查。

### Phase 4：前端模块化重构与核心视图落地
- **前端**：将 `cmd/video-dl/ui/index.js` 拆分为 `lib/`、`player/`、`views/` 原生 ESM 模块；升级 Manifest（名称「影音中心」、新增 `music` Widget）；落地 6 栏导航、智能顶栏、推荐流页、搜索页、页内视频播放器与数据源管理页。
- **验证**：`make build && make test` 通过；`make dev` 接入 Dashbord 验证零构建热重载与所有原有下载/预览功能无回归。

### Phase 5：全局音乐引擎、歌词与跨模块互斥联调
- **前端**：落地 `audio-engine.js`、`mini-bar.js`（底栏播放条 + 队列 + 同步 LRC 歌词抽屉）、`views/music.js`（随心听/歌手/歌单/收藏/历史）、右侧栏迷你播放器与首页「迷你音乐」Widget、`⌘K` 音乐命令。
- **联调验证**：
  - 切到 Dashbord 其他页面音乐不断流，右侧栏与底栏状态实时同步；
  - 在 Dashbord 阅读模块播放博客音频/视频或在本插件播视频时，音乐自动暂停且不抢回；
  - 模拟单源 VIP/失效验证跨源回退提示与连续失败保护；
  - `make test` 全量通过。

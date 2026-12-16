# Dashbord Video Downloader (`video-dl`)

独立的 [Dashbord](https://github.com/tp-life/dashbord) 外部连接器，基于 `yt-dlp` + `ffmpeg`，以原生 ESM 模块注入 Dashbord 界面，无需构建前端、零第三方 Go 依赖。

## 功能特性

- **链接解析与画质选择**：解析视频标题、封面、时长、视频/音频流和字幕轨道，支持指定清晰度/容器/仅音频/内封字幕/子目录。
- **后台队列与 SSE 实时进度**：可配置最大并发数（1–6）、断点续传（`--continue`）、取消/重试/错误日志查看；进度通过 SSE 实时推送。
- **右侧面板与工作台组件**：提供 `right_dock` 快捷粘贴下载与活跃任务角标，以及工作台组件和 `⌘K` 命令入口；结合 `notify` / `tasks` / `activity` 融入 Dashbord 全局通知与任务托盘。
- **代理与站点 Cookies**：支持 HTTP/SOCKS5 代理；按域名保存 Netscape `cookies.txt`（本机 `0600` 权限，自动按域名匹配，不参与多端同步）。
- **在线预览与远程取回**：支持页内 `<video>` / `<audio>` 预览（8 MiB 分片 `206` 响应，兼容 Dashbord 代理大文件播放）和任意体积文件的浏览器附件下载取回，适合本机或 NAS 共享部署。
- **依赖状态与更新**：面板内查看 `yt-dlp` / `ffmpeg` 版本并执行 `yt-dlp -U` 检查更新。

## 快速开始（本机运行）

先确保本机已安装 `yt-dlp` 和 `ffmpeg`（如 Linux: `pacman -S yt-dlp ffmpeg` 或 macOS: `brew install yt-dlp ffmpeg`）：

```bash
make build
./bin/video-dl --addr 127.0.0.1:9095 --token your-secret-token
```

开发调试前端 UI（配合 Dashbord 连接器「开发模式」自动热重载）：

```bash
make dev TOKEN=your-secret-token
```

### 在 Dashbord 中接入

1. 打开 Dashbord **扩展中心 › 外部连接器 › 添加外部连接器**。
2. 地址填写 `http://127.0.0.1:9095`（如为 NAS 部署则填对应内网或 Tailscale 地址）。
3. 认证方式选 **Bearer**，填入 `--token` 设置的密钥。
4. 多端同步模式：本机部署选 **每机一份（per_device）**，NAS/服务器部署选 **共享实例（shared）**。
5. 如需开机自启，可在 Dashbord 连接器详情中直接点 **「为它创建服务」** 生成 systemd / LaunchAgent 托管。

## Docker / NAS 部署

```bash
docker build -t dashbord-video-dl:0.1.0 .
docker run -d --name dashbord-video-dl --restart unless-stopped \
  -p 9095:9095 \
  -e VDL_TOKEN=your-secret-token \
  -v /path/to/data:/data \
  -v /path/to/downloads:/downloads \
  dashbord-video-dl:0.1.0
```

## 常用参数与环境变量

| CLI 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--addr` | `VDL_ADDR` | `127.0.0.1:9095` | 监听地址 |
| `--token` | `VDL_TOKEN` | 空（不鉴权） | Bearer 访问密钥 |
| `--data-dir` | `VDL_DATA_DIR` | `~/.dashbord-video-dl` | 任务、设置与 Cookies 目录 |
| `--download-dir` | `VDL_DOWNLOAD_DIR` | `~/Downloads/video-dl` | 默认下载目录 |
| `--ui-dir` | `VDL_UI_DIR` | 空（使用内嵌 UI） | 从磁盘加载 UI 文件（开发模式） |

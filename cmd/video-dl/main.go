// Command video-dl is a standalone Dashbord dynamic external connector for downloading videos
// and audio via yt-dlp + ffmpeg.
//
//	go run ./cmd/video-dl --addr 127.0.0.1:9095 --token secret
//
// Connect in Dashbord: 扩展中心 › 外部连接器 › 添加外部连接器
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"dashbord-video-dl/internal/server"
	"dashbord-video-dl/internal/store"
	"dashbord-video-dl/internal/ytdlp"
)

//go:embed ui
var embeddedUI embed.FS

func main() {
	home, _ := os.UserHomeDir()
	defaultData := envOr("VDL_DATA_DIR", filepath.Join(home, ".dashbord-video-dl"))
	defaultDL := envOr("VDL_DOWNLOAD_DIR", filepath.Join(home, "Downloads", "video-dl"))

	addr := flag.String("addr", envOr("VDL_ADDR", "127.0.0.1:9095"), "HTTP listen address")
	token := flag.String("token", os.Getenv("VDL_TOKEN"), "Bearer token (empty disables auth)")
	dataDir := flag.String("data-dir", defaultData, "data directory for tasks, settings, and cookies")
	downloadDir := flag.String("download-dir", defaultDL, "default download directory")
	uiDir := flag.String("ui-dir", os.Getenv("VDL_UI_DIR"), "serve UI files from disk instead of embedded assets (dev mode)")
	flag.Parse()

	st, err := store.Open(*dataDir, *downloadDir)
	if err != nil {
		log.Fatalf("初始化数据目录失败: %v", err)
	}
	mgr := ytdlp.NewManager(st)
	mgr.Start()

	var uiFS fs.FS
	if *uiDir != "" {
		uiFS = os.DirFS(*uiDir)
	} else {
		sub, err := fs.Sub(embeddedUI, "ui")
		if err != nil {
			log.Fatalf("加载内嵌前端失败: %v", err)
		}
		uiFS = sub
	}

	srvHandler := server.New(server.Options{
		Store: st,
		Mgr:   mgr,
		UIFS:  uiFS,
		Token: *token,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srvHandler,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	go func() {
		<-ctx.Done()
		log.Printf("收到退出信号，正在停止服务与下载任务…")
		mgr.Shutdown()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	go func() {
		tools := ytdlp.CheckTools(ctx, st.Settings())
		log.Printf(
			"工具检测完成：yt-dlp=%v (%s) ffmpeg=%v (%s)",
			tools.YTDLP.Installed, tools.YTDLP.Version,
			tools.FFmpeg.Installed, tools.FFmpeg.Version,
		)
	}()

	log.Printf(
		"Dashbord Video Downloader %s 监听 http://%s（数据目录 %s，下载目录 %s，认证 %v）",
		server.Version, *addr, *dataDir, st.Settings().DownloadDir, *token != "",
	)

	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

# syntax=docker/dockerfile:1

FROM golang:1.24-bookworm AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/video-dl ./cmd/video-dl

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl ffmpeg python3 \
    && curl -fsSL https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp -o /usr/local/bin/yt-dlp \
    && chmod a+rx /usr/local/bin/yt-dlp \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /out/video-dl /usr/local/bin/video-dl

ENV VDL_ADDR=0.0.0.0:9095 \
    VDL_DATA_DIR=/data \
    VDL_DOWNLOAD_DIR=/downloads

VOLUME ["/data", "/downloads"]
EXPOSE 9095

ENTRYPOINT ["/usr/local/bin/video-dl"]

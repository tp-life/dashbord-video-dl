BINARY := bin/video-dl
ADDR   ?= 127.0.0.1:9095
TOKEN  ?=

.PHONY: build run dev test clean

build:
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/video-dl

run: build
	./$(BINARY) --addr $(ADDR) $(if $(TOKEN),--token $(TOKEN),)

dev:
	go run ./cmd/video-dl --addr $(ADDR) --ui-dir ./cmd/video-dl/ui $(if $(TOKEN),--token $(TOKEN),)

test:
	go test -v ./...

clean:
	rm -rf bin

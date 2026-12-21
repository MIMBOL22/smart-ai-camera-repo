SHELL := /bin/sh
BIN := bin/webcam

.PHONY: web-deps web-build build test typecheck run build-linux-amd64 build-linux-arm64 clean

web-deps:
	cd web && npm install

web-build:
	cd web && npm run build

build: web-build
	go build -trimpath -o $(BIN) ./cmd/webcam

test:
	go test -race ./...
	cd web && npm test

typecheck:
	cd web && npm run typecheck

run: build
	./$(BIN)

build-linux-amd64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/webcam-linux-amd64 ./cmd/webcam

build-linux-arm64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/webcam-linux-arm64 ./cmd/webcam

clean:
	rm -rf bin web/node_modules internal/webui/dist/assets internal/webui/dist/index.html

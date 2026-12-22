.PHONY: all build web sync-web test test-go test-web test-e2e darwin clean

all: build

web:
	cd web && npm run build

sync-web: web
	rm -rf internal/webui/dist
	cp -r web/dist internal/webui/dist

build: sync-web
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/moni ./cmd/moni
	CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/mockssh ./cmd/mockssh

darwin: sync-web
	mkdir -p bin
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags="-s -w" -o bin/moni-darwin-arm64 ./cmd/moni
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags="-s -w" -o bin/moni-darwin-amd64 ./cmd/moni

test-go:
	go test -race ./...

test-web:
	cd web && npm run typecheck

test-e2e: build
	pytest -c tests/e2e/pytest.ini -v tests/e2e

test: test-go test-web test-e2e

clean:
	rm -rf bin web/dist

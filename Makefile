.PHONY: test web build run clean

GO ?= go
BUN ?= bun

web:
	cd web && $(BUN) install && $(BUN) run build

test:
	$(GO) test -v -race ./...

build: web
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/mesh-net-map ./cmd/mesh-net-map

run: build
	./bin/mesh-net-map --addr 127.0.0.1:4310 --data-dir ./data

clean:
	rm -rf bin data cmd/mesh-net-map/dist

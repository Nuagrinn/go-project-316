.PHONY: build test run

GOCACHE := $(CURDIR)/.cache/go-build
GOMODCACHE := $(CURDIR)/.cache/go-mod
GOFLAGS := -buildvcs=false
export GOCACHE
export GOMODCACHE
export GOFLAGS

build:
	go build -o bin/hexlet-go-crawler ./cmd/hexlet-go-crawler

test:
	go test ./...

run:
ifndef URL
	@echo Usage: make run URL=https://example.com
	@go run ./cmd/hexlet-go-crawler --help
else
	@go run ./cmd/hexlet-go-crawler $(URL)
endif

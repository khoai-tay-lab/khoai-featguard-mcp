.PHONY: build test install

GO ?= go
BIN_DIR ?= bin

build:
	mkdir -p $(BIN_DIR)
	$(GO) build -o $(BIN_DIR)/khoai-featguard ./cmd/khoai-featguard

test:
	$(GO) test -race ./...

install: build
	$(GO) install ./cmd/khoai-featguard

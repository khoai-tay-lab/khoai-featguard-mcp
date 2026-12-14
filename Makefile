.PHONY: build test install

GO ?= go
BIN_DIR ?= bin
INSTALL_DIR ?= $(HOME)/.local/bin

build:
	mkdir -p $(BIN_DIR)
	$(GO) build -o $(BIN_DIR)/khoai-featguard ./cmd/khoai-featguard

test:
	$(GO) test -race ./...

install: build
	mkdir -p "$(INSTALL_DIR)"
	install -m 755 "$(BIN_DIR)/khoai-featguard" "$(INSTALL_DIR)/khoai-featguard"

GOROOT  := $(shell go env GOROOT)
BINARY  := lsp-server
WASM    := lsp-parser.wasm
WASM_RT := wasm_exec.js
ALLOY_REPO ?= submodules/alloy
WASM_DEPS := $(shell find src -name '*.go' -type f)

.PHONY: all build wasm test clean generate submodule-init submodule-update

all: build wasm

build:
	go build -o $(BINARY) ./src/cmd/lsp-server/

wasm: $(WASM) $(WASM_RT)

$(WASM): $(WASM_DEPS) go.mod go.sum
	GOOS=js GOARCH=wasm go build -o $(WASM) ./src/cmd/lsp-wasm/

$(WASM_RT): $(GOROOT)/lib/wasm/wasm_exec.js
	cp $(GOROOT)/lib/wasm/wasm_exec.js $(WASM_RT)

test:
	go test ./src/internal/... -v

generate:
	go run ./src/cmd/generate-alloy-registry -repo $(ALLOY_REPO) -out ./src/registry/alloy_generated.go

submodule-init:
	git submodule update --init --recursive

submodule-update:
	git submodule update --remote --recursive

clean:
	rm -f $(BINARY) $(WASM) $(WASM_RT)


GOROOT  := $(shell go env GOROOT)
BINARY  := lsp-server
WASM    := lsp-parser.wasm
WASM_RT := wasm_exec.js
ALLOY_REPO ?= submodules/alloy
WASM_DEPS := $(shell find src -name '*.go' -type f)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/jul-m/lsp-grafana-alloy/src/internal/lsp.Version=$(patsubst v%,%,$(VERSION))
TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2

.PHONY: all build cross wasm test check clean generate generate-full submodule-init submodule-update

all: build wasm

build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) ./src/cmd/lsp-server/

cross:
	@mkdir -p release
	@for target in $(TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; ext=; \
		if [ $$os = windows ]; then ext=.exe; fi; \
		echo "build $$target"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' \
			-o release/lsp-grafana-alloy_$(patsubst v%,%,$(VERSION))_$${os}_$${arch}$$ext ./src/cmd/lsp-server/ || exit 1; \
	done

wasm: $(WASM) $(WASM_RT)

$(WASM): $(WASM_DEPS) go.mod go.sum
	GOOS=js GOARCH=wasm go build -trimpath -ldflags '$(LDFLAGS)' -o $(WASM) ./src/cmd/lsp-wasm/

$(WASM_RT): $(GOROOT)/lib/wasm/wasm_exec.js
	cp $(GOROOT)/lib/wasm/wasm_exec.js $(WASM_RT)

test:
	go test ./src/...

check:
	@test -z "$$(gofmt -l src)" || { gofmt -l src; echo "run gofmt -w src"; exit 1; }
	go vet ./src/...
	go run $(STATICCHECK) ./src/...
	GOOS=js GOARCH=wasm go vet ./src/cmd/lsp-wasm/
	go mod tidy -diff

generate:
	go run ./src/cmd/generate-alloy-registry -repo $(ALLOY_REPO) -out ./src/registry/alloy_generated.go

# Also reads the schema from the Alloy sources again, which compiles Alloy (several minutes the first time).
generate-full:
	go run ./src/cmd/generate-alloy-registry -repo $(ALLOY_REPO) -refresh-schema ./src/cmd/generate-alloy-registry/alloy_schema.json
	$(MAKE) generate

submodule-init:
	git submodule update --init --recursive

submodule-update:
	git submodule update --remote --recursive

clean:
	rm -f $(BINARY) $(WASM) $(WASM_RT)


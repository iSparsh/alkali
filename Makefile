BIN := bin/alkali
PKG := ./cmd/alkali

.PHONY: build test race bench fuzz testbed setup clean fmt vet

build:
	go build -o $(BIN) $(PKG)

install: build
	install -Dm755 $(BIN) $(HOME)/.local/bin/alkali

test:
	go test ./...

race:
	go test -race ./...

bench:
	go test ./internal/vecstore -bench=. -benchmem -run=^$

fuzz:
	go test ./internal/extract -run=^$$ -fuzz=FuzzChunkText -fuzztime=15s
	go test ./internal/extract -run=^$$ -fuzz=FuzzStructuredSample -fuzztime=15s
	go test ./internal/query -run=^$$ -fuzz=FuzzParse -fuzztime=10s

fmt:
	gofmt -w ./cmd ./internal

vet:
	go vet ./...

setup:
	scripts/setup-llama.sh
	$(MAKE) build
	@if [ -f "$(HOME)/.config/alkali/config.toml" ]; then \
		echo "Config exists; set [model].binary to $(HOME)/.local/share/alkali/src/llama.cpp/build/bin/llama-server if needed."; \
	else \
		./$(BIN) init --llama "$(HOME)/.local/share/alkali/src/llama.cpp/build/bin/llama-server"; \
	fi
	./$(BIN) model install

testbed:
	scripts/make-testbed.sh

clean:
	rm -rf bin .work

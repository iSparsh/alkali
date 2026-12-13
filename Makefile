BIN := bin/alkali
PKG := ./cmd/alkali

.PHONY: build test race bench fuzz testbed setup clean fmt vet

build:
	go build -o $(BIN) $(PKG)

install: build
	@mkdir -p $(HOME)/.local/bin
	@if [ -e "$(HOME)/.local/bin/alkali" ] && ! "$(HOME)/.local/bin/alkali" --help 2>&1 | grep -q "Alkali indexes the files"; then \
		backup="$(HOME)/.local/bin/alkali.pre-alkali-$$(date +%s)"; \
		mv "$(HOME)/.local/bin/alkali" "$$backup"; \
		echo "Backed up existing binary to $$backup"; \
	fi
	install -Dm755 $(BIN) $(HOME)/.local/bin/alkali

test:
	timeout 180s go test -timeout 120s ./...

race:
	timeout 300s go test -timeout 240s -race ./...

bench:
	timeout 120s go test ./internal/vecstore -bench=. -benchmem -run=^$ -timeout 90s

fuzz:
	timeout 90s go test -timeout 60s ./internal/extract -run=^$$ -fuzz=FuzzChunkText -fuzztime=15s
	timeout 90s go test -timeout 60s ./internal/extract -run=^$$ -fuzz=FuzzStructuredSample -fuzztime=15s
	timeout 90s go test -timeout 60s ./internal/query -run=^$$ -fuzz=FuzzParse -fuzztime=10s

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

# Far Horizons — Makefile (v0.1-alpha)
# Simple, portable targets with sensible defaults.
# Usage examples:
#   make build
#   make test
#   make clean
#
# One binary: fh, the Far Horizons engine (ff/v4 CLI + pluggable stores).


.PHONY: all build build-fh version test test-behaviour tidy clean golden-rng help

all: build

build: build-fh

build-fh:
	mkdir -p dist/local
	go build -o dist/local/fh ./cmd/fh

version:
	go run ./cmd/fh version

test:
	go test ./...

# Run the behaviour suite (#60), the gate for fh's rules: game invariants,
# dice-free rules and the rates of random rules.
test-behaviour:
	go test ./internal/engine/behaviour/ -v

tidy:
	go mod tidy

golden-rng: build-fh
	dist/local/fh update golden rng

clean:
	rm -rf dist/local dist/linux

help:
	@echo "Targets:"
	@echo "  build             Build fh to dist/local/fh"
	@echo "  build-fh          Build fh to dist/local/fh"
	@echo "  version           Run version command"
	@echo "  test              Run all tests"
	@echo "  test-behaviour    Run fh's behaviour suite (invariants, rules, dice rates)"
	@echo "  tidy              Run 'go mod tidy'"
	@echo "  golden-rng        Rebuild golden RNG test files"
	@echo "  clean             Remove dist/local and dist/linux directories"

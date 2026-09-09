.PHONY: help build test test-race coverage coverage-html vet fmt tidy clean

# Default target shows available commands.
help:
	@echo "ice - composable reliability primitives"
	@echo ""
	@echo "Targets:"
	@echo "  build         Compile all packages"
	@echo "  test          Run all tests"
	@echo "  test-race     Run all tests with the race detector"
	@echo "  coverage      Run tests and print per-package coverage summary"
	@echo "  coverage-html Run tests and open an HTML coverage report"
	@echo "  vet           Run go vet across all packages"
	@echo "  fmt           Format all Go files"
	@echo "  tidy          Tidy go.mod / go.sum"
	@echo "  clean         Remove build and coverage artifacts"

build:
	go build ./...

test:
	go test ./...

test-race:
	go test -race ./...

coverage:
	go test -coverprofile=coverage.out -covermode=atomic ./...
	go tool cover -func=coverage.out | tail -n 1
	@echo ""
	@echo "Per-package coverage:"
	@go tool cover -func=coverage.out | grep -v '^total:' | awk '{print $$1, $$3}' | column -t

coverage-html: coverage
	go tool cover -html=coverage.out -o coverage.html
	@echo "Opening coverage.html..."
	@open coverage.html 2>/dev/null || xdg-open coverage.html 2>/dev/null || echo "Open coverage.html manually"

vet:
	go vet ./...

fmt:
	go fmt ./...

tidy:
	go mod tidy

clean:
	rm -f coverage.out coverage.html

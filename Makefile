VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build install test check

build:
	go build -ldflags "-X main.version=$(VERSION)" -o bin/devlease .

install: build
	install -m 0755 bin/devlease ~/.local/bin/devlease

test:
	go test -race ./...

check:
	go mod tidy -diff
	go vet ./...
	go tool staticcheck ./...
	go tool errcheck ./...
	test -z "$$(go tool goimports -local github.com/appachan/devlease -l .)"

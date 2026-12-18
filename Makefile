VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build install test vet generate check clean

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/cmcli ./cmd/cmcli

install:
	go install -trimpath -ldflags "-X main.version=$(VERSION)" ./cmd/cmcli

test:
	go test -race ./...

vet:
	go vet ./...

generate:
	go generate ./...

check: test vet

clean:
	rm -rf bin

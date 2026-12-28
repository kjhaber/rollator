.PHONY: all build vet test

all: vet test build

build:
	go build -o bin/rollator ./cmd/rollator

vet:
	gofmt -l . | (! grep .) || (echo "gofmt needed"; exit 1)
	go vet ./...

test:
	go test -race ./...

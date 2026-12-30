.PHONY: all build vet test e2e

all: vet test build

build:
	go build -o bin/rollator ./cmd/rollator

vet:
	gofmt -l . | (! grep .) || (echo "gofmt needed"; exit 1)
	go vet ./...

# test includes the end-to-end suite in e2e/, which needs tmux (it skips
# without it, or with ROLLATOR_SKIP_TMUX set).
test:
	go test -race ./...

# e2e runs just the end-to-end suite: the built binary in a private tmux
# server, driven with real keys.
e2e:
	go test -count=1 ./e2e/

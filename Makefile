BINARY  := plex-benchmarker
MODULE  := github.com/graytonw/plex-benchmarker
VERSION ?= dev

LDFLAGS := -trimpath -ldflags="-s -w"

.PHONY: build test lint docker cross clean

build:
	go build $(LDFLAGS) -o $(BINARY) ./cmd/plex-benchmarker/

test:
	go test ./... -timeout 60s

lint:
	go vet ./...

docker:
	docker build -t $(BINARY):$(VERSION) .

cross:
	GOOS=linux   GOARCH=amd64  go build $(LDFLAGS) -o dist/$(BINARY)-linux-amd64  ./cmd/plex-benchmarker/
	GOOS=linux   GOARCH=arm64  go build $(LDFLAGS) -o dist/$(BINARY)-linux-arm64  ./cmd/plex-benchmarker/
	GOOS=darwin  GOARCH=amd64  go build $(LDFLAGS) -o dist/$(BINARY)-darwin-amd64 ./cmd/plex-benchmarker/
	GOOS=darwin  GOARCH=arm64  go build $(LDFLAGS) -o dist/$(BINARY)-darwin-arm64 ./cmd/plex-benchmarker/
	GOOS=windows GOARCH=amd64  go build $(LDFLAGS) -o dist/$(BINARY)-windows-amd64.exe ./cmd/plex-benchmarker/

clean:
	rm -f $(BINARY) dist/

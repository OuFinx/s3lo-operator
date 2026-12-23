.PHONY: build test e2e clean docker

BINARY := s3lo-proxy
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS := -s -w -X main.version=$(VERSION)

build:
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/s3lo-proxy

test:
	go test ./... -v

e2e:
	scripts/e2e.sh

clean:
	rm -rf $(BINARY) linux

docker:
	CGO_ENABLED=0 GOOS=linux go build -ldflags "$(LDFLAGS)" -o linux/$$(go env GOARCH)/$(BINARY) ./cmd/s3lo-proxy
	docker build --platform linux/$$(go env GOARCH) -t s3lo-operator:$(VERSION) .

# Pinned tool versions (Dependabot does not update these – bump them now and then).
STATICCHECK_VERSION ?= v0.8.2
GOVULNCHECK_VERSION ?= v1.9.0
IMAGE ?= mailcow-prometheus-exporter:local

.PHONY: clean build build-all lint vuln test check docker

clean:
	rm -Rfv bin
	mkdir bin

build: clean
	CGO_ENABLED=0 go build -trimpath -o bin/mailcow-prometheus-exporter cmd/main.go

build-all: clean
	CGO_ENABLED=0	GOOS="linux"   GOARCH="amd64"       go build -trimpath -o bin/mailcow-prometheus-exporter__linux-amd64 cmd/main.go
	CGO_ENABLED=0	GOOS="linux"   GOARCH="arm" GOARM=6 go build -trimpath -o bin/mailcow-prometheus-exporter__linux-armv6 cmd/main.go
	CGO_ENABLED=0	GOOS="linux"   GOARCH="arm" GOARM=7 go build -trimpath -o bin/mailcow-prometheus-exporter__linux-armv7 cmd/main.go
	CGO_ENABLED=0	GOOS="linux"   GOARCH="arm64"       go build -trimpath -o bin/mailcow-prometheus-exporter__linux-arm64 cmd/main.go
	CGO_ENABLED=0	GOOS="darwin"  GOARCH="amd64"       go build -trimpath -o bin/mailcow-prometheus-exporter__macos-amd64 cmd/main.go
	CGO_ENABLED=0	GOOS="darwin"  GOARCH="arm64"       go build -trimpath -o bin/mailcow-prometheus-exporter__macos-arm64 cmd/main.go
	CGO_ENABLED=0	GOOS="windows" GOARCH="amd64"       go build -trimpath -o bin/mailcow-prometheus-exporter__win-amd64   cmd/main.go
	CGO_ENABLED=0	GOOS="windows" GOARCH="arm64"       go build -trimpath -o bin/mailcow-prometheus-exporter__win-arm64   cmd/main.go

# Formatting, go vet and staticcheck
lint:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then echo "Not gofmt-formatted (run 'gofmt -w .'):"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...

# Known vulnerabilities in dependencies and in the Go standard library
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

test:
	go test -race -count=1 ./...

# Everything CI runs before building the image
check: lint vuln test

docker:
	docker build . -t $(IMAGE)

MODULE  := github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go
BIN     := jfrog-transfer-automation
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo none)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) -X $(MODULE)/internal/version.Commit=$(COMMIT) -X $(MODULE)/internal/version.Date=$(DATE)

.PHONY: build test vet snapshot release-dry-run clean

build:        ## build ./jfrog-transfer-automation for this machine
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/$(BIN)

test:         ## run unit tests with the race detector
	go test ./... -race

vet:
	go vet ./...

snapshot:     ## cross-compile + package all platforms into dist/ (dirty tree / untagged OK; never publish)
	scripts/build-release.sh --snapshot

release-dry-run: vet test  ## full release build + verify + Artifactory dry-run; needs a clean tree
	@test -n "$(RELEASE_VERSION)" || { echo "usage: make release-dry-run RELEASE_VERSION=v1.0.0-rc.1"; exit 2; }
	scripts/build-release.sh --version $(RELEASE_VERSION)
	cd dist && (sha256sum -c checksums.txt 2>/dev/null || shasum -a 256 -c checksums.txt)
	scripts/publish-to-artifactory.sh --server-id dry --repo dry --version $(RELEASE_VERSION) --latest --dry-run

clean:
	rm -rf dist $(BIN) $(BIN).exe

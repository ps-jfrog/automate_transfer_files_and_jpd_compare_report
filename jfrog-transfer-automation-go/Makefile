BIN := jfrog-transfer-automation

.PHONY: build test vet snapshot clean

build:     ## plain build for this machine (version reports "dev")
	CGO_ENABLED=0 go build -trimpath -o $(BIN) ./cmd/$(BIN)

test:
	go test ./... -race

vet:
	go vet ./...

snapshot:  ## cross-compile all 6 platforms into dist/ (untagged, never published)
	goreleaser release --snapshot --clean

clean:
	rm -rf dist $(BIN) $(BIN).exe

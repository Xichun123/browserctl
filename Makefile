.PHONY: build test vet fmt package install clean

BIN := bin/browserctl
VERSION ?= v0.2.1
CLI_VERSION := $(patsubst v%,%,$(VERSION))
LDFLAGS := -s -w -X github.com/Xichun123/browserctl/internal/contract.CLIVersion=$(CLI_VERSION)

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN) ./cmd/browserctl

test:
	go test -race -v ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

package:
	./scripts/package.sh $(VERSION)

install: build
	mkdir -p "$(HOME)/.local/bin"
	ln -sf "$(CURDIR)/$(BIN)" "$(HOME)/.local/bin/browserctl"
	./$(BIN) setup

clean:
	rm -rf $(BIN) dist

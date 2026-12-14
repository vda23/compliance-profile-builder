SHELL := /bin/bash
GO ?= go
FUZZTIME ?= 15s
.PHONY: check test vet fuzz arch package native smoke vuln
check: vet test arch

vet:
	$(GO) vet ./...
	$(GO) mod verify
	@test -z "$$(gofmt -l *.go)"

test:
	@mkdir -p dist
	$(GO) test -race -count=1 -coverprofile=dist/coverage.out ./...
	@$(GO) tool cover -func=dist/coverage.out | awk '/^total:/ {print; gsub(/%/,"",$$3); if ($$3+0 < 85) exit 1}'

fuzz:
	@set -e; for target in FuzzXML FuzzArchive FuzzRequirements; do \
	  $(GO) test -run='^$$' -fuzz="^$${target}$$" -fuzztime=$(FUZZTIME) -parallel=2 .; \
	done

arch:
	@set -e; for target in linux/arm64 linux/386 windows/amd64; do \
	  os=$${target%/*}; arch=$${target#*/}; \
	  if CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) list . >/dev/null 2>&1; then \
	    echo "Unexpected supported target $$target"; exit 1; fi; \
	done

vuln:
	govulncheck ./...

package:
	bash tools/package.sh

native: package
	bash tools/native-packages.sh

smoke: package
	bash tools/smoke-package.sh dist/compliance-profile-builder-1.2.0-linux-amd64.tar.gz

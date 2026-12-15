# make ci is what every pull request must pass, and what to run before a
# push. Vulnerability discovery (make vuln) is separate: CI runs it on main
# daily and on demand, so a push never starts it.

.PHONY: ci doctor fmt vet staticcheck vuln test build reproducible dist schemas

MODULE   := github.com/backbar-dev/cli
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# -trimpath, no VCS stamp and an empty build ID make the binary depend only on
# the source, the Go version and VERSION, so two builds are byte-identical.
LDFLAGS  := -s -w -buildid= -X $(MODULE)/internal/cli.Version=$(VERSION)
GOBUILD  := CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)"
# The tool versions match the app template's; each is built with the Go
# toolchain go.mod selects.
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0

ci: fmt vet staticcheck test reproducible

doctor:
	@bash scripts/doctor.sh

fmt:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "Run gofmt -w ." >&2; exit 1; }

vet:
	go vet ./...

staticcheck:
	GOTOOLCHAIN=$$(go env GOVERSION) go run $(STATICCHECK) ./...

vuln:
	GOTOOLCHAIN=$$(go env GOVERSION) go run $(GOVULNCHECK) ./...

test:
	go test -count=1 ./...

build:
	$(GOBUILD) -o bin/backbar ./cmd/backbar

# Build twice into two fresh directories and require identical bytes.
reproducible:
	@a=$$(mktemp -d) && b=$$(mktemp -d) && \
	$(GOBUILD) -o "$$a/backbar" ./cmd/backbar && \
	$(GOBUILD) -o "$$b/backbar" ./cmd/backbar && \
	sa=$$(shasum -a 256 < "$$a/backbar") && sb=$$(shasum -a 256 < "$$b/backbar") && \
	if [ "$$sa" != "$$sb" ]; then echo "the two builds differ" >&2; exit 1; fi && \
	echo "reproducible: $$sa"

# Static binaries for the platforms the owner and the agents use, with checksums.
PLATFORMS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64
ARTIFACTS := $(addprefix backbar-,$(subst /,-,$(PLATFORMS)))
DIST_DIR ?= dist
dist:
	mkdir -p "$(DIST_DIR)"
	for p in $(PLATFORMS); do \
	  GOOS=$${p%/*} GOARCH=$${p#*/} $(GOBUILD) -o "$(DIST_DIR)"/backbar-$${p%/*}-$${p#*/} ./cmd/backbar || exit 1; \
	done
	cd "$(DIST_DIR)" && shasum -a 256 $(ARTIFACTS) > SHA256SUMS && shasum -a 256 -c SHA256SUMS

# Record a new field in the output schemas. Only additions are allowed; a
# removal or a type change needs a new schema version.
schemas:
	go test ./internal/cli -run TestOutputSchemasAreCompatible -update

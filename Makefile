.PHONY: run test lint ci perf estate estate-fit doctor seed pack generate check-generated build image image-access vendor-check standalone

KIT := github.com/uppertoe/vps-app-kit
# The kit's version from go.mod, so the checker matches the library.
KIT_VERSION := $(shell go list -m -f '{{.Version}}' $(KIT))

# Run locally with the dev stand-in for the gateway: open
# http://127.0.0.1:$(PORT)/dev/identity to choose who you are. The time zone
# is the one in the server bundle's .env.example, unless TIME_ZONE is set.
PORT ?= 8080
run:
	DEV_DB=$${DEV_DB:-./data/dev.db}; mkdir -p ./data; \
	LISTEN_ADDR=127.0.0.1:$(PORT) PUBLIC_URL=http://127.0.0.1:$(PORT) SQLITE_PATH=$$DEV_DB \
	SNAPSHOT_PATH=./data/snapshot/dev.db EMAIL_BACKEND=log EMAIL_FROM='Dev <dev@example.org>' \
	TIME_ZONE=$${TIME_ZONE:-$$(sed -n 's/^TIME_ZONE=//p' deploy/apps/starterapp/.env.example)} \
	go run -tags dev ./cmd/server

test:
	go vet ./...
	go test -tags kittest ./...

# The same checks CI runs, so that a push which passes here passes there:
# formatting, staticcheck, known vulnerabilities, and the platform's checks
# on the code and templates. The two tool versions match the kit's CI
# workflow (app-ci.yml); change them together. Each tool is built with the
# Go the app is checked with, as CI does, or it misreads the standard library.
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0
lint:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "Run gofmt -w ." >&2; exit 1; }
	GOTOOLCHAIN=$$(go env GOVERSION) go run $(STATICCHECK) ./...
	GOTOOLCHAIN=$$(go env GOVERSION) go run $(GOVULNCHECK) ./...
	GOTOOLCHAIN=$$(go env GOVERSION) go run $(KIT)/cmd/kitlint@$(KIT_VERSION) all .

# Everything CI runs, on this computer: lint, the race tests, the generated
# files, then gitleaks, the image, the locked-down probe and kitgate when
# Docker is running, and kitmutate. scripts/ci.sh says what it skipped.
# If local port 18080 is busy, use CI_SMOKE_HTTP_PORT=28080 make ci.
ci:
	scripts/ci.sh

# Check that this computer has the tools the project pins (mise.toml) and
# Docker, and say how to fix anything missing. Writes doctor.json.
doctor:
	scripts/doctor.sh

# Load-test a local build with k6 and profile it (docs/PERFORMANCE.md).
# SCENARIO=browse runs one scenario from perf/k6/; DATA=10k runs on a
# seeded dataset (make seed).
perf:
	SCENARIO=$(SCENARIO) DATA=$(DATA) scripts/perf.sh

# Run APPS copies of the app (6 by default), Caddy and the gateway in a box
# held to a small server's memory, with k6 beside it, and record how they
# fare at rest, under load and beside a saturated neighbour; estate-fit
# finds how many apps fit (docs/PERFORMANCE.md). Needs privileged Docker.
estate:
	BOX=$(BOX) APPS=$(APPS) scripts/estate.sh

estate-fit:
	ESTATE_MODE=fit BOX=$(BOX) scripts/estate.sh

# Build (or reuse) a deterministic dataset in perf/data/ for make perf
# DATA=<size>: SIZE=100, 10k, 100k or 1m, and SEED=1 by default.
SEED ?= 1
seed:
	go run -tags perf,kitseed ./cmd/seed -size "$(SIZE)" -seed "$(SEED)"

# Copy the brand pack that brand/brand.yaml names into brand/pack/, from the
# release brand.yaml names, and check it against the brand pack contract.
# Needs Go and the network; a private pack also needs GOPRIVATE and Git's
# GitHub sign-in (brand/fetch/main.go). Then run make generate.
pack:
	@ref="$$(go run ./brand/fetch ref)" || exit 1; \
	if [ -z "$$ref" ]; then go run ./brand/fetch copy < /dev/null; exit $$?; fi; \
	GOTOOLCHAIN=$$(go env GOVERSION) GOWORK=off go -C "$${TMPDIR:-/tmp}" mod download -json "$$ref" | go run ./brand/fetch copy

# Regenerate the files built from the code, the manifest and the palette or
# pack in brand/brand.yaml. Commit the result; CI fails if these files differ from a
# fresh generation.
generate:
	go run ./brand/gen
	go run ./cmd/cssbundle
	@if grep -Eq '^site:[[:space:]]*false' app.yaml; then \
		rm -f deploy/apps/starterapp/starterapp.caddy; \
	else \
		go run ./cmd/server -caddy > deploy/apps/starterapp/starterapp.caddy; \
	fi
	go run ./cmd/server -connections > design-docs/connections.md
	go run ./cmd/server -records > design-docs/records.md
	go run ./cmd/server -declaration > deploy/declaration.json

check-generated: generate
	@git diff --exit-code -- deploy design-docs brand/brand.css brand/fonts brand/pack internal/web/static/native.min.css || \
	  { echo "make generate changed the files above. Check the diff, then commit it." >&2; exit 1; }

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/starterapp ./cmd/server

image:
	docker build -t starterapp .

# Run the standalone profile (deploy/standalone/, docs/STANDALONE.md) with a
# fresh image, and check its boundary: who is refused, who gets in, forged
# identity headers, and that nothing but Caddy reaches the app.
standalone:
	docker build -t app:ci .
	scripts/standalone-check.sh app:ci

# Whether a server can pull the published image without signing in to GHCR.
# A private image needs the server signed in first (docs/DEPLOYING.md).
image-access:
	scripts/image-access.sh

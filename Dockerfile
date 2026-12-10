# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# Build: pure Go (modernc SQLite), static, stripped. Never add "-tags dev":
# that build contains the sign-in stand-in, and CI refuses an image with it.
FROM golang:1.27.5-alpine3.24@sha256:b06f2e2c1335c73a9a528db388690cf5190e2d93d1352bfe962ddd2cfc21b968 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The commit the app sends in X-Release, for the deploy's smoke test. The
# kit's CI passes it; the build context has no .git to read it from.
ARG RELEASE_ID=
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/uppertoe/vps-app-kit/release.ID=${RELEASE_ID}" \
    -o /out/app ./cmd/server
# The data folder, owned by the nonroot uid, so an empty named volume
# mounted there inherits the ownership.
RUN mkdir -p /data/snapshot && chown -R 65532:65532 /data && chmod -R 700 /data

# Run: distroless, no shell, nonroot (65532). The binary probes itself with
# -healthcheck, so the image needs no curl.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/app /app
COPY --from=build --chown=65532:65532 /data /data
COPY --from=build /usr/local/go/lib/time/zoneinfo.zip /zoneinfo.zip
# TZ stays UTC. The pages show times in the app's own zone, which is the
# TIME_ZONE setting (deploy/apps/starterapp/.env.example), and times are
# always stored in UTC.
ENV ZONEINFO=/zoneinfo.zip TZ=UTC LISTEN_ADDR=:8080 \
    SQLITE_PATH=/data/app.db SNAPSHOT_PATH=/data/snapshot/app.db
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/app"]

# Image for Anthropic's OSS Scanner. The scan runs offline, so every dependency is fetched here.
# See threat_model.md next to this file.

FROM golang:1.27-trixie AS go-toolchain

FROM node:26-trixie
COPY --from=go-toolchain /usr/local/go /usr/local/go
ENV PATH="/root/go/bin:/usr/local/go/bin:${PATH}" \
    CI=true

# Arcane manages containers, so the image carries a Docker daemon and one small image to run.
# The scan cannot pull images. threat_model.md shows how to start the daemon.
RUN apt-get update \
    && apt-get install -y --no-install-recommends docker.io docker-cli skopeo \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /opt/oss-scanner \
    && skopeo copy docker://docker.io/library/alpine:3 docker-archive:/opt/oss-scanner/alpine.tar:alpine:3

COPY . /src
WORKDIR /src

RUN npm install --global "$(node -p "require('./package.json').packageManager.split('+')[0]")" \
    && pnpm install --frozen-lockfile \
    && cd backend && go mod download

# The frontend builds into backend/frontend/dist, which the server embeds like a release build.
RUN pnpm -C frontend run build \
    && cd backend && go build -o /usr/local/bin/arcane ./cmd/main.go \
    && cd ../cli && go build -o /usr/local/bin/arcane-cli .

# Nothing below may download modules or toolchains.
ENV GOPROXY=off \
    GOSUMDB=off \
    GOTOOLCHAIN=local

# Warms the build cache and shows that the tests run offline. A failing test does not fail the image.
RUN cd backend && (timeout 1200 go test -tags=exclude_frontend,buildables -ldflags='-X getarcane.dev/arcane/v3/buildables.EnabledFeatures=autologin' ./... || echo "WARNING: backend tests reported failures") \
    && cd ../cli && (timeout 300 go test ./... || echo "WARNING: cli tests reported failures")

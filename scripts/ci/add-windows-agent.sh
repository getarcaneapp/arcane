#!/usr/bin/env bash
# Adds the Windows agent to the Linux agent image that GoReleaser pushed to GHCR.
set -euo pipefail

case "$IMAGE_CHANNEL" in
    next) moving_tag=next ;;
    release) moving_tag=latest ;;
    *)
        echo 'Unsupported release channel' >&2
        exit 1
        ;;
esac

image=ghcr.io/getarcaneapp/agent
revision=$(git rev-parse HEAD)
metadata=$(mktemp)
trap 'rm "$metadata"' EXIT

# Docker takes the first compatible entry and a 2022 host skips newer ones, so Server 2025 goes first.
docker buildx build \
    --file docker/Dockerfile-agent-windows \
    --platform 'windows(10.0.26100)/amd64,windows(10.0.20348)/amd64' \
    --build-arg "VERSION=$IMAGE_VERSION" \
    --build-arg "REVISION=$revision" \
    --build-arg "BUILD_TIME=$(date -u '+%Y-%m-%dT%H:%M:%SZ')" \
    --label 'org.opencontainers.image.title=Arcane Agent' \
    --label 'org.opencontainers.image.source=https://github.com/getarcaneapp/arcane' \
    --label "org.opencontainers.image.version=v$IMAGE_VERSION" \
    --label "org.opencontainers.image.revision=$revision" \
    --label 'org.opencontainers.image.licenses=BSD-3-Clause' \
    --output "type=image,name=$image,push-by-digest=true,name-canonical=true,push=true" \
    --metadata-file "$metadata" \
    .
windows_digest=$(jq -er '."containerimage.digest"' "$metadata")

# publish-images.sh expects both tags to point at the same digest.
docker buildx imagetools create \
    --tag "$image:v$IMAGE_VERSION" \
    --tag "$image:$moving_tag" \
    "$image:v$IMAGE_VERSION" \
    "$image@$windows_digest"

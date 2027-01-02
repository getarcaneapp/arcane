#!/usr/bin/env bash
set -euo pipefail

for digest in "$MANAGER_DIGEST" "$AGENT_DIGEST"; do
    if [[ ! "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]; then
        echo "Invalid canonical digest: $digest" >&2
        exit 1
    fi
done

case "$IMAGE_CHANNEL" in
    next)
        if [[ ! "$IMAGE_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+-next\.[0-9]+$ ]]; then
            echo "Invalid next image version: '$IMAGE_VERSION' (expected X.Y.Z-next.N)" >&2
            exit 1
        fi
        moving_tags=(next)
        ;;
    release)
        if [[ ! "$IMAGE_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            echo "Invalid release image version: '$IMAGE_VERSION' (expected X.Y.Z)" >&2
            exit 1
        fi
        IFS=. read -r major minor _ <<<"$IMAGE_VERSION"
        moving_tags=(latest "v$major.$minor" "v$major")
        ;;
    *)
        echo 'Unsupported release channel' >&2
        exit 1
        ;;
esac

declare -A digests=([manager]="$MANAGER_DIGEST" [agent]="$AGENT_DIGEST")
log=$(mktemp)
trap 'rm "$log"' EXIT

retry() {
    local delay
    # GHCR briefly reports existing child manifests as not found, so only auth failures are final.
    for delay in 0 10 30 60 90; do
        if [[ "$delay" != 0 ]]; then
            sleep "$delay"
        fi
        if "$@" 2>"$log"; then
            cat "$log" >&2
            return
        fi
        cat "$log" >&2
        if grep -Eqi 'status code 40[13]|unauthorized|denied|forbidden' "$log"; then
            break
        fi
    done
    echo "Failed: $*" >&2
    return 1
}

copy_images() {
    local role digest destination tag="v$IMAGE_VERSION"
    case "$IMAGE_REGISTRY" in
        ghcr.io | docker.io | quay.io) ;;
        public.ecr.aws)
            if [[ "$IMAGE_CHANNEL" == next ]]; then
                tag=next-staging
            fi
            ;;
        *)
            echo 'Unsupported registry' >&2
            exit 1
            ;;
    esac

    for role in manager agent; do
        digest=${digests[$role]}
        destination="$IMAGE_REGISTRY/getarcaneapp/$role"
        retry oras cp --recursive "ghcr.io/getarcaneapp/$role@$digest" "$destination:$tag"
        retry cosign sign --key env://COSIGN_PRIVATE_KEY --yes "$destination@$digest"
        printf '%s tag=%s digest=%s copied and signed\n' "$destination" "$tag" "$digest" | tee -a "$GITHUB_STEP_SUMMARY"
    done
}

move_tags() {
    local registry role image current
    local registries=(ghcr.io docker.io quay.io public.ecr.aws)

    for registry in "${registries[@]}"; do
        for role in manager agent; do
            image="$registry/getarcaneapp/$role"
            retry oras resolve "$image@${digests[$role]}"

            # An old retry must not move the destination tags backward.
            current=$(retry oras manifest fetch-config --platform linux/amd64 "$image:${moving_tags[0]}" |
                jq -er '.config.Labels["org.opencontainers.image.version"]')
            if [[ "$(printf '%s\n' "$current" "v$IMAGE_VERSION" | sort -V | tail -n 1)" != "v$IMAGE_VERSION" ]]; then
                echo "Obsolete publishing run: $image:${moving_tags[0]} is $current, this run is v$IMAGE_VERSION" >&2
                exit 1
            fi
        done
    done

    for registry in "${registries[@]}"; do
        for role in manager agent; do
            image="$registry/getarcaneapp/$role"
            retry oras tag "$image@${digests[$role]}" "${moving_tags[@]}"
            printf '%s tags=%s digest=%s moved\n' "$image" "${moving_tags[*]}" "${digests[$role]}" | tee -a "$GITHUB_STEP_SUMMARY"
        done
    done
}

case "${1:-}" in
    copy) copy_images ;;
    move-tags) move_tags ;;
    *)
        echo "Usage: $0 copy|move-tags" >&2
        exit 1
        ;;
esac

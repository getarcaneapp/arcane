set working-directory := '../..'

modules := './backend ./cli ./types'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list deps::update

all: frontend go actions

frontend:
    vp -C frontend update -L
    vp -C packages/ui update -L
    vp -C packages/tests update -L
    vpx corepack up
    vp update -L
    vp migrate

# Direct Go dependencies in every module, then sync the workspace (requires jq)
[arg('patch', long, value='true')]
[script('bash')]
go patch='false':
    set -euo pipefail
    version="{{ if patch == 'true' { 'patch' } else { 'upgrade' } }}"
    command -v jq >/dev/null || { echo 'jq is required.' >&2; exit 1; }
    for module in {{ modules }}; do
        (
            cd "$module"
            export GOWORK=off
            echo "Updating direct dependencies in $module..."
            direct=$(go list -mod=mod -m -json all | jq -r '
                select(.Main != true and .Indirect != true)
                | select(.Replace == null or .Replace.Version != null)
                | .Path')
            dependencies=()
            while IFS= read -r dependency; do
                if [ -n "$dependency" ]; then
                    dependencies+=("$dependency@$version")
                fi
            done <<<"$direct"
            if [ "${#dependencies[@]}" -gt 0 ]; then
                go get "${dependencies[@]}"
            fi
            go mod tidy
        )
        go work sync
    done

# Refresh pinned actions in GitHub and Depot workflows and composite actions
[script('bash')]
actions:
    set -euo pipefail
    shopt -s globstar nullglob
    files=(.github/{workflows,actions}/**/*.{yml,yaml} .depot/{workflows,actions}/**/*.{yml,yaml})
    (( ${#files[@]} )) || exit 0
    uses='^[[:blank:]]*(-[[:blank:]]+)?uses:[[:blank:]]+'
    repo_pattern='[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+'
    pin='(/[^@[:space:]]+)?@[0-9a-f]{40}([[:blank:]]+#[[:blank:]]*)v[0-9]+\.[0-9]+\.[0-9]+([[:space:]]|$)'
    repos=$(sed -nE "s~$uses($repo_pattern)$pin.*~\\2~p" "${files[@]}" | sort -u)
    edits=()
    for repo in $repos; do
        # For annotated tags, Git sorts the peeled commit (^{}) after the tag object.
        latest=$(git ls-remote --tags --sort=version:refname "https://github.com/$repo.git" 'v*' |
            sed -nE 's@^([0-9a-f]{40})[[:space:]]+refs/tags/(v[0-9]+\.[0-9]+\.[0-9]+)(\^\{\})?$@\1 \2@p' | tail -n1)
        [[ -n "$latest" ]] || { echo "No stable tags found for $repo" >&2; exit 1; }
        read -r sha version <<<"$latest"
        echo "$repo: $version ($sha)"
        edits+=(-e "s~($uses${repo//./\\.})$pin~\\1\\3@$sha\\4$version\\5~")
    done
    if (( ${#edits[@]} )); then
        sed -i -E "${edits[@]}" "${files[@]}"
    fi

import 'settings.just'

set working-directory := '..'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list test

all: e2e backend cli

# Playwright E2E tests
e2e:
    vp -C packages/tests run test

backend: (_go 'backend' '-tags=exclude_frontend,buildables' '-gcflags=modernc.org/sqlite/lib=-race=false' '-ldflags=-X getarcane.dev/arcane/v3/buildables.EnabledFeatures=autologin')

cli: (_go 'cli')

# Prepare every database query on the Postgres server at SQLC_POSTGRES_URL
queries:
    cd backend && {{ sqlc }} vet

[positional-arguments]
[script('bash')]
_go module *flags:
    set -euo pipefail
    shift
    cd "{{ module }}"
    export GORACE="${GORACE:-atexit_sleep_ms=100}"
    if [ -n "${GO_JUNIT_REPORT_FILE:-}" ]; then
        mkdir -p "$(dirname "$GO_JUNIT_REPORT_FILE")"
        go test -json -toolexec="env GOGC=25" "$@" ${GO_TEST_PACKAGES:-./...} -race -coverprofile=coverage.txt -covermode=atomic -v 2>&1 | go run github.com/jstemmer/go-junit-report/v2@v2.1.0 -parser gojson -set-exit-code -out "$GO_JUNIT_REPORT_FILE"
    else
        go test -toolexec="env GOGC=25" "$@" ${GO_TEST_PACKAGES:-./...} -race -coverprofile=coverage.txt -covermode=atomic -v
    fi

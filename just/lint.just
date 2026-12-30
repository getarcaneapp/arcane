import 'settings.just'

set working-directory := '..'

# tsrs needs this to load the Svelte content mapper; vp 1.11.1 no longer picks it up from vite.config.ts.
export TSRS_LINT_RUN_EXTERNAL_CODE := '1'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list lint

all: js go proto

# Frontend and Playwright tests
js: frontend tests
    vp lint .

# Type check and lint the frontend and its UI package
frontend:
    vp -C packages/ui run check
    vp -C packages/ui run lint
    vp -C frontend run check
    vp -C frontend run lint

# Type check Playwright tests
tests:
    vp -C packages/tests run check

# Backend, CLI, and types modules
go: backend cli types windows

backend:
    cd backend && golangci-lint run -c ../.golangci.yml ./...

cli:
    cd cli && golangci-lint run -c ../.golangci.yml ./...

types:
    cd types && golangci-lint run -c ../.golangci.yml ./...

windows:
    cd backend && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet -tags exclude_frontend ./...

# Agent tunnel protobuf definitions
proto:
    cd {{ tunnel_proto_dir }} && go run github.com/bufbuild/buf/cmd/buf@v1.76.0 lint

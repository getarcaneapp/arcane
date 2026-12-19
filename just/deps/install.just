set working-directory := '../..'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list deps::install

all: node go

# pnpm workspace dependencies
frontend:
    vp install --silent

# Svelte linter (not published to npm)
oxvelte:
    cargo install --locked --git https://github.com/tolgaouz/oxvelte.git --rev 7196779a744cee009abfc551e4c527bc98e26945 oxvelte

# Playwright test dependencies and browser
tests:
    vp -C tests install --silent
    vp -C tests exec playwright install --with-deps chromium > /dev/null

node: frontend tests

go: backend cli types

backend:
    cd backend && go mod download && go mod tidy
    go work sync

cli:
    cd cli && go mod download && go mod tidy
    go work sync

types:
    cd types && go mod download && go mod tidy
    go work sync

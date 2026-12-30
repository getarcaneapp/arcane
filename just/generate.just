import 'settings.just'

set working-directory := '..'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list generate

# Agent tunnel protobuf/gRPC code
proto:
    {{ just_executable() }} lint proto
    cd {{ tunnel_proto_dir }} && ../.bin/buf generate

# Database queries from backend/internal/database/queries
queries:
    cd backend && {{ sqlc }} generate

# Frontend types from the backend API schemas
[arg('check', long, value='--check')]
types check='':
    CGO_ENABLED=0 go run -tags exclude_frontend ./backend/cmd openapi -f typescript {{ if check != '' { '| diff -u packages/types/src/api.d.ts -' } else { '-o packages/types/src/api.d.ts' } }}

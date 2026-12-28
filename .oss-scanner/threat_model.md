# Arcane threat model

This file guides Anthropic's OSS Scanner. `SECURITY.md` in the repository root is the public policy, and its scope rules apply here too. Check paths and names against the scanned checkout, because the code changes faster than this file.

## What Arcane is

Arcane is a self-hosted web UI and API for managing Docker and Podman. It holds access to the container runtime on every host it manages, so taking over Arcane usually means taking over those hosts.

- `backend/` is the Go server (Echo and Huma, GORM, SQLite or Postgres). It serves the API and the embedded frontend on one port, 3552 by default.
- The same binary runs as a **manager** or, with `ARCANE_AGENT=true`, as an **agent** on a remote host. Agents dial out to the manager, and the manager sends API requests back through that tunnel.
- `frontend/` is a SvelteKit single-page app, and `packages/ui/` holds its shared components.
- `cli/` is the `arcane-cli` client, and `types/` holds the shared API types.

## Who can attack it

From least to most trusted:

1. **Anonymous network client.** Reaches the public endpoints, including sign-in, OIDC, passkeys, agent enrollment and pairing, public settings, branding images, user avatars, the browser telemetry relay and the API docs. Can also send guesses to the agent tunnel and webhook triggers, which check a token.
2. **Untrusted content.** Containers, images, registries, Git repositories, compose files and template registries that Arcane reads. Their logs, labels, names, READMEs and archives are attacker-controlled input, both on the server and in the browser.
3. **Holder of a narrow token.** A webhook token, a SCIM token, a federated token, a scoped API key or an agent's environment token. Each must only do what it was issued for.
4. **Signed-in user with limited roles.** Permissions can be global, limited to one environment, or limited to one resource such as a single project.
5. **Compromised agent host.** May fully control its own host, but must not gain access to the manager or to other environments.
6. **Global admin and operator.** Fully trusted. The operator controls environment variables, the data directory, the database and the server's command line.

## Rules that must hold

A report that breaks one of these rules is a real vulnerability.

1. Every API and WebSocket route is either marked public or checks a permission, a token or global admin access.
2. A caller only sees and changes the environments and resources their grants cover, including in lists, searches, streams and requests that span several environments.
3. Nobody can give out more access than they hold. This covers API keys, federated credentials and webhooks. Only a global admin can create roles or assign them to users.
4. A webhook token, SCIM token, federated token or environment token only does what it was issued for, and an environment token only works for its own environment.
5. Stored secrets are never returned in readable form to a caller who lacks the permission to read them, and never written to logs, events or error messages.
6. Data from containers, images, registries, Git repositories and agents is never run as code on the server and never runs script in a user's browser.
7. File paths from requests, archives and repositories stay inside the directory they belong to.
8. A disabled user, a revoked session or a deleted API key stops working at once, including on open WebSocket connections.

## What matters most

### Permission checks

- Permissions and built-in roles are in `backend/pkg/authz/`. Enforcement is in `backend/internal/middleware/role.go` and `resource.go`.
- Routes register through `middleware.RegisterWithPermission`, `RegisterWithActionPermissions`, `RequireGlobalAdmin` or `RequireSudo`. WebSocket routes are in `backend/api/ws/`.
- A user with a grant on one resource passes the route check, and the handler or service must then check or filter that exact resource. A missing second check is a real bug.
- Requests can cover several environments at once (`backend/internal/middleware/aggregate.go`). Results must not include environments the caller cannot see.
- `arcane permissions --output /tmp/permissions.json` writes every endpoint with its access level and permission. Entries marked `public` need no sign-in.

### Sign-in and tokens

- Passwords, sessions and refresh tokens: `backend/internal/auth/`. Browser sessions and API access tokens use different signing keys and must not be interchangeable.
- Passkeys, MFA and recovery codes: `backend/internal/passkey/`.
- OIDC, LDAP and SCIM, including how they map to roles: `backend/internal/oidc/`, `backend/internal/ldap/` and `backend/internal/scim/`.
- API keys and federated credentials: `backend/internal/apikey/` and `backend/internal/federated/`. A key must never end up with more access than it was granted.
- CSRF, CORS, rate limits and trusted proxies: `backend/internal/middleware/` and `backend/internal/bootstrap/`.

### Manager and agents

- Enrollment, tunnel and optional mTLS: `backend/internal/enrollment/` and `backend/pkg/agent/`.
- The proxy in `backend/internal/middleware/environment.go` authenticates the caller, checks permissions and forwards the caller's permissions to the agent. Identity headers sent by the client must be removed first.
- An agent trusts its manager. A request with the agent's token and no forwarded permissions runs with full access on that agent, by design.
- The manager does not trust its agents. Events, notification requests, host details and proxied responses from an agent are untrusted input on the manager.

### Files and archives

- Project files, includes and archives: `backend/pkg/projects/`.
- File browsing and editing for projects and volumes: `backend/pkg/workspace/`, `backend/internal/project/children/workspace/` and `backend/internal/volume/children/workspace/`.
- Uploads, backups and restores: `backend/internal/upload/`, `backend/internal/backup/` and `backend/internal/system/children/backup/`.
- Path traversal, symlink escapes and unsafe extraction matter here. In a container the server drops to UID 65532 by default, but it can still write every managed project and usually reaches the container runtime socket.

### Git, outbound requests and secrets

- Git operations and GitOps syncs: `backend/pkg/gitutil/` and `backend/internal/gitops/`. Repository content is untrusted, including paths, symlinks and compose files.
- Pre-deploy hooks (`backend/internal/project/children/lifecycle/`) run a script from the repository in a container. They are off by default, and an admin must turn them on.
- `backend/pkg/httpx/safe_remote.go` holds the two address policies for outbound requests. One allows public addresses only, and the other also allows private networks but blocks loopback and cloud metadata addresses.
- Template registries, plugin registries, image attestations and LDAP profile pictures use the public-only policy. Variable providers use the private-network policy.
- Container registries, Git repositories, S3 destinations, notification targets, OIDC providers and LDAP servers have no address policy, because they normally sit on the operator's private network. A request to a private address from one of these is not a finding on its own.
- Registry, Git, S3, notification and variable secrets are encrypted with `ARCANE_ENCRYPTION_KEY`. They must not appear in API responses, logs, events or error messages for callers who may not read them.

### Other entry points

- Webhook triggers (`backend/internal/webhook/`) start, stop, update and deploy resources for anyone who holds the token.
- Plugins (`backend/internal/plugin/`) can only be installed, configured and given public routes by a global admin. A plugin reaching beyond the permissions it was approved for, or a user reaching a plugin without the plugin permissions, is in scope.
- Image builds and templates take a build context, Dockerfile or compose file from the user or from a remote source: `backend/internal/build/` and `backend/internal/template/`.
- System backup and restore, and the self-upgrade: `backend/internal/system/children/`. A restore replaces the database, so it must stay behind its own permissions.
- Diagnostics (`backend/api/handlers/diagnostics.go`) exposes goroutine dumps and profiles, which can contain secrets.
- `arcane-cli` stores API credentials on the user's machine and prints server responses to a terminal.

### Browser

- Raw HTML is rendered in `frontend/src/lib/components/markdown-content.svelte`, and in the components that call `ansiToHtml` or `getRawLogHtml`. The input includes container logs and third-party Markdown.

## How to run it

The image has the checkout at `/src` with all dependencies installed. There is no network. A Docker daemon is installed but not started.

- `arcane` is the server with the frontend embedded, and `arcane-cli` is the client.
- Start the daemon first, then load the one image it can run. No other image can be pulled:

  ```sh
  (dockerd >/var/log/dockerd.log 2>&1 &)
  until docker info >/dev/null 2>&1; do sleep 1; done
  docker load -i /opt/oss-scanner/alpine.tar
  docker run -d --name demo alpine:3 sleep 3600
  ```

  The daemon needs a privileged container. If it fails to start, `dockerd --iptables=false --ip6tables=false --bridge=none` still answers API requests, but containers may not run.

- Start a manager with a known admin password. Run it from `/app`, because the server drops to UID 65532 and only prepares `/app/data` for that user:

  ```sh
  mkdir -p /app/data && cd /app
  ARCANE_ENCRYPTION_KEY=0123456789abcdef0123456789abcdef \
  ARCANE_DEFAULT_ADMIN_PASSWORD='Scanner-Passw0rd!' \
  ARCANE_APP_URL=http://localhost:3552 arcane
  ```

- Sign in with `POST /api/auth/login` and `{"username":"arcane","password":"Scanner-Passw0rd!"}`. The response sets the session cookie.
- To test as a limited user, create one with `POST /api/users` and `{"username":"viewer","password":"Viewer-Passw0rd!"}`. Then grant a role with `PUT /api/users/{userId}/roles` and `{"assignments":[{"roleId":"role_viewer"}]}`. Add `environmentId` to limit the role to one environment. The built-in role IDs are in `backend/pkg/authz/permissions.go`.
- Sign-in is limited to 5 requests per minute per IP, so reuse the session.
- The local daemon is environment `0`. `GET /api/agents/0/containers` lists its containers.
- `POST /api/agents` with `{"name":"agent1"}` creates a remote environment, and `POST /api/agents/{id}/deployment` returns its `enrollmentToken`. Start an agent as a second process with its own directory and ports:

  ```sh
  mkdir -p /agent/data && cd /agent
  PUID=0 PGID=0 ARCANE_AGENT=true ARCANE_AGENT_TRANSPORT=auto \
  ARCANE_AGENT_TOKEN=<enrollmentToken> \
  ARCANE_PORT=3553 ARCANE_ACTOR_PORT=3554 arcane
  ```

  The agent connects within a few seconds, and `GET /api/agents/{id}/containers` then goes through the tunnel. The manager and this agent share one daemon, so both environments show the same containers. That is a limit of this setup and not a finding.

- Backend tests: `cd /src/backend && go test -tags=exclude_frontend,buildables ./internal/<package>/`. CLI tests: `cd /src/cli && go test ./...`.
- The Playwright suite in `packages/tests/` needs a browser, so it cannot run here.

## What a report needs

- The commit, the least trusted attacker from the list above who can trigger the issue, and the exact permissions they need.
- Any setting that differs from the default.
- A reproducer: HTTP requests against a running server, or a failing Go test.
- Whether you demonstrated the issue or only read it in the code.
- One root cause per report. Report a vulnerable dependency only with a path that reaches it through Arcane.

## Severity

- **Critical:** an anonymous client or untrusted content gains admin access, runs code in Arcane or on a managed host, or reads the encryption key or stored credentials. A compromised agent takes over the manager or another environment.
- **High:** a limited user or token gains admin access, reaches another environment or resource they have no grant for, or reads or writes host files outside the allowed directories. MFA bypass, or script execution in another user's browser session.
- **Medium:** a limited user reads non-secret data they have no grant for, a request reaches an address the outbound policy blocks, CSRF on a state-changing request, a rate limit bypass on sign-in, or an anonymous client stops the server with little traffic.
- **Low:** issues that need an unusual insecure setting, username enumeration, or missing hardening with no demonstrated impact.

Rate a bug class by who can trigger it and what they gain:

- SQL injection, command injection and unsafe archive extraction are critical when an anonymous client or untrusted content triggers them, and high when a limited user does.
- Stored script execution is high when it runs in another user's session and critical when untrusted content can plant it without an account. Script that only runs in the attacker's own session is low.
- Path traversal is high when it reaches files outside the allowed directory, and critical when it reaches the database, the encryption key or stored credentials.
- A secret in a log, event or error message is medium, and high if a limited user can read it through the API.
- An issue shown only by reading the code, with no reproducer, is rated one level lower.

## Out of scope

- Bugs in Docker, Podman or the container runtime itself.
- Host access that comes from a permission by design. Anyone allowed to create or change containers, stacks or bind mounts can control the host. Report it only if someone without that permission gets the same result. This includes the No-Shell Editor role, which removes the interactive shell but can still create containers.
- Plugins running code. Plugins execute code by design.
- Anything that already requires global admin access, host root, or control of the environment variables, data directory or database.
- Development-only features, including the `playwright` build tag, `packages/tests/`, `docker/compose.dev.yaml`, `scripts/` and CI workflows.
- The `autologin` buildable, which signs visitors in to a shared demo account on purpose.
- Generated code such as `frontend/src/lib/paraglide/` and `frontend/src/lib/types/api.d.ts`.
- Denial of service through large traffic volume.

# Arcane

Arcane helps people manage Docker and Podman containers. Someone running their first container should be able to use the same features as someone managing a dozen remote hosts.

## What matters

- **Respect the runtime.** Check how Docker and Podman handle the operation. If support differs, make that clear to the user.
- **Know which host you're changing.** A user can switch environments while a page is open. A container action must reach the host the user selected.
- **Keep changes small.** Find the code that owns the behavior, change it there, and update its callers. Skip compatibility shims, pass-through wrappers, and unrelated cleanup.

## Before you start

- Never run Git commands that change state.
- Don't start, restart, or rebuild the dev stack unless asked.
- Read [SECURITY.md](SECURITY.md) before a security audit or vulnerability triage.
- Follow [AI_POLICY.md](AI_POLICY.md). Outside contributors must disclose AI use and meet the development and human verification requirements. Maintainers are exempt.

## Follow a change through Arcane

**Backend.** Start in `backend/internal/<domain>`. Register REST endpoints with Huma and `middleware.RegisterWithPermission`. Handlers translate HTTP requests and responses. Services own business logic. Keep child features private to their parent and check `backend/pkg` and Kit before adding a helper.

**Contracts and clients.** Put shared API contracts in `types/`. Keep persistence models in the backend. When a response changes, check both the Svelte UI in `frontend/src/` and the Cobra commands in `cli/pkg/`. Keep CLI commands focused on input, API calls, and output.

**Types package.** `just generate types` writes the TypeScript API types to `packages/types`, which ships as `@getarcaneapp/types`. Never edit them by hand.

**UI package.** Shared components live in `packages/ui` and ship to plugins as `@getarcaneapp/ui`. Keep app stores, services, SvelteKit imports, and Paraglide out of it. Add text to `labels.ts` and map it in [ui-labels.ts](frontend/src/lib/config/ui-labels.ts).

**Environments.** Check local, remote, and edge agent behavior. Local Docker is environment `"0"`. In a `load` function, call `await parent()` before reading `environmentStore` or requesting `/agents/{id}/...`. Redirect away from environment-specific detail pages when the environment changes.

**Permissions.** Enforce access in backend middleware. Check UI navigation and action visibility separately. Use `PermissionSet.IsGlobalAdmin()` or `isGlobalAdmin` for global admin checks. Never infer access from a role ID.

## Code conventions

- Follow the surrounding code and [lint rules](.golangci.yml). Use keyed Go literals and mark full mappings with `//exhaustruct:enforce`. Use `encoding/json/v2` and context-aware logging.
- Keep Goose migrations in `backend/internal/database/migrations`. Name the file `NNNNN_name.common.sql` when the SQL is the same on both databases, or add a `.sqlite.sql` and a `.postgres.sql` file when it differs. Test both directions in `database_test.go`.
- Use ordinary jobs for single operations and `backend/internal/scheduler/flow` for multi-step, fan-out, or resumable work.
- Use Svelte 5 runes, precise TypeScript, and existing `BaseAPIService` clients. Show the server's error message. Give streams and polling an inline unavailable state.
- Use Paraglide for all visible text. Reuse existing keys or append new snake_case keys to [en.json](frontend/messages/en.json) only. Crowdin handles translations.

## Verify the change

1. Run the narrowest relevant checks, then `just test backend` or `just test cli` as applicable. Only run `just test e2e` or `just test all` with the E2E environment available.
2. Update affected tests. Skip new unit tests. A bug fix can add one regression test in the service or owning logic package. Never add handler tests.
3. After every change, including docs, run `just format all` followed by `just lint all`. Keep formatter output and fix reported issues.
4. Report what passed, what you observed, and what you couldn't verify. Prefer actual API or CLI output and evidence from the running UI.

## Pull requests

Only open a PR when asked. Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a PR, issue, or discussion. Feature requests go in Discussions.

Use a conventional title like `fix(frontend): show images in the table`. Explain the problem and fix in plain language. End with the model and harness used.

For UI changes, upload before and after screenshots to GitHub. Include a short video for motion or timing. Keep PR evidence out of the repo.

## Additional tips

- Security is important, but should not be over-indexed on, especially for dev mode/maintainer-only features.
- Before a security audit or triaging a vulnerability report, read [SECURITY.md](SECURITY.md) for the trust model and what is intended.

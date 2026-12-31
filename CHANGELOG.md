## v3.6.0

### New features

- show a configurable instance name in the browser title ([\#6047](https://github.com/getarcaneapp/arcane/pull/6047) by @kmendell)
- add ARCANE_GIT_COMMIT variable for GitOps compose projects ([\#6046](https://github.com/getarcaneapp/arcane/pull/6046) by @kmendell)
- add SFTP and Google Drive backup destinations ([\#6049](https://github.com/getarcaneapp/arcane/pull/6049) by @kmendell)
- use squircle rounded corners across the UI ([\#6053](https://github.com/getarcaneapp/arcane/pull/6053) by @kmendell)
- add configurable table row action styles ([\#6056](https://github.com/getarcaneapp/arcane/pull/6056) by @kmendell)
- add Bitwarden Secrets Manager as a built-in secret provider ([\#6055](https://github.com/getarcaneapp/arcane/pull/6055) by @kmendell)
- set a refresh schedule for each secret provider ([\#6062](https://github.com/getarcaneapp/arcane/pull/6062) by @kmendell)
- add INI highlighting and improve Dockerfile highlighting ([\#6065](https://github.com/getarcaneapp/arcane/pull/6065) by @kmendell)
- add an interactive agent installer ([\#6057](https://github.com/getarcaneapp/arcane/pull/6057) by @kmendell)
- sync user avatar from OIDC picture claim ([\#6061](https://github.com/getarcaneapp/arcane/pull/6061) by @devoc09)
- update standalone installs from Arcane ([\#6063](https://github.com/getarcaneapp/arcane/pull/6063) by @kmendell)
- remove one tag without deleting the image ([\#6069](https://github.com/getarcaneapp/arcane/pull/6069) by @kmendell)
- show Running when a one-shot service has finished ([\#6102](https://github.com/getarcaneapp/arcane/pull/6102) by @kmendell)
- support authenticator apps for two-factor sign-in ([\#6125](https://github.com/getarcaneapp/arcane/pull/6125) by @kmendell)
- show how you sign in on the account page ([\#6126](https://github.com/getarcaneapp/arcane/pull/6126) by @kmendell)
- show what uses a vulnerable image and whether a swarm stack's images are current ([\#6098](https://github.com/getarcaneapp/arcane/pull/6098) by @NullishUsername)
- add repository auto-discovery sync mode ([\#6103](https://github.com/getarcaneapp/arcane/pull/6103) by @friesoft)
- notify when the risk score reaches a threshold ([\#6132](https://github.com/getarcaneapp/arcane/pull/6132) by @kmendell)

### Bug fixes

- finish a redeploy when the old container is already gone ([\#6051](https://github.com/getarcaneapp/arcane/pull/6051) by @kmendell)
- keep a Git sync running when the page is reloaded ([\#6054](https://github.com/getarcaneapp/arcane/pull/6054) by @kmendell)
- keep secret provider credentials away from non-admins ([\#6059](https://github.com/getarcaneapp/arcane/pull/6059) by @kmendell)
- keep hover cards open when moving into them ([\#6066](https://github.com/getarcaneapp/arcane/pull/6066) by @kmendell)
- stop Arcane from crashing when a busy log is closed ([\#6090](https://github.com/getarcaneapp/arcane/pull/6090) by @kmendell)
- keep showing the newest lines while logs stream fast ([\#6091](https://github.com/getarcaneapp/arcane/pull/6091) by @kmendell)
- keep the right fields visible for custom secret providers ([\#6101](https://github.com/getarcaneapp/arcane/pull/6101) by @kmendell)
- use Docker Hub when the registry URL is empty ([\#6100](https://github.com/getarcaneapp/arcane/pull/6100) by @kmendell)
- use the same header on every detail page ([\#6104](https://github.com/getarcaneapp/arcane/pull/6104) by @kmendell)
- show unavailable agents the same way on every page ([\#6107](https://github.com/getarcaneapp/arcane/pull/6107) by @kmendell)
- show missing values with the same symbol everywhere ([\#6105](https://github.com/getarcaneapp/arcane/pull/6105) by @kmendell)
- show dates the same way in every table ([\#6106](https://github.com/getarcaneapp/arcane/pull/6106) by @kmendell)
- send sign-in and creation times in UTC ([\#6108](https://github.com/getarcaneapp/arcane/pull/6108) by @kmendell)
- name the container or image in remove dialogs ([\#6109](https://github.com/getarcaneapp/arcane/pull/6109) by @kmendell)
- show roles that come from groups ([\#6110](https://github.com/getarcaneapp/arcane/pull/6110) by @kmendell)
- name the item in the remaining confirm dialogs ([\#6112](https://github.com/getarcaneapp/arcane/pull/6112) by @kmendell)
- follow pull_policy from the compose file in the redeploy dialog ([\#6113](https://github.com/getarcaneapp/arcane/pull/6113) by @kmendell)
- keep the sidebar when a page fails to load ([\#6114](https://github.com/getarcaneapp/arcane/pull/6114) by @kmendell)
- correct five misleading labels ([\#6115](https://github.com/getarcaneapp/arcane/pull/6115) by @kmendell)
- show only the pod actions that fit its state ([\#6116](https://github.com/getarcaneapp/arcane/pull/6116) by @kmendell)
- translate the Swarm menu and open new quadlets without a problem ([\#6118](https://github.com/getarcaneapp/arcane/pull/6118) by @kmendell)
- show the same agent status everywhere ([\#6119](https://github.com/getarcaneapp/arcane/pull/6119) by @kmendell)
- add search to webhooks and drop unused checkboxes on ports ([\#6120](https://github.com/getarcaneapp/arcane/pull/6120) by @kmendell)
- use the same words from create button to form ([\#6121](https://github.com/getarcaneapp/arcane/pull/6121) by @kmendell)
- stop crash alerts when Podman containers are updated ([\#6117](https://github.com/getarcaneapp/arcane/pull/6117) by @kmendell)
- stop counting source builds as installations ([\#6123](https://github.com/getarcaneapp/arcane/pull/6123) by @kmendell)
- use correct singular and plural texts ([\#6122](https://github.com/getarcaneapp/arcane/pull/6122) by @kmendell)
- align five visual inconsistencies ([\#6124](https://github.com/getarcaneapp/arcane/pull/6124) by @kmendell)
- set initial sync project directory permissions via host path ([\#6092](https://github.com/getarcaneapp/arcane/pull/6092) by @SaeedNassar)

### Performance improvements

- load only a service's own tasks when opening it ([\#6071](https://github.com/getarcaneapp/arcane/pull/6071) by @kmendell)
- prune volumes without listing every container each time ([\#6073](https://github.com/getarcaneapp/arcane/pull/6073) by @kmendell)
- check global admins faster on servers with many users ([\#6079](https://github.com/getarcaneapp/arcane/pull/6079) by @kmendell)
- load events of several agents faster on SQLite ([\#6081](https://github.com/getarcaneapp/arcane/pull/6081) by @kmendell)
- build the risk overview with less CPU and memory ([\#6086](https://github.com/getarcaneapp/arcane/pull/6086) by @kmendell)
- search large backups with less CPU ([\#6072](https://github.com/getarcaneapp/arcane/pull/6072) by @kmendell)
- load project backup options without asking Docker for every project's status ([\#6075](https://github.com/getarcaneapp/arcane/pull/6075) by @kmendell)
- fetch only the needed rows when listing all agents without a sort ([\#6077](https://github.com/getarcaneapp/arcane/pull/6077) by @kmendell)
- free about 6 MB of API documentation agents never serve ([\#6078](https://github.com/getarcaneapp/arcane/pull/6078) by @kmendell)
- stop hashing the static admin API key again every 15 seconds ([\#6080](https://github.com/getarcaneapp/arcane/pull/6080) by @kmendell)
- use less memory for git syncs from repositories with many tags ([\#6087](https://github.com/getarcaneapp/arcane/pull/6087) by @kmendell)
- restyle only the cells when a table row is hovered or selected ([\#6083](https://github.com/getarcaneapp/arcane/pull/6083) by @kmendell)
- make typing in large compose files faster ([\#6084](https://github.com/getarcaneapp/arcane/pull/6084) by @kmendell)
- count and list projects with fewer file reads ([\#6076](https://github.com/getarcaneapp/arcane/pull/6076) by @kmendell)
- count dashboard findings from the stored scan totals ([\#6085](https://github.com/getarcaneapp/arcane/pull/6085) by @kmendell)
- spend less time on styles on table pages and live logs ([\#6089](https://github.com/getarcaneapp/arcane/pull/6089) by @kmendell)
- export findings from several agents with one read per agent ([\#6088](https://github.com/getarcaneapp/arcane/pull/6088) by @kmendell)

### Other

- move tests into packages folder ([d9304a5](https://github.com/getarcaneapp/arcane/commit/d9304a5eb5e2562ff6b8c7029001588b419febf4) by @kmendell)
- simplify derived scope resets in resource list page state ([854d369](https://github.com/getarcaneapp/arcane/commit/854d369ab562fc6cfc7e459068d3ff5273cfd7e7) by @kmendell)
- publish API types as @getarcaneapp/types package ([\#6068](https://github.com/getarcaneapp/arcane/pull/6068) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.5.1...v3.6.0

## v3.5.1

### Bug fixes

- make confirmations say and show what they do ([\#5905](https://github.com/getarcaneapp/arcane/pull/5905) by @kmendell)
- give every dialog the same buttons and phone layout ([\#5904](https://github.com/getarcaneapp/arcane/pull/5904) by @kmendell)
- use the same button style in every dialog and page ([\#5900](https://github.com/getarcaneapp/arcane/pull/5900) by @kmendell)
- give swarm pages the same header as other detail pages ([\#5899](https://github.com/getarcaneapp/arcane/pull/5899) by @kmendell)
- show empty, not found and loading states the same way everywhere ([\#5902](https://github.com/getarcaneapp/arcane/pull/5902) by @kmendell)
- make swarm service pages match container pages ([\#5901](https://github.com/getarcaneapp/arcane/pull/5901) by @kmendell)
- give create and edit pages the same layout and labels ([\#5903](https://github.com/getarcaneapp/arcane/pull/5903) by @kmendell)
- line up the environment name with the page title ([\#5907](https://github.com/getarcaneapp/arcane/pull/5907) by @kmendell)
- use the same icons, menus and form controls everywhere ([\#5906](https://github.com/getarcaneapp/arcane/pull/5906) by @kmendell)
- open form sheets with fresh values ([\#5923](https://github.com/getarcaneapp/arcane/pull/5923) by @kmendell)
- return lists to page 1 when the environment filter changes ([\#5926](https://github.com/getarcaneapp/arcane/pull/5926) by @kmendell)
- stop the restore and container specs retrying ([\#5940](https://github.com/getarcaneapp/arcane/pull/5940) by @kmendell)
- keep unsaved environment edits when the page refreshes ([\#5941](https://github.com/getarcaneapp/arcane/pull/5941) by @kmendell)
- start each quadlet page with its own draft ([\#5937](https://github.com/getarcaneapp/arcane/pull/5937) by @kmendell)
- stop reporting finished one-shot containers as failed deploys ([\#5943](https://github.com/getarcaneapp/arcane/pull/5943) by @kmendell)
- save table options right away ([\#5944](https://github.com/getarcaneapp/arcane/pull/5944) by @kmendell)
- bound reader-connection lifetime in SQLite read pool ([\#5880](https://github.com/getarcaneapp/arcane/pull/5880) by @robsiera)
- stop leftover timers from redirecting after you leave a page ([\#5945](https://github.com/getarcaneapp/arcane/pull/5945) by @kmendell)
- hide gray bar track on dashboard stat widgets ([\#5968](https://github.com/getarcaneapp/arcane/pull/5968) by @kmendell)
- stop saving an empty backup retention as keep all ([\#5961](https://github.com/getarcaneapp/arcane/pull/5961) by @kmendell)
- validate access forms with their Zod schemas ([\#5949](https://github.com/getarcaneapp/arcane/pull/5949) by @kmendell)
- reject cleared number fields in environment settings ([\#5952](https://github.com/getarcaneapp/arcane/pull/5952) by @kmendell)
- validate container, volume and network forms with their Zod schemas ([\#5955](https://github.com/getarcaneapp/arcane/pull/5955) by @kmendell)
- fall back to Podman libpod build cache prune on 404 ([\#5870](https://github.com/getarcaneapp/arcane/pull/5870) by @lurui1997)
- delete projects whose compose file can't be loaded ([\#5977](https://github.com/getarcaneapp/arcane/pull/5977) by @kmendell)
- make Convert to Compose output deployable ([\#5980](https://github.com/getarcaneapp/arcane/pull/5980) by @kmendell)
- keep file owners when renaming volumes and projects ([\#5978](https://github.com/getarcaneapp/arcane/pull/5978) by @kmendell)
- bump kit modules for the Podman build and auto-update fixes ([\#5981](https://github.com/getarcaneapp/arcane/pull/5981) by @kmendell)
- keep static IPs when redeploying or editing a container ([\#5979](https://github.com/getarcaneapp/arcane/pull/5979) by @kmendell)
- remove backdrop blur from shell glass to stop scroll flicker ([\#5982](https://github.com/getarcaneapp/arcane/pull/5982) by @kmendell)
- stop table toolbar controls from overlapping ([\#5984](https://github.com/getarcaneapp/arcane/pull/5984) by @kmendell)
- give interface text comfortable letter spacing ([\#5985](https://github.com/getarcaneapp/arcane/pull/5985) by @kmendell)
- stop page headers from squeezing and overlapping on phones ([\#5986](https://github.com/getarcaneapp/arcane/pull/5986) by @kmendell)
- stop cut-off text in dialogs, panels and menus ([\#5987](https://github.com/getarcaneapp/arcane/pull/5987) by @kmendell)
- show pruned patched images as removed ([\#5990](https://github.com/getarcaneapp/arcane/pull/5990) by @kmendell)
- pull .env changes in two-way syncs ([\#5994](https://github.com/getarcaneapp/arcane/pull/5994) by @kmendell)
- log the names of updated containers ([\#5993](https://github.com/getarcaneapp/arcane/pull/5993) by @Profex)
- keep other projects' file modes in git backups ([\#5995](https://github.com/getarcaneapp/arcane/pull/5995) by @kmendell)
- remove deleted files from git backups instead of failing ([\#5996](https://github.com/getarcaneapp/arcane/pull/5996) by @kmendell)
- fail fast when S3 is unreachable and make volume exports downloadable ([\#6019](https://github.com/getarcaneapp/arcane/pull/6019) by @kmendell)
- run commands with exec and return their exit code ([\#6017](https://github.com/getarcaneapp/arcane/pull/6017) by @kmendell)
- test insecure registries, list every repository and return clear errors ([\#6021](https://github.com/getarcaneapp/arcane/pull/6021) by @kmendell)
- unlock and leave locked swarms, honor autolock and clean up service logs ([\#6020](https://github.com/getarcaneapp/arcane/pull/6020) by @kmendell)
- use shared components and drop the cards in the swarm panel ([\#6023](https://github.com/getarcaneapp/arcane/pull/6023) by @kmendell)
- stop partly running pods, restart the filesystem watcher and keep log indentation ([\#6024](https://github.com/getarcaneapp/arcane/pull/6024) by @kmendell)
- keep passwords off plain HTTP unless the registry is insecure ([\#6025](https://github.com/getarcaneapp/arcane/pull/6025) by @kmendell)
- block leftover passwords over plain HTTP ([\#6027](https://github.com/getarcaneapp/arcane/pull/6027) by @kmendell)
- find hidden settings in search and return clear errors ([\#6029](https://github.com/getarcaneapp/arcane/pull/6029) by @kmendell)
- keep registry passwords out of the image patching config ([\#6030](https://github.com/getarcaneapp/arcane/pull/6030) by @kmendell)
- say agent instead of environment ([\#6032](https://github.com/getarcaneapp/arcane/pull/6032) by @kmendell)
- keep security options in generated Compose files ([\#6031](https://github.com/getarcaneapp/arcane/pull/6031) by @kmendell)
- always pull the agent image and show enrollment token format ([\#6038](https://github.com/getarcaneapp/arcane/pull/6038) by @kmendell)
- clarify plugin store install, update and uninstall button labels ([\#6040](https://github.com/getarcaneapp/arcane/pull/6040) by @kmendell)
- stop loading whole images into memory when patching ([\#6039](https://github.com/getarcaneapp/arcane/pull/6039) by @kmendell)
- show -- and other symbols as typed in logs and editors ([\#6042](https://github.com/getarcaneapp/arcane/pull/6042) by @kmendell)
- stop reclaimable space widget showing loading on background refresh ([\#6041](https://github.com/getarcaneapp/arcane/pull/6041) by @kmendell)
- allow decimal CPU limits when creating or editing a container ([\#6044](https://github.com/getarcaneapp/arcane/pull/6044) by @kmendell)

### CLI - Bug fixes

- fail on unknown subcommands ([\#6002](https://github.com/getarcaneapp/arcane/pull/6002) by @kmendell)
- make command output and errors readable ([\#6005](https://github.com/getarcaneapp/arcane/pull/6005) by @kmendell)
- stream logs, terminals and live stats ([\#6003](https://github.com/getarcaneapp/arcane/pull/6003) by @kmendell)
- manage backup history, files, policies and volume contents ([\#6006](https://github.com/getarcaneapp/arcane/pull/6006) by @kmendell)
- manage swarm clusters, nodes, services and stacks ([\#6009](https://github.com/getarcaneapp/arcane/pull/6009) by @kmendell)
- manage project backups, revisions and files ([\#6004](https://github.com/getarcaneapp/arcane/pull/6004) by @kmendell)
- patch images, browse registries and manage vulnerabilities ([\#6011](https://github.com/getarcaneapp/arcane/pull/6011) by @kmendell)
- manage accounts, groups, MFA and SCIM ([\#6012](https://github.com/getarcaneapp/arcane/pull/6012) by @kmendell)
- manage agents, plugins, diagnostics, branding and job runs ([\#6013](https://github.com/getarcaneapp/arcane/pull/6013) by @kmendell)
- manage Podman, GitOps, containers and networks in full ([\#6015](https://github.com/getarcaneapp/arcane/pull/6015) by @kmendell)
- keep secrets out of logs, protect files and accept agent names ([\#6022](https://github.com/getarcaneapp/arcane/pull/6022) by @kmendell)
- use the same wording everywhere and watch live diagnostics ([\#6028](https://github.com/getarcaneapp/arcane/pull/6028) by @kmendell)
- show a working example for settings set ([\#6033](https://github.com/getarcaneapp/arcane/pull/6033) by @kmendell)
- build swarm node requests in one struct literal ([\#6035](https://github.com/getarcaneapp/arcane/pull/6035) by @kmendell)
- keep the CLI's terminal UI code out of the server binary ([\#6036](https://github.com/getarcaneapp/arcane/pull/6036) by @kmendell)

### Performance improvements

- load only the active language ([\#5890](https://github.com/getarcaneapp/arcane/pull/5890) by @kmendell)
- compress live streams ([\#5889](https://github.com/getarcaneapp/arcane/pull/5889) by @kmendell)
- cache static assets on first use ([\#5888](https://github.com/getarcaneapp/arcane/pull/5888) by @kmendell)
- load release notes only when shown ([\#5891](https://github.com/getarcaneapp/arcane/pull/5891) by @kmendell)
- use time-ordered IDs for metric samples ([\#5892](https://github.com/getarcaneapp/arcane/pull/5892) by @kmendell)
- stop checking for group tables on every request ([\#5893](https://github.com/getarcaneapp/arcane/pull/5893) by @kmendell)
- drop indexes that only slow down writes ([\#5894](https://github.com/getarcaneapp/arcane/pull/5894) by @kmendell)
- stop reading every finding to show one page ([\#5895](https://github.com/getarcaneapp/arcane/pull/5895) by @kmendell)
- load job statuses in one query ([\#5896](https://github.com/getarcaneapp/arcane/pull/5896) by @kmendell)
- stop re-reading activities after each write ([\#5897](https://github.com/getarcaneapp/arcane/pull/5897) by @kmendell)
- halve database statements per scheduled run ([\#5898](https://github.com/getarcaneapp/arcane/pull/5898) by @kmendell)
- shorten the race detector's exit wait in Go tests ([\#5913](https://github.com/getarcaneapp/arcane/pull/5913) by @kmendell)
- turn off backdrop blur in E2E pages ([\#5908](https://github.com/getarcaneapp/arcane/pull/5908) by @kmendell)
- lower linker and compiler memory in Go tests ([\#5921](https://github.com/getarcaneapp/arcane/pull/5921) by @kmendell)
- reuse migrated databases in the migration tests ([\#5914](https://github.com/getarcaneapp/arcane/pull/5914) by @kmendell)
- stop toasts and blur slowing the container and account specs ([\#5928](https://github.com/getarcaneapp/arcane/pull/5928) by @kmendell)
- shorten the backup restore specs ([\#5927](https://github.com/getarcaneapp/arcane/pull/5927) by @kmendell)
- skip unused page loads and waits ([\#5929](https://github.com/getarcaneapp/arcane/pull/5929) by @kmendell)
- create project fixtures through the API ([\#5930](https://github.com/getarcaneapp/arcane/pull/5930) by @kmendell)

### Other

- use SvelteKit 3 APIs in load functions and the app shell ([\#5910](https://github.com/getarcaneapp/arcane/pull/5910) by @kmendell)
- measure table layout from attachments instead of effects ([\#5911](https://github.com/getarcaneapp/arcane/pull/5911) by @kmendell)
- use style directives, class arrays and identity keys in shared components ([\#5918](https://github.com/getarcaneapp/arcane/pull/5918) by @kmendell)
- run E2E tests on 8 CPU runners ([\#5922](https://github.com/getarcaneapp/arcane/pull/5922) by @kmendell)
- drive log stream restarts from the stream subscription ([\#5916](https://github.com/getarcaneapp/arcane/pull/5916) by @kmendell)
- remove needless remounts, mount effects and deep state in shared components ([\#5915](https://github.com/getarcaneapp/arcane/pull/5915) by @kmendell)
- drop effects from list selection and the activity stream ([\#5912](https://github.com/getarcaneapp/arcane/pull/5912) by @kmendell)
- use raw state and style directives in sheets and dialogs ([\#5925](https://github.com/getarcaneapp/arcane/pull/5925) by @kmendell)
- stop proxying state that is only reassigned ([\#5920](https://github.com/getarcaneapp/arcane/pull/5920) by @kmendell)
- start OIDC login and build notices without effects ([\#5917](https://github.com/getarcaneapp/arcane/pull/5917) by @kmendell)
- remove browser guards from code that only runs in the browser ([\#5919](https://github.com/getarcaneapp/arcane/pull/5919) by @kmendell)
- derive values from props instead of reading them once ([\#5924](https://github.com/getarcaneapp/arcane/pull/5924) by @kmendell)
- derive selections and filter options on the security and updates pages ([\#5931](https://github.com/getarcaneapp/arcane/pull/5931) by @kmendell)
- remove state-syncing effects from the project pages ([\#5932](https://github.com/getarcaneapp/arcane/pull/5932) by @kmendell)
- stop remounting the image, network and volume tables ([\#5933](https://github.com/getarcaneapp/arcane/pull/5933) by @kmendell)
- simplify Swarm node reconciliation and drop table remounts ([\#5934](https://github.com/getarcaneapp/arcane/pull/5934) by @kmendell)
- stop proxying page state that is only reassigned ([\#5935](https://github.com/getarcaneapp/arcane/pull/5935) by @kmendell)
- start backup discovery and dashboard logs without effects ([\#5936](https://github.com/getarcaneapp/arcane/pull/5936) by @kmendell)
- use raw state for data that pages only reassign ([\#5938](https://github.com/getarcaneapp/arcane/pull/5938) by @kmendell)
- resolve links and use style directives on the remaining pages ([\#5939](https://github.com/getarcaneapp/arcane/pull/5939) by @kmendell)
- use raw state for the remaining table and dialog values ([\#5947](https://github.com/getarcaneapp/arcane/pull/5947) by @kmendell)
- make navigation controls real links ([\#5946](https://github.com/getarcaneapp/arcane/pull/5946) by @kmendell)
- type createForm on object schemas and map errors with flattenError ([\#5948](https://github.com/getarcaneapp/arcane/pull/5948) by @kmendell)
- read the app version from page data ([\#5956](https://github.com/getarcaneapp/arcane/pull/5956) by @kmendell)
- read app settings from the query cache ([\#5959](https://github.com/getarcaneapp/arcane/pull/5959) by @kmendell)
- read feature state from the query cache ([\#5965](https://github.com/getarcaneapp/arcane/pull/5965) by @kmendell)
- read environments from the query cache ([\#5966](https://github.com/getarcaneapp/arcane/pull/5966) by @kmendell)
- let the session query own sign-in state ([\#5964](https://github.com/getarcaneapp/arcane/pull/5964) by @kmendell)
- validate sign-in and account forms with Zod schemas ([\#5953](https://github.com/getarcaneapp/arcane/pull/5953) by @kmendell)
- use Zod schemas for the Swarm and Podman forms ([\#5958](https://github.com/getarcaneapp/arcane/pull/5958) by @kmendell)
- use proper Zod schemas for the image, build and registry forms ([\#5950](https://github.com/getarcaneapp/arcane/pull/5950) by @kmendell)
- validate project and template forms with shared Zod schemas ([\#5951](https://github.com/getarcaneapp/arcane/pull/5951) by @kmendell)
- validate GitOps, variable and webhook forms with Zod schemas ([\#5954](https://github.com/getarcaneapp/arcane/pull/5954) by @kmendell)
- validate system settings and widgets with Zod v4 schemas ([\#5957](https://github.com/getarcaneapp/arcane/pull/5957) by @kmendell)
- leave trimming of form values to the schemas ([\#5962](https://github.com/getarcaneapp/arcane/pull/5962) by @kmendell)
- schedule Arcane and CLI next builds every six hours ([\#5988](https://github.com/getarcaneapp/arcane/pull/5988) by @kmendell)
- show database diagnostics ([\#5989](https://github.com/getarcaneapp/arcane/pull/5989) by @kmendell)
- generate frontend API types from the OpenAPI schema ([\#6000](https://github.com/getarcaneapp/arcane/pull/6000) by @kmendell)
- publish shared UI components as @getarcaneapp/ui ([\#6018](https://github.com/getarcaneapp/arcane/pull/6018) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.5.0...v3.5.1

## v3.5.0

### New features

- add SSH public key export for git credentials ([\#5474](https://github.com/getarcaneapp/arcane/pull/5474) by @kmendell)
- add built-in ARCANE_AGENT_NAME and ARCANE_AGENT_IP variables ([\#5475](https://github.com/getarcaneapp/arcane/pull/5475) by @kmendell)
- add SCIM 2.0 user provisioning ([\#5469](https://github.com/getarcaneapp/arcane/pull/5469) by @kmendell)
- add SCIM 2.0 group provisioning ([\#5619](https://github.com/getarcaneapp/arcane/pull/5619) by @kmendell)
- show secret provider icons in variables tables ([\#5754](https://github.com/getarcaneapp/arcane/pull/5754) by @kmendell)
- add customizable navigation sidebar ([\#5757](https://github.com/getarcaneapp/arcane/pull/5757) by @kmendell)
- add plugins and plugin registries (preview) ([\#5613](https://github.com/getarcaneapp/arcane/pull/5613) by @kmendell)
- let plugins serve HTTP routes through Arcane ([\#5838](https://github.com/getarcaneapp/arcane/pull/5838) by @kmendell)
- show published ports in the projects table ([\#5784](https://github.com/getarcaneapp/arcane/pull/5784) by @yurividal)
- send Discord notifications as embeds colored by severity ([\#5863](https://github.com/getarcaneapp/arcane/pull/5863) by @kmendell)
- add an "Open Arcane" button to ntfy notifications ([\#5862](https://github.com/getarcaneapp/arcane/pull/5862) by @kmendell)
- choose ntfy, Gotify and Pushover priority from severity ([\#5865](https://github.com/getarcaneapp/arcane/pull/5865) by @kmendell)
- format Matrix messages and allow self-signed homeservers ([\#5864](https://github.com/getarcaneapp/arcane/pull/5864) by @kmendell)

### Bug fixes

- release processed pubsub queue entries ([\#5590](https://github.com/getarcaneapp/arcane/pull/5590) by @kmendell)
- gate git sync actions on gitops permissions ([\#5594](https://github.com/getarcaneapp/arcane/pull/5594) by @kmendell)
- skip target confirmation after self-update trigger ([\#5608](https://github.com/getarcaneapp/arcane/pull/5608) by @kmendell)
- remove scan records for images deleted by system prune ([\#5624](https://github.com/getarcaneapp/arcane/pull/5624) by @kmendell)
- service updates no longer pull images set to pull_policy never ([\#5626](https://github.com/getarcaneapp/arcane/pull/5626) by @kmendell)
- prevent directory sync from modifying archived projects ([\#5643](https://github.com/getarcaneapp/arcane/pull/5643) by @kmendell)
- prevent moving shared directories during removal and rename ([\#5646](https://github.com/getarcaneapp/arcane/pull/5646) by @kmendell)
- log lifecycle success after the action succeeds ([\#5642](https://github.com/getarcaneapp/arcane/pull/5642) by @kmendell)
- protect Arcane containers during backup and restore ([\#5645](https://github.com/getarcaneapp/arcane/pull/5645) by @kmendell)
- clean up volume backups when deleting containers ([\#5640](https://github.com/getarcaneapp/arcane/pull/5640) by @kmendell)
- report remote failures when the manager backup succeeds ([\#5644](https://github.com/getarcaneapp/arcane/pull/5644) by @kmendell)
- verify Quadlet ownership before skipping auto-heal and updates ([\#5648](https://github.com/getarcaneapp/arcane/pull/5648) by @kmendell)
- answer 403 when Docker refuses a request as forbidden ([\#5636](https://github.com/getarcaneapp/arcane/pull/5636) by @jmrplens)
- answer 400 for an unknown or repeated backup policy id ([\#5638](https://github.com/getarcaneapp/arcane/pull/5638) by @jmrplens)
- answer 400 with the reason when a swarm stack cannot be brought down ([\#5628](https://github.com/getarcaneapp/arcane/pull/5628) by @jmrplens)
- answer 503 with the reason when syncing an unreachable environment ([\#5630](https://github.com/getarcaneapp/arcane/pull/5630) by @jmrplens)
- remove the check duplicate option from network create ([\#5634](https://github.com/getarcaneapp/arcane/pull/5634) by @jmrplens)
- wait for a swarm stack's stop grace period before removing its resources ([\#5632](https://github.com/getarcaneapp/arcane/pull/5632) by @jmrplens)
- respect the S3 setting during backup retention ([\#5641](https://github.com/getarcaneapp/arcane/pull/5641) by @kmendell)
- recheck owner permissions before running actions ([\#5647](https://github.com/getarcaneapp/arcane/pull/5647) by @kmendell)
- drop expired auto-heal restart history for removed containers ([\#5661](https://github.com/getarcaneapp/arcane/pull/5661) by @kmendell)
- answer 400 when a notification config has fields of the wrong type ([\#5651](https://github.com/getarcaneapp/arcane/pull/5651) by @jmrplens)
- return 400 when a federated credential names an unknown environment ([\#5653](https://github.com/getarcaneapp/arcane/pull/5653) by @jmrplens)
- report an agent environment's own node as covered by it, not by environment 0 ([\#5655](https://github.com/getarcaneapp/arcane/pull/5655) by @jmrplens)
- keep a disconnected stats sampler from overwriting newer stats ([\#5674](https://github.com/getarcaneapp/arcane/pull/5674) by @kmendell)
- keep the last working stack source when a deploy fails ([\#5685](https://github.com/getarcaneapp/arcane/pull/5685) by @kmendell)
- stop scheduled pruning from deleting Podman's default network ([\#5681](https://github.com/getarcaneapp/arcane/pull/5681) by @kmendell)
- report a failed run when any environment fails in a multi-environment update ([\#5682](https://github.com/getarcaneapp/arcane/pull/5682) by @kmendell)
- stop general settings from saving job schedules that never reach the scheduler ([\#5687](https://github.com/getarcaneapp/arcane/pull/5687) by @kmendell)
- let project renames move volumes open in the browser and keep their backup policies ([\#5686](https://github.com/getarcaneapp/arcane/pull/5686) by @kmendell)
- accept editor autocomplete with Tab ([\#5679](https://github.com/getarcaneapp/arcane/pull/5679) by @kmendell)
- keep variable sync status after resource and backup policy syncs ([\#5683](https://github.com/getarcaneapp/arcane/pull/5683) by @kmendell)
- skip Quadlet-managed containers during pruning ([\#5684](https://github.com/getarcaneapp/arcane/pull/5684) by @kmendell)
- keep Arcane's tools and Rustic images on every prune path ([\#5691](https://github.com/getarcaneapp/arcane/pull/5691) by @kmendell)
- delete secret providers scoped only to a deleted environment ([\#5680](https://github.com/getarcaneapp/arcane/pull/5680) by @kmendell)
- record cancelled image builds as failed ([\#5693](https://github.com/getarcaneapp/arcane/pull/5693) by @jmrplens)
- refuse to enroll a second agent on an agent environment's own node ([\#5695](https://github.com/getarcaneapp/arcane/pull/5695) by @jmrplens)
- keep untouched binary files when saving a swarm stack ([\#5700](https://github.com/getarcaneapp/arcane/pull/5700) by @jmrplens)
- block self-upgrade of Docker Swarm services ([\#5704](https://github.com/getarcaneapp/arcane/pull/5704) by @kmendell)
- set the title of Gotify and Pushover update notifications ([\#5702](https://github.com/getarcaneapp/arcane/pull/5702) by @jmrplens)
- keep untouched fields when editing a swarm service ([\#5690](https://github.com/getarcaneapp/arcane/pull/5690) by @jmrplens)
- show why repository files could not be browsed ([\#5707](https://github.com/getarcaneapp/arcane/pull/5707) by @jmrplens)
- replace large group memberships and role assignments on SQLite ([\#5720](https://github.com/getarcaneapp/arcane/pull/5720) by @kmendell)
- discover more than 32,766 backups on SQLite ([\#5714](https://github.com/getarcaneapp/arcane/pull/5714) by @kmendell)
- stop disconnected stats samplers from overwriting the CPU reading ([\#5723](https://github.com/getarcaneapp/arcane/pull/5723) by @kmendell)
- keep untouched settings when saving a container edit ([\#5698](https://github.com/getarcaneapp/arcane/pull/5698) by @jmrplens)
- apply generic resource reservations when deploying stacks ([\#5731](https://github.com/getarcaneapp/arcane/pull/5731) by @jmrplens)
- keep the mode of global services in the service answer ([\#5709](https://github.com/getarcaneapp/arcane/pull/5709) by @jmrplens)
- let a saved ntfy provider drop its password and return to the default host ([\#5734](https://github.com/getarcaneapp/arcane/pull/5734) by @kmendell)
- count pasted env lines with an invalid key as unparsed ([\#5736](https://github.com/getarcaneapp/arcane/pull/5736) by @jmrplens)
- accept uppercase checksums when installing from a registry ([\#5764](https://github.com/getarcaneapp/arcane/pull/5764) by @kmendell)
- run after hooks when the user disconnects ([\#5765](https://github.com/getarcaneapp/arcane/pull/5765) by @kmendell)
- stop plugins from deadlocking Arcane with syncEnvironment ([\#5769](https://github.com/getarcaneapp/arcane/pull/5769) by @kmendell)
- install large plugins over slow connections ([\#5774](https://github.com/getarcaneapp/arcane/pull/5774) by @kmendell)
- remove uninstalled plugins from disabled agents once enabled ([\#5777](https://github.com/getarcaneapp/arcane/pull/5777) by @kmendell)
- stop plugins when their permissions are removed from the file ([\#5771](https://github.com/getarcaneapp/arcane/pull/5771) by @kmendell)
- retry unavailable plugins when settings change ([\#5775](https://github.com/getarcaneapp/arcane/pull/5775) by @kmendell)
- stop passing Arcane's secrets to plugin processes ([\#5772](https://github.com/getarcaneapp/arcane/pull/5772) by @kmendell)
- treat an empty plugins.yaml like a missing one ([\#5768](https://github.com/getarcaneapp/arcane/pull/5768) by @kmendell)
- keep hand-edited registries when changing a registry ([\#5766](https://github.com/getarcaneapp/arcane/pull/5766) by @kmendell)
- keep plugin running when a request is cancelled mid-write ([\#5763](https://github.com/getarcaneapp/arcane/pull/5763) by @kmendell)
- stop retrying uninstalls on agents with a different plugin ([\#5767](https://github.com/getarcaneapp/arcane/pull/5767) by @kmendell)
- remove plugin roles on uninstall and stop recreating deleted ones ([\#5776](https://github.com/getarcaneapp/arcane/pull/5776) by @kmendell)
- keep host temperatures when a single sensor fails ([\#5782](https://github.com/getarcaneapp/arcane/pull/5782) by @GiulioSavini)
- skip workspace rename when the name is unchanged ([\#5781](https://github.com/getarcaneapp/arcane/pull/5781) by @Mczubi)
- update installed plugins without losing their settings ([\#5779](https://github.com/getarcaneapp/arcane/pull/5779) by @kmendell)
- group plugin rows and UI across environments ([\#5786](https://github.com/getarcaneapp/arcane/pull/5786) by @kmendell)
- widen About dialog so image digest fits ([\#5788](https://github.com/getarcaneapp/arcane/pull/5788) by @kmendell)
- keep only current-platform plugin binaries on agents ([\#5787](https://github.com/getarcaneapp/arcane/pull/5787) by @kmendell)
- stop plugin frames flickering while loading ([\#5808](https://github.com/getarcaneapp/arcane/pull/5808) by @kmendell)
- mark a system backup that matches no environment as skipped ([\#5824](https://github.com/getarcaneapp/arcane/pull/5824) by @jmrplens)
- refresh git credential counts when repositories change ([\#5826](https://github.com/getarcaneapp/arcane/pull/5826) by @jmrplens)
- sort tasks, stacks, services and nodes by the column clicked ([\#5822](https://github.com/getarcaneapp/arcane/pull/5822) by @jmrplens)
- show why an image upload failed and keep the file ([\#5830](https://github.com/getarcaneapp/arcane/pull/5830) by @jmrplens)
- keep a remote environment's error status, reason and field ([\#5807](https://github.com/getarcaneapp/arcane/pull/5807) by @jmrplens)
- stop git backups from using gigabytes of memory ([\#5835](https://github.com/getarcaneapp/arcane/pull/5835) by @kmendell)
- load the findings list when environments have thousands of findings ([\#5836](https://github.com/getarcaneapp/arcane/pull/5836) by @kmendell)
- keep sync variables removed after deleting them from a project's .env ([\#5837](https://github.com/getarcaneapp/arcane/pull/5837) by @kmendell)
- answer 400 with the reason when Docker refuses a service change ([\#5832](https://github.com/getarcaneapp/arcane/pull/5832) by @jmrplens)
- escape deployment notifications for Telegram ([\#5834](https://github.com/getarcaneapp/arcane/pull/5834) by @jmrplens)
- accept configs and secrets created without labels ([\#5848](https://github.com/getarcaneapp/arcane/pull/5848) by @jmrplens)
- answer 400 when an uploaded backup is not a tar.gz archive ([\#5842](https://github.com/getarcaneapp/arcane/pull/5842) by @jmrplens)
- compare container events with full Temporal.Instant precision ([\#5851](https://github.com/getarcaneapp/arcane/pull/5851) by @tuandinh0801)
- create one agent environment per node when asked by hostname ([\#5846](https://github.com/getarcaneapp/arcane/pull/5846) by @jmrplens)
- drop the update of a tag that moved to another image ([\#5844](https://github.com/getarcaneapp/arcane/pull/5844) by @jmrplens)
- explain Pushover emergency priority ([\#5860](https://github.com/getarcaneapp/arcane/pull/5860) by @kmendell)
- stop sends when the caller cancels or times out ([\#5861](https://github.com/getarcaneapp/arcane/pull/5861) by @kmendell)
- name the failed action when branches or files cannot be read ([\#5853](https://github.com/getarcaneapp/arcane/pull/5853) by @jmrplens)
- respect the Gotify header switch and use current shoutrrr TLS keys ([\#5859](https://github.com/getarcaneapp/arcane/pull/5859) by @kmendell)
- answer 404 or 409 when restarting an unknown or busy project ([\#5855](https://github.com/getarcaneapp/arcane/pull/5855) by @jmrplens)
- fit the agent widget at 8x4 and stop showing a future "Last seen" ([\#5868](https://github.com/getarcaneapp/arcane/pull/5868) by @kmendell)
- match docker compose's config hash when a bind source ends in a slash ([\#5867](https://github.com/getarcaneapp/arcane/pull/5867) by @kmendell)
- clear a removed tag's update when checking a single image ([\#5866](https://github.com/getarcaneapp/arcane/pull/5866) by @kmendell)
- leave files untouched when a save is refused ([\#5869](https://github.com/getarcaneapp/arcane/pull/5869) by @kmendell)
- Accept editor autocomplete with Enter ([\#5875](https://github.com/getarcaneapp/arcane/pull/5875) by @kmendell)
- stop reporting a refused heartbeat as a failed job ([\#5876](https://github.com/getarcaneapp/arcane/pull/5876) by @kmendell)
- stop losing container samples when Docker stats are slow ([\#5878](https://github.com/getarcaneapp/arcane/pull/5878) by @kmendell)
- keep the Docker socket proxy running during project backups ([\#5877](https://github.com/getarcaneapp/arcane/pull/5877) by @kmendell)
- resolve container references before generating compose files ([\#5881](https://github.com/getarcaneapp/arcane/pull/5881) by @kmendell)
- keep project-scoped roles inside their own compose stack ([\#5882](https://github.com/getarcaneapp/arcane/pull/5882) by @kmendell)
- escape job and swarm node IDs in remote request paths ([\#5886](https://github.com/getarcaneapp/arcane/pull/5886) by @kmendell)
- use the pairing permission for node agent deployment ([\#5883](https://github.com/getarcaneapp/arcane/pull/5883) by @kmendell)
- give WebSocket handlers the same request context as REST ([\#5885](https://github.com/getarcaneapp/arcane/pull/5885) by @kmendell)
- validate Docker resource references before lookups ([\#5887](https://github.com/getarcaneapp/arcane/pull/5887) by @kmendell)

### CLI - Bug fixes

- fail container update and bulk start/stop when the action failed ([\#5733](https://github.com/getarcaneapp/arcane/pull/5733) by @jmrplens)
- run admin notifications commands once against the manager ([\#5828](https://github.com/getarcaneapp/arcane/pull/5828) by @jmrplens)

### Performance improvements

- apply runtime state to environments without extra copies ([\#5589](https://github.com/getarcaneapp/arcane/pull/5589) by @kmendell)
- use page metadata to bound remote activity fetches ([\#5588](https://github.com/getarcaneapp/arcane/pull/5588) by @kmendell)
- expire terminal publish seals on lookup and throttle sweeps ([\#5592](https://github.com/getarcaneapp/arcane/pull/5592) by @kmendell)
- index backup paths in a map for scope checks ([\#5591](https://github.com/getarcaneapp/arcane/pull/5591) by @kmendell)
- select only needed columns when exporting vulnerabilities ([\#5596](https://github.com/getarcaneapp/arcane/pull/5596) by @kmendell)
- reuse stream fingerprint for unfiltered subscribers ([\#5597](https://github.com/getarcaneapp/arcane/pull/5597) by @kmendell)
- replace reflective DTO mapping ([\#5599](https://github.com/getarcaneapp/arcane/pull/5599) by @kmendell)
- batch-resolve push recipient permissions ([\#5593](https://github.com/getarcaneapp/arcane/pull/5593) by @kmendell)
- skip container listing when no records need expansion ([\#5600](https://github.com/getarcaneapp/arcane/pull/5600) by @kmendell)
- cache registry tag lists per repository during updates ([\#5602](https://github.com/getarcaneapp/arcane/pull/5602) by @kmendell)
- coalesce concurrent volume list calls ([\#5603](https://github.com/getarcaneapp/arcane/pull/5603) by @kmendell)
- dedupe volume inspect calls during transfer planning ([\#5604](https://github.com/getarcaneapp/arcane/pull/5604) by @kmendell)
- cache volume inspects when enriching service mounts ([\#5606](https://github.com/getarcaneapp/arcane/pull/5606) by @kmendell)
- use a Set for project selection lookups ([\#5607](https://github.com/getarcaneapp/arcane/pull/5607) by @kmendell)
- use a Set for group member lookups ([\#5609](https://github.com/getarcaneapp/arcane/pull/5609) by @kmendell)
- precompute conflicting variable keys in form sheet ([\#5610](https://github.com/getarcaneapp/arcane/pull/5610) by @kmendell)
- use raw state for backup file picker pages ([\#5611](https://github.com/getarcaneapp/arcane/pull/5611) by @kmendell)
- parse attention event timestamps once ([\#5614](https://github.com/getarcaneapp/arcane/pull/5614) by @kmendell)
- index failed activity groups by id for job matching ([\#5612](https://github.com/getarcaneapp/arcane/pull/5612) by @kmendell)
- scan the query cache once when checking updates ([\#5670](https://github.com/getarcaneapp/arcane/pull/5670) by @kmendell)
- sort scoped container IDs once per update run ([\#5656](https://github.com/getarcaneapp/arcane/pull/5656) by @kmendell)
- look up taken role environments once per change ([\#5669](https://github.com/getarcaneapp/arcane/pull/5669) by @kmendell)
- speed up API key bulk selection with a Set lookup ([\#5665](https://github.com/getarcaneapp/arcane/pull/5665) by @kmendell)
- decrypt global secrets once per sync instead of once per environment ([\#5662](https://github.com/getarcaneapp/arcane/pull/5662) by @kmendell)
- batch feature refreshes into one store update ([\#5672](https://github.com/getarcaneapp/arcane/pull/5672) by @kmendell)
- stop reparsing unchanged activity timestamps on every live update ([\#5663](https://github.com/getarcaneapp/arcane/pull/5663) by @kmendell)
- load all pull counters in one query on the registries page ([\#5657](https://github.com/getarcaneapp/arcane/pull/5657) by @kmendell)
- speed up live streams for restricted users with sorted ID lookups ([\#5659](https://github.com/getarcaneapp/arcane/pull/5659) by @kmendell)
- find restart dependents in one pass instead of rescanning every service ([\#5667](https://github.com/getarcaneapp/arcane/pull/5667) by @kmendell)
- resume large project transfers without rescanning received chunks ([\#5673](https://github.com/getarcaneapp/arcane/pull/5673) by @kmendell)
- decode resource search responses once, cutting memory by a quarter ([\#5660](https://github.com/getarcaneapp/arcane/pull/5660) by @kmendell)
- load only the providers that apply to each environment ([\#5668](https://github.com/getarcaneapp/arcane/pull/5668) by @kmendell)
- list swarm tasks about 2.5x faster by fetching services, nodes and tasks in parallel ([\#5658](https://github.com/getarcaneapp/arcane/pull/5658) by @kmendell)
- stop blocking runtime env readers on an O(n²) secret scan ([\#5671](https://github.com/getarcaneapp/arcane/pull/5671) by @kmendell)
- encode system stats once per sample instead of once per viewer ([\#5675](https://github.com/getarcaneapp/arcane/pull/5675) by @kmendell)
- only parse failure times for dashboard groups that can alert ([\#5666](https://github.com/getarcaneapp/arcane/pull/5666) by @kmendell)
- parse the env file once per edit for compose variable hovers ([\#5664](https://github.com/getarcaneapp/arcane/pull/5664) by @kmendell)
- match each user's groups to role mappings once per sync ([\#5715](https://github.com/getarcaneapp/arcane/pull/5715) by @kmendell)
- back up edited workspace paths in 3 helper commands instead of one per path ([\#5717](https://github.com/getarcaneapp/arcane/pull/5717) by @kmendell)
- remove many group members at once without rescanning the removal list ([\#5725](https://github.com/getarcaneapp/arcane/pull/5725) by @kmendell)
- look up selected users and roles by ID instead of scanning every row ([\#5722](https://github.com/getarcaneapp/arcane/pull/5722) by @kmendell)
- cut SCIM list encoding from ~45k allocations to 4 when no attributes are filtered ([\#5713](https://github.com/getarcaneapp/arcane/pull/5713) by @kmendell)
- load only each image's latest patch run on the patch targets page ([\#5728](https://github.com/getarcaneapp/arcane/pull/5728) by @kmendell)
- inspect each external network once per transfer preflight ([\#5719](https://github.com/getarcaneapp/arcane/pull/5719) by @kmendell)
- decode each shared role permission set once per bulk lookup ([\#5718](https://github.com/getarcaneapp/arcane/pull/5718) by @kmendell)
- keep backup and environment selection toggles under 2 ms with large lists ([\#5726](https://github.com/getarcaneapp/arcane/pull/5726) by @kmendell)
- rank top risk findings without sorting every finding ([\#5711](https://github.com/getarcaneapp/arcane/pull/5711) by @kmendell)
- stop rebuilding activity search text on every keystroke ([\#5727](https://github.com/getarcaneapp/arcane/pull/5727) by @kmendell)
- refresh reconnected environments without waiting on other cooldowns ([\#5721](https://github.com/getarcaneapp/arcane/pull/5721) by @kmendell)
- build agent resource permissions from actual grants ([\#5716](https://github.com/getarcaneapp/arcane/pull/5716) by @kmendell)
- stop formatting the day label for every activity row ([\#5724](https://github.com/getarcaneapp/arcane/pull/5724) by @kmendell)
- check build workspace revision without reading files ([\#5710](https://github.com/getarcaneapp/arcane/pull/5710) by @kmendell)
- cut selective restore matching from 22 s to 12 ms ([\#5712](https://github.com/getarcaneapp/arcane/pull/5712) by @kmendell)
- load the swarm stack list about 2x faster by fetching services and engine info in parallel ([\#5729](https://github.com/getarcaneapp/arcane/pull/5729) by @kmendell)
- open deep pages of the all-images findings list up to 4x faster ([\#5748](https://github.com/getarcaneapp/arcane/pull/5748) by @kmendell)
- stop loading the code editor on every page ([\#5746](https://github.com/getarcaneapp/arcane/pull/5746) by @kmendell)
- stop building an unused HTML entity table at startup ([\#5744](https://github.com/getarcaneapp/arcane/pull/5744) by @kmendell)
- list templates without deep-copying each one ([\#5741](https://github.com/getarcaneapp/arcane/pull/5741) by @kmendell)
- look up updates only for untracked Compose containers ([\#5742](https://github.com/getarcaneapp/arcane/pull/5742) by @kmendell)
- open new projects and stacks from a template without waiting twice ([\#5739](https://github.com/getarcaneapp/arcane/pull/5739) by @kmendell)
- open registry pages about 2x faster by loading details and contents together ([\#5743](https://github.com/getarcaneapp/arcane/pull/5743) by @kmendell)
- stop reformatting every disk label on each dashboard update ([\#5750](https://github.com/getarcaneapp/arcane/pull/5750) by @kmendell)
- speed up backend CI tests with sharding and caching ([\#5753](https://github.com/getarcaneapp/arcane/pull/5753) by @kmendell)
- stop scanning the whole repository for every backed up file ([\#5738](https://github.com/getarcaneapp/arcane/pull/5738) by @kmendell)
- skip database writes for users that did not change ([\#5740](https://github.com/getarcaneapp/arcane/pull/5740) by @kmendell)
- match each group member once per sync instead of once per group ([\#5749](https://github.com/getarcaneapp/arcane/pull/5749) by @kmendell)
- save job progress faster by checking only the run that changed ([\#5752](https://github.com/getarcaneapp/arcane/pull/5752) by @kmendell)
- load the volume backup policy page without scanning every backup ([\#5745](https://github.com/getarcaneapp/arcane/pull/5745) by @kmendell)
- keep long operation logs fast while they stream ([\#5751](https://github.com/getarcaneapp/arcane/pull/5751) by @kmendell)
- check pending images in parallel before an update run ([\#5747](https://github.com/getarcaneapp/arcane/pull/5747) by @kmendell)
- speed up E2E tests ([\#5756](https://github.com/getarcaneapp/arcane/pull/5756) by @kmendell)
- stop recalculating every environment color for each label ([\#5790](https://github.com/getarcaneapp/arcane/pull/5790) by @kmendell)
- skip unused file hashes and projects in the sync list ([\#5792](https://github.com/getarcaneapp/arcane/pull/5792) by @kmendell)
- load the project backup policy page without scanning every backup ([\#5791](https://github.com/getarcaneapp/arcane/pull/5791) by @kmendell)
- log in once per request when reading tags and attestations ([\#5798](https://github.com/getarcaneapp/arcane/pull/5798) by @kmendell)
- stop loading the YAML parser on the dashboard ([\#5793](https://github.com/getarcaneapp/arcane/pull/5793) by @kmendell)
- list webhooks without asking Docker for saved container names ([\#5795](https://github.com/getarcaneapp/arcane/pull/5795) by @kmendell)
- stop re-measuring the whole network diagram on every container change ([\#5794](https://github.com/getarcaneapp/arcane/pull/5794) by @kmendell)
- show the login form sooner by loading its data in parallel ([\#5800](https://github.com/getarcaneapp/arcane/pull/5800) by @kmendell)
- open remote templates one round trip faster ([\#5797](https://github.com/getarcaneapp/arcane/pull/5797) by @kmendell)
- stop restyling everything inside a moved widget, split or log row ([\#5802](https://github.com/getarcaneapp/arcane/pull/5802) by @kmendell)
- pack plugins for many platforms in parallel ([\#5803](https://github.com/getarcaneapp/arcane/pull/5803) by @kmendell)
- load backup history without comparing the whole repo for each commit ([\#5801](https://github.com/getarcaneapp/arcane/pull/5801) by @kmendell)
- speed up git backups by saving the index once ([\#5796](https://github.com/getarcaneapp/arcane/pull/5796) by @kmendell)
- skip compose parsing for templates without an icon ([\#5799](https://github.com/getarcaneapp/arcane/pull/5799) by @kmendell)
- open backup folders faster by listing files and types together ([\#5805](https://github.com/getarcaneapp/arcane/pull/5805) by @kmendell)
- load project tabs only when they are opened ([\#5804](https://github.com/getarcaneapp/arcane/pull/5804) by @kmendell)
- stop tables saving unchanged preferences on every visit ([\#5817](https://github.com/getarcaneapp/arcane/pull/5817) by @kmendell)
- load the nodes page faster by checking 32 agents at a time ([\#5814](https://github.com/getarcaneapp/arcane/pull/5814) by @kmendell)
- send one status update per burst of health checks ([\#5813](https://github.com/getarcaneapp/arcane/pull/5813) by @kmendell)
- load the containers page with one settings request per environment ([\#5810](https://github.com/getarcaneapp/arcane/pull/5810) by @kmendell)
- load the patching list without reading full scan results ([\#5818](https://github.com/getarcaneapp/arcane/pull/5818) by @kmendell)
- start, stop, and restart containers without listing them all first ([\#5819](https://github.com/getarcaneapp/arcane/pull/5819) by @kmendell)
- load all-environments pages faster by asking 32 agents at once ([\#5809](https://github.com/getarcaneapp/arcane/pull/5809) by @kmendell)
- stop the Updating badge border using CPU while it moves ([\#5820](https://github.com/getarcaneapp/arcane/pull/5820) by @kmendell)
- build tabs only when they are opened ([\#5815](https://github.com/getarcaneapp/arcane/pull/5815) by @kmendell)
- check all agents at once when deleting a git repository or S3 destination ([\#5816](https://github.com/getarcaneapp/arcane/pull/5816) by @kmendell)

### CLI - Performance improvements

- find a volume backup by ID without checking every volume ([\#5812](https://github.com/getarcaneapp/arcane/pull/5812) by @kmendell)
- find names faster by searching agents in parallel ([\#5811](https://github.com/getarcaneapp/arcane/pull/5811) by @kmendell)

### Documentation

- mark plugin code execution as out of scope in security policy ([\#5761](https://github.com/getarcaneapp/arcane/pull/5761) by @kmendell)
- add vulnerability report template and prefer GitHub advisories ([\#5884](https://github.com/getarcaneapp/arcane/pull/5884) by @kmendell)
- require affected package in vulnerability report template ([fb9c617](https://github.com/getarcaneapp/arcane/commit/fb9c617453002bb61c2a08a8f9c46d58124bdeb2) by @kmendell)
- move affected package field to a note in vulnerability template ([9bc22af](https://github.com/getarcaneapp/arcane/commit/9bc22afaec14a6aa9eda47b6bd59c6cb83df0870) by @kmendell)

### Other

- use updated const with derived ([1f694d0](https://github.com/getarcaneapp/arcane/commit/1f694d0e83b89184f4407b371aede771111f323a) by @kmendell)
- block self-redeploy across all update paths ([\#5617](https://github.com/getarcaneapp/arcane/pull/5617) by @kmendell)
- pull project images through deployment image operations ([\#5616](https://github.com/getarcaneapp/arcane/pull/5616) by @kmendell)
- create GitOps-linked projects in one transaction ([\#5618](https://github.com/getarcaneapp/arcane/pull/5618) by @kmendell)
- reuse image service for local image checks in containers ([\#5620](https://github.com/getarcaneapp/arcane/pull/5620) by @kmendell)
- route all Docker image pulls through one shared pull ([\#5621](https://github.com/getarcaneapp/arcane/pull/5621) by @kmendell)
- resolve the volume helper image in one shared place ([\#5622](https://github.com/getarcaneapp/arcane/pull/5622) by @kmendell)
- pull vulnerability-gated updates once ([\#5623](https://github.com/getarcaneapp/arcane/pull/5623) by @kmendell)
- drop the image pull planner production never runs ([\#5625](https://github.com/getarcaneapp/arcane/pull/5625) by @kmendell)
- delete the unused system prune service method ([\#5678](https://github.com/getarcaneapp/arcane/pull/5678) by @kmendell)
- redesign agent update dialog with log viewer ([\#5703](https://github.com/getarcaneapp/arcane/pull/5703) by @kmendell)
- use class arrays instead of class: directives ([6677e3b](https://github.com/getarcaneapp/arcane/commit/6677e3b1218a44f923a4f8bb9e61c6ded0c9bf19) by @kmendell)
- remove unused plugin registry setting and message ([\#5773](https://github.com/getarcaneapp/arcane/pull/5773) by @kmendell)
- handle plugin replies in one place ([\#5770](https://github.com/getarcaneapp/arcane/pull/5770) by @kmendell)
- prune flaky and low-value backend tests ([\#5874](https://github.com/getarcaneapp/arcane/pull/5874) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.4.2...v3.5.0

## v3.4.2

### Bug fixes

- forget tunnel state when environment is deleted ([\#5543](https://github.com/getarcaneapp/arcane/pull/5543) by @kmendell)
- name the manager user when an agent activity is cancelled ([\#5553](https://github.com/getarcaneapp/arcane/pull/5553) by @jmrplens)
- refuse an invalid swarm stack name before saving its source ([\#5547](https://github.com/getarcaneapp/arcane/pull/5547) by @jmrplens)
- name swarm tasks and report only their real errors ([\#5549](https://github.com/getarcaneapp/arcane/pull/5549) by @jmrplens)
- send Live Activities for all environments ([\#5542](https://github.com/getarcaneapp/arcane/pull/5542) by @kmendell)
- validate user form password against configured min length ([\#5559](https://github.com/getarcaneapp/arcane/pull/5559) by @kmendell)
- skip client cert request for browser TLS handshakes ([\#5572](https://github.com/getarcaneapp/arcane/pull/5572) by @kmendell)
- answer 503 with the reason when a tested environment is unreachable ([\#5555](https://github.com/getarcaneapp/arcane/pull/5555) by @jmrplens)
- ignore idle browse helpers when reporting a volume in use ([\#5551](https://github.com/getarcaneapp/arcane/pull/5551) by @jmrplens)
- keep secret variables in memory only ([\#5573](https://github.com/getarcaneapp/arcane/pull/5573) by @kmendell)
- read the agent's deploy stream in remote project webhooks ([\#5578](https://github.com/getarcaneapp/arcane/pull/5578) by @jmrplens)
- keep the reason when swarm init or leave fails ([\#5576](https://github.com/getarcaneapp/arcane/pull/5576) by @jmrplens)
- answer 409 when a group IdP mapping already exists ([\#5584](https://github.com/getarcaneapp/arcane/pull/5584) by @jmrplens)
- upload empty files to the build workspace ([\#5582](https://github.com/getarcaneapp/arcane/pull/5582) by @jmrplens)
- answer 404 for a backup of a volume that does not exist ([\#5580](https://github.com/getarcaneapp/arcane/pull/5580) by @jmrplens)

### CLI - Bug fixes

- resolve projects by name before fetching details ([\#5509](https://github.com/getarcaneapp/arcane/pull/5509) by @kmendell)

### Performance improvements

- memoize container table selection lookups ([\#5496](https://github.com/getarcaneapp/arcane/pull/5496) by @kmendell)
- prune activity store state for removed activities ([\#5497](https://github.com/getarcaneapp/arcane/pull/5497) by @kmendell)
- compare root revalidation against cached query data ([\#5498](https://github.com/getarcaneapp/arcane/pull/5498) by @kmendell)
- batch project ID lookups when sampling container metrics ([\#5499](https://github.com/getarcaneapp/arcane/pull/5499) by @kmendell)
- preallocate merged environment page slice ([\#5500](https://github.com/getarcaneapp/arcane/pull/5500) by @kmendell)
- apply saved container prefs on first list request ([\#5501](https://github.com/getarcaneapp/arcane/pull/5501) by @kmendell)
- share workspace tree grouping and sorting ([\#5502](https://github.com/getarcaneapp/arcane/pull/5502) by @kmendell)
- add lower(email) index on users ([\#5503](https://github.com/getarcaneapp/arcane/pull/5503) by @kmendell)
- load global admins once per LDAP sync ([\#5504](https://github.com/getarcaneapp/arcane/pull/5504) by @kmendell)
- batch diagnostic log updates per animation frame ([\#5505](https://github.com/getarcaneapp/arcane/pull/5505) by @kmendell)
- skip unchanged local template syncs ([\#5506](https://github.com/getarcaneapp/arcane/pull/5506) by @kmendell)
- cache source build lookups per container inventory ([\#5507](https://github.com/getarcaneapp/arcane/pull/5507) by @kmendell)
- reuse snapshot listing from repository open ([\#5510](https://github.com/getarcaneapp/arcane/pull/5510) by @kmendell)
- check swarm hostname access once per batch ([\#5508](https://github.com/getarcaneapp/arcane/pull/5508) by @kmendell)
- add events environment/severity index ([\#5511](https://github.com/getarcaneapp/arcane/pull/5511) by @kmendell)
- read workspace files into a presized buffer ([\#5512](https://github.com/getarcaneapp/arcane/pull/5512) by @kmendell)
- track container stats history only when needed ([\#5515](https://github.com/getarcaneapp/arcane/pull/5515) by @kmendell)
- batch unavailable feature marking across environments ([\#5514](https://github.com/getarcaneapp/arcane/pull/5514) by @kmendell)
- reuse status query for environments selection ([\#5513](https://github.com/getarcaneapp/arcane/pull/5513) by @kmendell)
- sweep stale virtualizer item size cache entries ([\#5517](https://github.com/getarcaneapp/arcane/pull/5517) by @kmendell)
- rebuild activities once per snapshot refresh ([\#5519](https://github.com/getarcaneapp/arcane/pull/5519) by @kmendell)
- filter protected builds in memory when pruning history ([\#5520](https://github.com/getarcaneapp/arcane/pull/5520) by @kmendell)
- drop feature state for removed environments ([\#5518](https://github.com/getarcaneapp/arcane/pull/5518) by @kmendell)
- add index and union query for recent events by type ([\#5522](https://github.com/getarcaneapp/arcane/pull/5522) by @kmendell)
- filter already-patched scans in a single query ([\#5523](https://github.com/getarcaneapp/arcane/pull/5523) by @kmendell)
- cache effective permissions per user snapshot ([\#5525](https://github.com/getarcaneapp/arcane/pull/5525) by @kmendell)
- avoid duplicate row copies in grouped container lists ([\#5527](https://github.com/getarcaneapp/arcane/pull/5527) by @kmendell)
- cache image platform inspections per scan ([\#5526](https://github.com/getarcaneapp/arcane/pull/5526) by @kmendell)
- share image inspects and skip redundant compose pulls ([\#5524](https://github.com/getarcaneapp/arcane/pull/5524) by @kmendell)
- cache parsed compose YAML per editor document ([\#5528](https://github.com/getarcaneapp/arcane/pull/5528) by @kmendell)
- use static SQL for container and project history ([\#5529](https://github.com/getarcaneapp/arcane/pull/5529) by @kmendell)
- map event records inline when paginating ([\#5530](https://github.com/getarcaneapp/arcane/pull/5530) by @kmendell)
- reuse shared podman status query on dashboard ([\#5531](https://github.com/getarcaneapp/arcane/pull/5531) by @kmendell)
- use set lookup when discovering known snapshots ([\#5532](https://github.com/getarcaneapp/arcane/pull/5532) by @kmendell)
- coalesce concurrent runtime detection probes ([\#5533](https://github.com/getarcaneapp/arcane/pull/5533) by @kmendell)
- reuse planned checkout for bidirectional push ([\#5535](https://github.com/getarcaneapp/arcane/pull/5535) by @kmendell)
- share one variable load across sync batches ([\#5537](https://github.com/getarcaneapp/arcane/pull/5537) by @kmendell)
- use TanStack rowsById for table display entries ([\#5538](https://github.com/getarcaneapp/arcane/pull/5538) by @kmendell)
- render log HTML lazily per row ([\#5536](https://github.com/getarcaneapp/arcane/pull/5536) by @kmendell)
- prioritize unchecked CVEs in EPSS sync query ([\#5539](https://github.com/getarcaneapp/arcane/pull/5539) by @kmendell)
- reuse image inventory for environment summary ([\#5541](https://github.com/getarcaneapp/arcane/pull/5541) by @kmendell)
- invalidate only affected container update queries ([\#5544](https://github.com/getarcaneapp/arcane/pull/5544) by @kmendell)
- index activities by id during snapshot reconcile ([\#5545](https://github.com/getarcaneapp/arcane/pull/5545) by @kmendell)
- match project query events without scanning cache ([\#5556](https://github.com/getarcaneapp/arcane/pull/5556) by @kmendell)
- parse SSE stream chunks by line instead of by character ([\#5557](https://github.com/getarcaneapp/arcane/pull/5557) by @kmendell)
- batch feature store updates across environments ([\#5558](https://github.com/getarcaneapp/arcane/pull/5558) by @kmendell)
- invalidate change queries in a single pass ([\#5560](https://github.com/getarcaneapp/arcane/pull/5560) by @kmendell)
- dedupe podman kube sources with a Set ([\#5562](https://github.com/getarcaneapp/arcane/pull/5562) by @kmendell)
- invalidate environment settings queries in one pass ([\#5561](https://github.com/getarcaneapp/arcane/pull/5561) by @kmendell)
- skip relaying unchanged environment change cursors ([\#5563](https://github.com/getarcaneapp/arcane/pull/5563) by @kmendell)
- index vulnerability ignore match columns ([\#5564](https://github.com/getarcaneapp/arcane/pull/5564) by @kmendell)
- re-query oldest metric sample each prune pass ([\#5565](https://github.com/getarcaneapp/arcane/pull/5565) by @kmendell)
- batch insert events in one query ([\#5566](https://github.com/getarcaneapp/arcane/pull/5566) by @kmendell)
- use map lookups when finding orphaned backups ([\#5567](https://github.com/getarcaneapp/arcane/pull/5567) by @kmendell)
- skip total recount for unfiltered vulnerability list ([\#5568](https://github.com/getarcaneapp/arcane/pull/5568) by @kmendell)
- fetch nodes, networks, and tasks concurrently ([\#5571](https://github.com/getarcaneapp/arcane/pull/5571) by @kmendell)
- coalesce concurrent network list calls ([\#5569](https://github.com/getarcaneapp/arcane/pull/5569) by @kmendell)
- batch scan live activities and delay short ones ([\#5570](https://github.com/getarcaneapp/arcane/pull/5570) by @kmendell)

### Other

- share status and count persistence ([\#5540](https://github.com/getarcaneapp/arcane/pull/5540) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.4.1...v3.4.2

## v3.4.1

### Bug fixes

- apply configured sync limits to existing syncs ([\#5458](https://github.com/getarcaneapp/arcane/pull/5458) by @kmendell)
- reclaim leftover actor host registration on startup ([\#5459](https://github.com/getarcaneapp/arcane/pull/5459) by @kmendell)
- refresh secret providers on a schedule ([5eee503](https://github.com/getarcaneapp/arcane/commit/5eee503442df537c2954254739d0a5e7011acd70) by @kmendell)
- copy scanned map when replacing compose name cache ([\#5463](https://github.com/getarcaneapp/arcane/pull/5463) by @kmendell)
- disable disk usage and stats by default on QNAP Docker ([\#5466](https://github.com/getarcaneapp/arcane/pull/5466) by @kmendell)
- hide recovered repeated failures from attention list ([\#5464](https://github.com/getarcaneapp/arcane/pull/5464) by @kmendell)
- resync agent variables immediately on tunnel reconnect ([\#5467](https://github.com/getarcaneapp/arcane/pull/5467) by @kmendell)
- add refresh all providers button to secrets page ([a7d2901](https://github.com/getarcaneapp/arcane/commit/a7d290103afc1587b71a01a72bf4f1e7ac037572) by @kmendell)
- send MD5 checksums for S3 uploads to support Object Lock ([\#5470](https://github.com/getarcaneapp/arcane/pull/5470) by @kmendell)
- allow selecting tools image version ([\#5471](https://github.com/getarcaneapp/arcane/pull/5471) by @kmendell)
- report volume workspace ACFS check failures as 503 ([\#5472](https://github.com/getarcaneapp/arcane/pull/5472) by @kmendell)
- check every local image tag alias for updates ([\#5473](https://github.com/getarcaneapp/arcane/pull/5473) by @kmendell)
- virtualize operation watch log lines to cap memory ([\#5476](https://github.com/getarcaneapp/arcane/pull/5476) by @kmendell)
- resume project watch logs after reconnect ([\#5477](https://github.com/getarcaneapp/arcane/pull/5477) by @kmendell)

### Performance improvements

- build log viewer display entries incrementally ([\#5479](https://github.com/getarcaneapp/arcane/pull/5479) by @kmendell)
- add activity list order index ([\#5480](https://github.com/getarcaneapp/arcane/pull/5480) by @kmendell)
- stream vulnerability risk rows instead of loading all ([\#5478](https://github.com/getarcaneapp/arcane/pull/5478) by @kmendell)
- cache slim inspect metrics for container resources ([\#5481](https://github.com/getarcaneapp/arcane/pull/5481) by @kmendell)
- bound project runtime image inspections across projects ([\#5483](https://github.com/getarcaneapp/arcane/pull/5483) by @kmendell)
- batch user list role, group, and permission queries ([\#5482](https://github.com/getarcaneapp/arcane/pull/5482) by @kmendell)
- load image update records for the current page only ([\#5484](https://github.com/getarcaneapp/arcane/pull/5484) by @kmendell)
- decode Rustic snapshot listings in a single pass ([\#5485](https://github.com/getarcaneapp/arcane/pull/5485) by @kmendell)
- return volume container names in detail response ([\#5486](https://github.com/getarcaneapp/arcane/pull/5486) by @kmendell)
- derive environment store values once ([\#5487](https://github.com/getarcaneapp/arcane/pull/5487) by @kmendell)
- batch role and group count queries in list endpoints ([\#5488](https://github.com/getarcaneapp/arcane/pull/5488) by @kmendell)
- batch image update notified writes ([\#5489](https://github.com/getarcaneapp/arcane/pull/5489) by @kmendell)
- reuse known total when paginating gitops syncs ([\#5490](https://github.com/getarcaneapp/arcane/pull/5490) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.4.0...v3.4.1

## v3.4.0

### New features

- link event log resources to their detail pages ([\#5325](https://github.com/getarcaneapp/arcane/pull/5325) by @Mczubi)
- add metrics history, host usage in the agents list, and threshold alerts ([\#5254](https://github.com/getarcaneapp/arcane/pull/5254) by @cristhianwon)
- add dedicated agent listener and agent URL settings ([\#5353](https://github.com/getarcaneapp/arcane/pull/5353) by @kmendell)
- add attach to container main process terminal ([\#5355](https://github.com/getarcaneapp/arcane/pull/5355) by @kmendell)
- track swarm manager for worker agents and retire departed ones ([\#5358](https://github.com/getarcaneapp/arcane/pull/5358) by @kmendell)
- add host CPU, memory, and disk temperature monitoring ([\#5354](https://github.com/getarcaneapp/arcane/pull/5354) by @thiagoalcav)
- notify on container OOM kills, crashes and failing health checks ([\#5326](https://github.com/getarcaneapp/arcane/pull/5326) by @Mczubi)
- add external secret sources for variables ([\#4861](https://github.com/getarcaneapp/arcane/pull/4861) by @kmendell)
- add automated image patch refresh and deploy ([\#5366](https://github.com/getarcaneapp/arcane/pull/5366) by @kmendell)
- add column visibility to dashboard environments table ([\#5384](https://github.com/getarcaneapp/arcane/pull/5384) by @kmendell)
- add compose revision history with restore ([\#5382](https://github.com/getarcaneapp/arcane/pull/5382) by @kmendell)
- back up external bind mounts in project backups ([\#5385](https://github.com/getarcaneapp/arcane/pull/5385) by @kmendell)
- add gitops drift checks, git credentials, and webhook targets ([\#5389](https://github.com/getarcaneapp/arcane/pull/5389) by @kmendell)
- add Quadlet preview, journal, and editor checks ([\#5390](https://github.com/getarcaneapp/arcane/pull/5390) by @kmendell)
- prune old image after successful update ([\#5393](https://github.com/getarcaneapp/arcane/pull/5393) by @kmendell)
- revamp automations settings into per-job panels ([\#5398](https://github.com/getarcaneapp/arcane/pull/5398) by @kmendell)
- add build defaults and panel layout to environment settings ([\#5399](https://github.com/getarcaneapp/arcane/pull/5399) by @kmendell)
- add dashboard network widget and disk thresholds ([\#5410](https://github.com/getarcaneapp/arcane/pull/5410) by @kmendell)
- add custom HTML templates for notification emails ([\#5397](https://github.com/getarcaneapp/arcane/pull/5397) by @cristhianwon)
- add custom commit message and default backup folder for GitOps syncs ([\#5444](https://github.com/getarcaneapp/arcane/pull/5444) by @kmendell)
- redesign updates overview with activity chart and failures ([\#5446](https://github.com/getarcaneapp/arcane/pull/5446) by @kmendell)

### Bug fixes

- link the image on the container detail overview ([\#5339](https://github.com/getarcaneapp/arcane/pull/5339) by @MaxWang007)
- require project export permission to read upload chunks ([\#5341](https://github.com/getarcaneapp/arcane/pull/5341) by @kmendell)
- cap generic webhook response body reads ([\#5343](https://github.com/getarcaneapp/arcane/pull/5343) by @kmendell)
- invalidate token cache when passkey MFA changes ([\#5345](https://github.com/getarcaneapp/arcane/pull/5345) by @kmendell)
- validate websocket origin scheme and host ([\#5342](https://github.com/getarcaneapp/arcane/pull/5342) by @kmendell)
- push new branch when backup commit is empty ([\#5344](https://github.com/getarcaneapp/arcane/pull/5344) by @kmendell)
- block service accounts from interactive-only auth features ([\#5347](https://github.com/getarcaneapp/arcane/pull/5347) by @kmendell)
- keep local image when service pull fails ([\#5349](https://github.com/getarcaneapp/arcane/pull/5349) by @kmendell)
- honor compose override in directory git syncs ([\#5350](https://github.com/getarcaneapp/arcane/pull/5350) by @kmendell)
- copy rustic secrets into the secrets volume on podman ([\#5351](https://github.com/getarcaneapp/arcane/pull/5351) by @kmendell)
- bind environment API keys to their own environment ([\#5359](https://github.com/getarcaneapp/arcane/pull/5359) by @kmendell)
- let agents table name column size to content ([\#5361](https://github.com/getarcaneapp/arcane/pull/5361) by @kmendell)
- show live host stats in agents table ([\#5363](https://github.com/getarcaneapp/arcane/pull/5363) by @kmendell)
- skip registry fallback on daemon DNS lookup errors ([\#5364](https://github.com/getarcaneapp/arcane/pull/5364) by @kmendell)
- move generated TLS certs and push signing to ML-DSA-87 ([\#5365](https://github.com/getarcaneapp/arcane/pull/5365) by @kmendell)
- create the default builds directory at startup ([\#5368](https://github.com/getarcaneapp/arcane/pull/5368) by @jmrplens)
- return 400 when an API key, template or webhook name is missing ([\#5374](https://github.com/getarcaneapp/arcane/pull/5374) by @jmrplens)
- report the live swarm state in the swarm status ([\#5372](https://github.com/getarcaneapp/arcane/pull/5372) by @jmrplens)
- stop volume helpers before removing project volumes ([\#5378](https://github.com/getarcaneapp/arcane/pull/5378) by @jmrplens)
- keep early cancels of handler activities from being lost ([\#5371](https://github.com/getarcaneapp/arcane/pull/5371) by @jmrplens)
- take the sort column from the model field ([\#5376](https://github.com/getarcaneapp/arcane/pull/5376) by @jmrplens)
- bump builds module to v0.6.5 ([\#5386](https://github.com/getarcaneapp/arcane/pull/5386) by @kmendell)
- prevent project compose editor collapse at high zoom ([\#5392](https://github.com/getarcaneapp/arcane/pull/5392) by @ptyork)
- give icon-only buttons accessible names and tooltips by default ([\#5401](https://github.com/getarcaneapp/arcane/pull/5401) by @ptyork)
- attribute proxied agent actions to the manager user ([\#5408](https://github.com/getarcaneapp/arcane/pull/5408) by @kmendell)
- use exponential backoff for short registry retry-after ([\#5409](https://github.com/getarcaneapp/arcane/pull/5409) by @kmendell)
- reject quadlet edits outside the Podman install directory ([\#5411](https://github.com/getarcaneapp/arcane/pull/5411) by @kmendell)
- retry image pulls on registry rate limits ([\#5412](https://github.com/getarcaneapp/arcane/pull/5412) by @kmendell)
- relax scheme checks in WebSocket origin validation ([\#5416](https://github.com/getarcaneapp/arcane/pull/5416) by @kmendell)
- handle legacy mobile push keys and surface repair warning ([\#5417](https://github.com/getarcaneapp/arcane/pull/5417) by @kmendell)
- prevent failed patch deployments from auto-redeploying ([\#5418](https://github.com/getarcaneapp/arcane/pull/5418) by @kmendell)
- translate group_add keep-groups for podman compose ([\#5431](https://github.com/getarcaneapp/arcane/pull/5431) by @kmendell)
- reload systemd when quadlet unit is not loaded ([\#5432](https://github.com/getarcaneapp/arcane/pull/5432) by @kmendell)
- use pod network mode for backup containers on Podman ([\#5433](https://github.com/getarcaneapp/arcane/pull/5433) by @kmendell)
- prevent update status popover clipping on narrow screens ([\#5436](https://github.com/getarcaneapp/arcane/pull/5436) by @kmendell)
- support raw env_file format in compose projects ([\#5443](https://github.com/getarcaneapp/arcane/pull/5443) by @kmendell)
- match exact bind mount options and dotdot-prefixed child paths ([\#5439](https://github.com/getarcaneapp/arcane/pull/5439) by @751836594)
- prevent whitespace bypass of Trivy token re-entry ([\#5445](https://github.com/getarcaneapp/arcane/pull/5445) by @kmendell)
- strip endpoint URL schemes case-insensitively ([\#5449](https://github.com/getarcaneapp/arcane/pull/5449) by @751836594)
- prepend default scheme before parsing schemeless webhook URLs ([\#5448](https://github.com/getarcaneapp/arcane/pull/5448) by @751836594)
- parse RFC3339 offset timestamps and empty timestamped log lines ([\#5450](https://github.com/getarcaneapp/arcane/pull/5450) by @751836594)

### Performance improvements

- reduce backend test memory by releasing services and DBs ([\#5360](https://github.com/getarcaneapp/arcane/pull/5360) by @kmendell)

### Other

- migrate git operations to go-git v6 ([\#5362](https://github.com/getarcaneapp/arcane/pull/5362) by @kmendell)
- reorder project tabs and improve workspace layout on smaller screens ([\#5383](https://github.com/getarcaneapp/arcane/pull/5383) by @kmendell)
- alias internal domain imports as <domain>Internal ([\#5387](https://github.com/getarcaneapp/arcane/pull/5387) by @kmendell)
- replace stretchr testify with go-openapi testify ([\#5388](https://github.com/getarcaneapp/arcane/pull/5388) by @kmendell)
- bump kit modules and use their consolidated types ([\#5394](https://github.com/getarcaneapp/arcane/pull/5394) by @kmendell)
- migrate cenkalti/backoff from v5 to v7 ([23edf7d](https://github.com/getarcaneapp/arcane/commit/23edf7d02223b19be1514f9d9e97d316b6ebc3d6) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.3.1...v3.4.0

## v3.3.1

### Bug fixes

- keep disk usage fresh and speed up container list paging ([\#5320](https://github.com/getarcaneapp/arcane/pull/5320) by @kmendell)
- remove backup progress banners and simplify storage stats ([\#5321](https://github.com/getarcaneapp/arcane/pull/5321) by @kmendell)
- show GitHub release notes link when no release is found ([\#5329](https://github.com/getarcaneapp/arcane/pull/5329) by @kmendell)
- replace stale trivy containers that block slot names ([\#5328](https://github.com/getarcaneapp/arcane/pull/5328) by @kmendell)
- copy project volumes before moving project directory ([\#5330](https://github.com/getarcaneapp/arcane/pull/5330) by @kmendell)
- honor build directive when deploying projects ([\#5336](https://github.com/getarcaneapp/arcane/pull/5336) by @kmendell)
- make page header padding and titles consistent ([\#5337](https://github.com/getarcaneapp/arcane/pull/5337) by @kmendell)

### Other

- use Mona Sans Display and Mona Sans Mono fonts ([\#5327](https://github.com/getarcaneapp/arcane/pull/5327) by @kmendell)
- use Solar icon set across frontend icons ([\#5332](https://github.com/getarcaneapp/arcane/pull/5332) by @kmendell)
- update Docker brand icon to simple-icons logo ([\#5335](https://github.com/getarcaneapp/arcane/pull/5335) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.3.0...v3.3.1

## v3.3.0

### New features

- add redeploy policy with never option ([\#5202](https://github.com/getarcaneapp/arcane/pull/5202) by @kmendell)
- rebuild Git-built images when their upstream changes ([\#5218](https://github.com/getarcaneapp/arcane/pull/5218) by @EthanC)
- add overview tab summarizing container update history ([\#5227](https://github.com/getarcaneapp/arcane/pull/5227) by @kmendell)
- sign agent mTLS and TLS certs with ML-DSA-87 ([\#5229](https://github.com/getarcaneapp/arcane/pull/5229) by @kmendell)
- add hover tooltips to updates trend chart ([\#5233](https://github.com/getarcaneapp/arcane/pull/5233) by @kmendell)
- load global variables and COMPOSE_FILE into stacks as projects do ([\#5215](https://github.com/getarcaneapp/arcane/pull/5215) by @Laval13)
- show affected stacks and containers ([\#5122](https://github.com/getarcaneapp/arcane/pull/5122) by @ahlner)
- add global agent filter to sidebar ([\#5282](https://github.com/getarcaneapp/arcane/pull/5282) by @kmendell)
- filter containers by status from stat cards ([\#5286](https://github.com/getarcaneapp/arcane/pull/5286) by @kmendell)
- move agent filter beside sidebar logo as icon button ([4467bc5](https://github.com/getarcaneapp/arcane/commit/4467bc598fb530c9dfa3a7ae385ba833f2111f03) by @kmendell)
- pause log autoscroll when scrolled up ([\#5285](https://github.com/getarcaneapp/arcane/pull/5285) by @kmendell)
- toggle agents in filter, hide agent column when alone ([022e7cf](https://github.com/getarcaneapp/arcane/commit/022e7cff6a3a0d5a4a922a4dc4aa2ef6d7e48a25) by @kmendell)
- add global quick search palette ([\#5291](https://github.com/getarcaneapp/arcane/pull/5291) by @kmendell)
- add quick search button to sidebar ([\#5295](https://github.com/getarcaneapp/arcane/pull/5295) by @kmendell)
- add group by environment to containers table ([\#5296](https://github.com/getarcaneapp/arcane/pull/5296) by @kmendell)
- colorize agent update log viewer ([\#5297](https://github.com/getarcaneapp/arcane/pull/5297) by @kmendell)
- search all resources in quick search ([\#5298](https://github.com/getarcaneapp/arcane/pull/5298) by @kmendell)
- show backup storage statistics on the backups page ([\#5065](https://github.com/getarcaneapp/arcane/pull/5065) by @neurekadev)
- verify a recovery key against every backup repository ([\#5112](https://github.com/getarcaneapp/arcane/pull/5112) by @neurekadev)
- add force update for swarm services and stacks ([\#5314](https://github.com/getarcaneapp/arcane/pull/5314) by @kmendell)
- back up and restore PostgreSQL system databases ([\#5316](https://github.com/getarcaneapp/arcane/pull/5316) by @kmendell)

### Bug fixes

- adjust shell background and glass tint ([\#5181](https://github.com/getarcaneapp/arcane/pull/5181) by @kmendell)
- freeze newest digest and skip opted-out containers in auto-update ([\#5182](https://github.com/getarcaneapp/arcane/pull/5182) by @kmendell)
- drop runtime identity in-process instead of re-exec ([\#5187](https://github.com/getarcaneapp/arcane/pull/5187) by @kmendell)
- add system font fallbacks before CJK in font stacks ([\#5188](https://github.com/getarcaneapp/arcane/pull/5188) by @kmendell)
- seed project editor from cached project detail ([\#5189](https://github.com/getarcaneapp/arcane/pull/5189) by @kmendell)
- fetch disk usage on Podman without the dead state filter ([\#5198](https://github.com/getarcaneapp/arcane/pull/5198) by @kmendell)
- copy Rustic secrets through a holder volume ([\#5201](https://github.com/getarcaneapp/arcane/pull/5201) by @kmendell)
- keep the image platforms when a stack update reuses its digest ([\#5214](https://github.com/getarcaneapp/arcane/pull/5214) by @Laval13)
- drop deleted containers from Needs attention ([\#5221](https://github.com/getarcaneapp/arcane/pull/5221) by @MaxWang007)
- accept host:port in ARCANE_LISTEN ([\#5226](https://github.com/getarcaneapp/arcane/pull/5226) by @kmendell)
- decode swarm service update specs with duration nanoseconds ([\#5228](https://github.com/getarcaneapp/arcane/pull/5228) by @kmendell)
- skip up-to-date environments in update all ([\#5205](https://github.com/getarcaneapp/arcane/pull/5205) by @kmendell)
- normalize Podman disk usage image rows ([\#5231](https://github.com/getarcaneapp/arcane/pull/5231) by @kmendell)
- pull latest image tags during redeploy under missing policy ([\#5230](https://github.com/getarcaneapp/arcane/pull/5230) by @kmendell)
- keep sync baseline when switching to a descendant branch ([\#5232](https://github.com/getarcaneapp/arcane/pull/5232) by @kmendell)
- name unwritable projects directory in gitops sync errors ([\#5234](https://github.com/getarcaneapp/arcane/pull/5234) by @kmendell)
- pass image check results into auto-update apply step ([\#5235](https://github.com/getarcaneapp/arcane/pull/5235) by @kmendell)
- invalidate user cache after passkey MFA changes ([\#5241](https://github.com/getarcaneapp/arcane/pull/5241) by @kmendell)
- keep auto-update busy when source updates are pending ([\#5245](https://github.com/getarcaneapp/arcane/pull/5245) by @kmendell)
- honor COMPOSE_FILE and env files in swarm stack deploys ([\#5240](https://github.com/getarcaneapp/arcane/pull/5240) by @kmendell)
- lock legacy agent CA retirement and end trust on restart ([\#5253](https://github.com/getarcaneapp/arcane/pull/5253) by @kmendell)
- flag release-tag agents behind manager as updatable ([\#5252](https://github.com/getarcaneapp/arcane/pull/5252) by @kmendell)
- cap swarm stack table preference keys and payload size ([\#5255](https://github.com/getarcaneapp/arcane/pull/5255) by @kmendell)
- keep the server logs stream open past entries it cannot encode ([\#5251](https://github.com/getarcaneapp/arcane/pull/5251) by @jmrplens)
- sync OIDC name and email on every login ([\#5256](https://github.com/getarcaneapp/arcane/pull/5256) by @kmendell)
- keep gitops sync baseline when branch switch check fails ([\#5257](https://github.com/getarcaneapp/arcane/pull/5257) by @kmendell)
- sanitize agent cert DNS names to a single label ([\#5267](https://github.com/getarcaneapp/arcane/pull/5267) by @kmendell)
- detect Podman containers and prefer agent labels for self lookup ([\#5268](https://github.com/getarcaneapp/arcane/pull/5268) by @kmendell)
- keep Windows bind mount paths intact in compose loading ([\#5270](https://github.com/getarcaneapp/arcane/pull/5270) by @kmendell)
- reject unknown system prune modes ([\#5261](https://github.com/getarcaneapp/arcane/pull/5261) by @jmrplens)
- cache volume sizes and measure them in the background ([\#5147](https://github.com/getarcaneapp/arcane/pull/5147) by @neurekadev)
- warn before leaving pages with unsaved edits ([\#5266](https://github.com/getarcaneapp/arcane/pull/5266) by @kmendell)
- wrap long log lines instead of overflowing ([\#5271](https://github.com/getarcaneapp/arcane/pull/5271) by @kmendell)
- reject unknown git repository auth settings ([\#5263](https://github.com/getarcaneapp/arcane/pull/5263) by @jmrplens)
- raise log line cap to match tail setting ([\#5272](https://github.com/getarcaneapp/arcane/pull/5272) by @kmendell)
- confirm before removing mobile notification devices ([\#5273](https://github.com/getarcaneapp/arcane/pull/5273) by @kmendell)
- use Docker daemon registry mirrors for image lookups ([\#5269](https://github.com/getarcaneapp/arcane/pull/5269) by @kmendell)
- keep Arcane's internal volumes when deleting a container with its volumes ([\#5250](https://github.com/getarcaneapp/arcane/pull/5250) by @jmrplens)
- resolve stale network mode when recreating containers ([\#5274](https://github.com/getarcaneapp/arcane/pull/5274) by @kmendell)
- keep container shell session across tab switches ([\#5275](https://github.com/getarcaneapp/arcane/pull/5275) by @kmendell)
- keep other instances' volume helpers in the startup cleanup ([\#5262](https://github.com/getarcaneapp/arcane/pull/5262) by @jmrplens)
- allow tag updates for bidirectional GitOps projects ([\#5276](https://github.com/getarcaneapp/arcane/pull/5276) by @kmendell)
- enable template registries created without the enabled field ([\#5279](https://github.com/getarcaneapp/arcane/pull/5279) by @jmrplens)
- keep git repositories that gitops syncs use when syncing from the manager ([\#5249](https://github.com/getarcaneapp/arcane/pull/5249) by @jmrplens)
- allow removing S3 destinations whose bucket is gone ([\#5281](https://github.com/getarcaneapp/arcane/pull/5281) by @kmendell)
- refuse disabled users before passkey, recovery and OIDC logins ([\#5280](https://github.com/getarcaneapp/arcane/pull/5280) by @jmrplens)
- disable editor popups on touch devices ([\#5288](https://github.com/getarcaneapp/arcane/pull/5288) by @kmendell)
- show log search on mobile in logs panels ([\#5287](https://github.com/getarcaneapp/arcane/pull/5287) by @kmendell)
- keep container logs state across tab switches ([\#5289](https://github.com/getarcaneapp/arcane/pull/5289) by @kmendell)
- show pull policy in project redeploy confirm ([\#5290](https://github.com/getarcaneapp/arcane/pull/5290) by @kmendell)
- remove another instance's abandoned Rustic secrets volumes ([\#5284](https://github.com/getarcaneapp/arcane/pull/5284) by @jmrplens)
- confirm before leaving swarm or rotating join tokens ([\#5302](https://github.com/getarcaneapp/arcane/pull/5302) by @kmendell)
- prevent double save and warn on unsaved role edits ([\#5305](https://github.com/getarcaneapp/arcane/pull/5305) by @kmendell)
- confirm before removing template registries ([\#5304](https://github.com/getarcaneapp/arcane/pull/5304) by @kmendell)
- remove summary stat cards from updates page ([\#5306](https://github.com/getarcaneapp/arcane/pull/5306) by @kmendell)
- confirm destructive swarm node actions and show errors ([\#5303](https://github.com/getarcaneapp/arcane/pull/5303) by @kmendell)
- confirm before leaving volume page with unsaved edits ([\#5307](https://github.com/getarcaneapp/arcane/pull/5307) by @kmendell)
- return to login when cancelling OIDC MFA challenge ([\#5308](https://github.com/getarcaneapp/arcane/pull/5308) by @kmendell)
- confirm IdP mapping deletes and guard unsaved group edits ([\#5309](https://github.com/getarcaneapp/arcane/pull/5309) by @kmendell)
- always name environments in containerd store warning ([\#5310](https://github.com/getarcaneapp/arcane/pull/5310) by @kmendell)
- guard unsaved Podman kube and quadlet edits ([\#5311](https://github.com/getarcaneapp/arcane/pull/5311) by @kmendell)
- keep swarm and quadlet logs mounted across tab switches ([\#5312](https://github.com/getarcaneapp/arcane/pull/5312) by @kmendell)
- show role and environment names on account page ([\#5315](https://github.com/getarcaneapp/arcane/pull/5315) by @kmendell)
- apply environment filter to events and add clear all ([\#5313](https://github.com/getarcaneapp/arcane/pull/5313) by @kmendell)

### Other

- store UI preferences on the user account in database ([\#5193](https://github.com/getarcaneapp/arcane/pull/5193) by @kmendell)
- show updates row actions as inline icon buttons ([\#5200](https://github.com/getarcaneapp/arcane/pull/5200) by @kmendell)
- move group by options into own menu ([\#5301](https://github.com/getarcaneapp/arcane/pull/5301) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.2.1...v3.3.0

## v3.2.1

### Bug fixes

- exclude buildx volumes from volume backup schedules ([\#5063](https://github.com/getarcaneapp/arcane/pull/5063) by @neurekadev)
- Answer an invalid proxy action with 400 instead of 403 ([\#5050](https://github.com/getarcaneapp/arcane/pull/5050) by @WTFitsmemyself)
- record local activity tracking and align project update permissions ([\#5049](https://github.com/getarcaneapp/arcane/pull/5049) by @aloneangel45)
- serve agent health check over unix socket ([\#5072](https://github.com/getarcaneapp/arcane/pull/5072) by @kmendell)
- let global project backup schedules exclude volumes ([\#5057](https://github.com/getarcaneapp/arcane/pull/5057) by @neurekadev)
- resolve ECR registry credentials for the image update check ([\#5053](https://github.com/getarcaneapp/arcane/pull/5053) by @btajuddin)
- try every matching registry credential when pulling images ([\#5080](https://github.com/getarcaneapp/arcane/pull/5080) by @kmendell)
- block self password changes through user update endpoint ([\#5083](https://github.com/getarcaneapp/arcane/pull/5083) by @kmendell)
- limit unauthenticated agent tunnel register message size ([\#5084](https://github.com/getarcaneapp/arcane/pull/5084) by @kmendell)
- validate cron schedules the way the scheduler parses them ([\#5086](https://github.com/getarcaneapp/arcane/pull/5086) by @kmendell)
- keep Rustic secrets out of container environment ([\#5085](https://github.com/getarcaneapp/arcane/pull/5085) by @kmendell)
- bump Rustic to v0.12.0 for its prune data-loss fix ([\#5077](https://github.com/getarcaneapp/arcane/pull/5077) by @neurekadev)
- time out env restore after cancelled validation ([\#5087](https://github.com/getarcaneapp/arcane/pull/5087) by @kmendell)
- compare cached agent tokens in constant time ([\#5089](https://github.com/getarcaneapp/arcane/pull/5089) by @kmendell)
- enforce upload size limit on legacy multipart uploads ([\#5088](https://github.com/getarcaneapp/arcane/pull/5088) by @kmendell)
- rate limit password change and reauth endpoints ([\#5093](https://github.com/getarcaneapp/arcane/pull/5093) by @kmendell)
- reschedule cleanup jobs when their intervals change ([\#5094](https://github.com/getarcaneapp/arcane/pull/5094) by @kmendell)
- reject git repository URLs with embedded passwords ([\#5090](https://github.com/getarcaneapp/arcane/pull/5090) by @kmendell)
- skip auto-heal restarts for containers being updated ([\#5095](https://github.com/getarcaneapp/arcane/pull/5095) by @kmendell)
- allow dot-prefixed file names in git path validation ([\#5100](https://github.com/getarcaneapp/arcane/pull/5100) by @kmendell)
- delete project image updates when destroying a project ([\#5098](https://github.com/getarcaneapp/arcane/pull/5098) by @kmendell)
- make the markdown preview toggle match editor controls ([\#5079](https://github.com/getarcaneapp/arcane/pull/5079) by @neurekadev)
- prune old image patch history during event cleanup ([db45976](https://github.com/getarcaneapp/arcane/commit/db45976220e4346be57f11caae5aa8671cc9f6d4) by @kmendell)
- sign OIDC state and require a nonce on callback ([b1fb209](https://github.com/getarcaneapp/arcane/commit/b1fb20980bd837b4be7f65603230fdaa020faf1b) by @kmendell)
- defer table row mounting to cut navigation lag ([\#5105](https://github.com/getarcaneapp/arcane/pull/5105) by @kmendell)
- answer 404 or 405 for unmapped proxied routes, not 403 ([\#5109](https://github.com/getarcaneapp/arcane/pull/5109) by @kmendell)
- redeploy GitOps projects after pushing local compose edits ([\#5110](https://github.com/getarcaneapp/arcane/pull/5110) by @kmendell)
- respect pull policy when redeploying projects ([\#5116](https://github.com/getarcaneapp/arcane/pull/5116) by @kmendell)
- pass OPENDAL_ENABLE_VIRTUAL_HOST_STYLE to Rustic ([\#5108](https://github.com/getarcaneapp/arcane/pull/5108) by @aloneangel45)
- rate limit OIDC device code and token endpoints ([\#5119](https://github.com/getarcaneapp/arcane/pull/5119) by @kmendell)
- close websockets when their session is revoked ([\#5120](https://github.com/getarcaneapp/arcane/pull/5120) by @kmendell)
- run global project backups on remote environments ([\#5106](https://github.com/getarcaneapp/arcane/pull/5106) by @kmendell)
- show agents that fail requests as not responding ([\#5126](https://github.com/getarcaneapp/arcane/pull/5126) by @kmendell)
- finish project rollback when request is cancelled ([\#5132](https://github.com/getarcaneapp/arcane/pull/5132) by @kmendell)
- keep first agent disconnect reason and record lost connections ([\#5130](https://github.com/getarcaneapp/arcane/pull/5130) by @kmendell)
- reject project paths outside configured roots ([\#5135](https://github.com/getarcaneapp/arcane/pull/5135) by @kmendell)
- allow deleting binary files in workspaces ([\#5125](https://github.com/getarcaneapp/arcane/pull/5125) by @neurekadev)
- refuse to remove projects root when destroying a project ([\#5133](https://github.com/getarcaneapp/arcane/pull/5133) by @kmendell)
- don't let a deleted new file hide a later edit ([\#5137](https://github.com/getarcaneapp/arcane/pull/5137) by @neurekadev)
- stop websocket fallback on agent registration rejection ([\#5142](https://github.com/getarcaneapp/arcane/pull/5142) by @kmendell)
- apply SELinux label=disable fallback to system recovery helper ([\#5145](https://github.com/getarcaneapp/arcane/pull/5145) by @aloneangel45)
- include all containers in environment automations ([\#5160](https://github.com/getarcaneapp/arcane/pull/5160) by @kmendell)
- keep an edit to a file renamed into a deleted path ([\#5157](https://github.com/getarcaneapp/arcane/pull/5157) by @fuadsn)
- stage edited text on every overwrite upload of a file ([\#5158](https://github.com/getarcaneapp/arcane/pull/5158) by @fuadsn)
- show a message when a log stream has no output yet ([\#5162](https://github.com/getarcaneapp/arcane/pull/5162) by @kmendell)
- mark row environment fields read-only in the API schema ([\#5170](https://github.com/getarcaneapp/arcane/pull/5170) by @jmrplens)
- report compose load errors in the project update check ([\#5169](https://github.com/getarcaneapp/arcane/pull/5169) by @jmrplens)
- store explicit zero sync limits and backupOnSave on create ([\#5168](https://github.com/getarcaneapp/arcane/pull/5168) by @jmrplens)
- skip disabled repositories in gitops syncs ([\#5172](https://github.com/getarcaneapp/arcane/pull/5172) by @kmendell)
- warn when projects directory is not mounted into container ([\#5173](https://github.com/getarcaneapp/arcane/pull/5173) by @kmendell)
- warn when image patching lacks containerd store ([\#5174](https://github.com/getarcaneapp/arcane/pull/5174) by @kmendell)

### Performance improvements

- open backups pages without waiting for backup history ([\#5061](https://github.com/getarcaneapp/arcane/pull/5061) by @neurekadev)
- mount table rows in frame budget to cut click lag ([\#5113](https://github.com/getarcaneapp/arcane/pull/5113) by @kmendell)
- dedupe compose file and env reads in project details ([\#5144](https://github.com/getarcaneapp/arcane/pull/5144) by @kmendell)
- speed up slow e2e tests ([\#5151](https://github.com/getarcaneapp/arcane/pull/5151) by @kmendell)
- batch container icon metadata and update info per page ([\#5152](https://github.com/getarcaneapp/arcane/pull/5152) by @kmendell)
- remove stale topology cache and batch volume and sync lookups ([\#5153](https://github.com/getarcaneapp/arcane/pull/5153) by @kmendell)

### Documentation

- have agents read the contributing guidelines ([\#5117](https://github.com/getarcaneapp/arcane/pull/5117) by @neurekadev)

### Other

- remove unused scheduler Reschedule methods ([\#5101](https://github.com/getarcaneapp/arcane/pull/5101) by @kmendell)
- remove unused client and endpoint helpers ([\#5102](https://github.com/getarcaneapp/arcane/pull/5102) by @kmendell)
- remove dead auth, environment, and OIDC code ([\#5103](https://github.com/getarcaneapp/arcane/pull/5103) by @kmendell)
- back up and restore volumes, projects, and the system with exact file checks ([\#5092](https://github.com/getarcaneapp/arcane/pull/5092) by @neurekadev)
- remove unused ExtractRegistryHost and reuse retention days ([\#5118](https://github.com/getarcaneapp/arcane/pull/5118) by @kmendell)
- build project metadata env once per request ([\#5141](https://github.com/getarcaneapp/arcane/pull/5141) by @kmendell)
- remove dead agent tunnel protocol fields ([\#5140](https://github.com/getarcaneapp/arcane/pull/5140) by @kmendell)
- embed manager URL in agent enrollment tokens ([\#5131](https://github.com/getarcaneapp/arcane/pull/5131) by @kmendell)
- remove unused failure messages from project operations ([\#5143](https://github.com/getarcaneapp/arcane/pull/5143) by @kmendell)
- consolidate shared editors and byte formatting ([\#5148](https://github.com/getarcaneapp/arcane/pull/5148) by @kmendell)
- move compose diagnostics helper into test utils ([\#5149](https://github.com/getarcaneapp/arcane/pull/5149) by @kmendell)
- split timeouts into individual settings ([\#5161](https://github.com/getarcaneapp/arcane/pull/5161) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.2.0...v3.2.1

## v3.2.0

### New features

- support labeled project URLs in x-arcane.urls ([\#4931](https://github.com/getarcaneapp/arcane/pull/4931) by @kmendell)
- add container terminal user and auto shell selection ([\#4936](https://github.com/getarcaneapp/arcane/pull/4936) by @kmendell)
- pretty-print well-known container and service labels ([\#4941](https://github.com/getarcaneapp/arcane/pull/4941) by @kmendell)
- export and import projects with their volumes ([\#4888](https://github.com/getarcaneapp/arcane/pull/4888) by @neurekadev)
- add opt-in mode for auto-update and auto-heal ([\#4947](https://github.com/getarcaneapp/arcane/pull/4947) by @Tim-Sc)
- let the manager run without its own Docker (ARCANE_LOCAL_DOCKER_ENABLED) ([\#4993](https://github.com/getarcaneapp/arcane/pull/4993) by @DominikZublasing)
- back up and restore projects with their volumes ([\#4995](https://github.com/getarcaneapp/arcane/pull/4995) by @neurekadev)
- schedule project backups per project or globally ([\#4996](https://github.com/getarcaneapp/arcane/pull/4996) by @neurekadev)
- add a build history shortcut to build image page ([\#5014](https://github.com/getarcaneapp/arcane/pull/5014) by @huzky-v)
- render markdown files in workspace views ([\#5011](https://github.com/getarcaneapp/arcane/pull/5011) by @neurekadev)
- show Swarm task hostnames in the container list ([\#5012](https://github.com/getarcaneapp/arcane/pull/5012) by @martincortina)
- back up Arcane only in system backups ([a1572a7](https://github.com/getarcaneapp/arcane/commit/a1572a7d41bcf81440350a1f76d324b10447107c) by @neurekadev)
- add user groups and group role assignments ([\#5028](https://github.com/getarcaneapp/arcane/pull/5028) by @kmendell)
- add resource-level permissions and edge forwarding ([\#5029](https://github.com/getarcaneapp/arcane/pull/5029) by @kmendell)
- add OIDC/LDAP group claim mappings and project picker ([\#5030](https://github.com/getarcaneapp/arcane/pull/5030) by @kmendell)

### Bug fixes

- harden webhook pagination, volume restores, and sync errors ([\#4912](https://github.com/getarcaneapp/arcane/pull/4912) by @kmendell)
- add missing bulk image pull and project destroy actions ([\#4914](https://github.com/getarcaneapp/arcane/pull/4914) by @kmendell)
- bump copacetic to v0.3.0 ([\#4934](https://github.com/getarcaneapp/arcane/pull/4934) by @kmendell)
- move update banner click handler to tooltip trigger ([\#4935](https://github.com/getarcaneapp/arcane/pull/4935) by @kmendell)
- show one summary toast for batched update results ([\#4937](https://github.com/getarcaneapp/arcane/pull/4937) by @kmendell)
- send Slack notifications through shoutrrr service ([\#4938](https://github.com/getarcaneapp/arcane/pull/4938) by @kmendell)
- stop project and container pages reading stale route data ([\#4939](https://github.com/getarcaneapp/arcane/pull/4939) by @kmendell)
- clone build git refs including tags, custom refs, and SHAs ([\#4950](https://github.com/getarcaneapp/arcane/pull/4950) by @kmendell)
- skip pulling images that compose builds produce ([\#4953](https://github.com/getarcaneapp/arcane/pull/4953) by @kmendell)
- restore container-backed used-by display ([\#4951](https://github.com/getarcaneapp/arcane/pull/4951) by @ahlner)
- create .env and override files from the file dialog ([\#4956](https://github.com/getarcaneapp/arcane/pull/4956) by @kmendell)
- skip running container sizes when loading disk usage ([\#4957](https://github.com/getarcaneapp/arcane/pull/4957) by @kmendell)
- keep code editor text selection usable on touch devices ([\#4958](https://github.com/getarcaneapp/arcane/pull/4958) by @kmendell)
- detect Arcane container on TrueNAS via mountinfo ([\#4959](https://github.com/getarcaneapp/arcane/pull/4959) by @kmendell)
- harden postgres schema timestamps and api key uniqueness ([\#4960](https://github.com/getarcaneapp/arcane/pull/4960) by @kmendell)
- upgrade copacetic to v0.3.1 ([\#4961](https://github.com/getarcaneapp/arcane/pull/4961) by @kmendell)
- discover local backups after Arcane's data volume is lost ([\#4966](https://github.com/getarcaneapp/arcane/pull/4966) by @neurekadev)
- report rejected registry credentials as bad request ([\#4968](https://github.com/getarcaneapp/arcane/pull/4968) by @kmendell)
- skip gitops sync runs when the remote branch is unchanged ([\#4969](https://github.com/getarcaneapp/arcane/pull/4969) by @kmendell)
- disambiguate duplicate PIDs in process table rows ([\#4976](https://github.com/getarcaneapp/arcane/pull/4976) by @kralonur)
- check upgrade permission in every environment an upgrade job targets ([\#4979](https://github.com/getarcaneapp/arcane/pull/4979) by @kmendell)
- require permission in every environment for multi-environment actions ([\#4980](https://github.com/getarcaneapp/arcane/pull/4980) by @kmendell)
- show processes on podman when ps is missing ([\#4986](https://github.com/getarcaneapp/arcane/pull/4986) by @kralonur)
- allow bidirectional gitops sync without an existing project ([\#4987](https://github.com/getarcaneapp/arcane/pull/4987) by @kmendell)
- skip image update tags without a matching platform ([\#4991](https://github.com/getarcaneapp/arcane/pull/4991) by @kmendell)
- update projects from webhooks only when a new image exists ([\#4982](https://github.com/getarcaneapp/arcane/pull/4982) by @neurekadev)
- only send changed project files on save ([\#5008](https://github.com/getarcaneapp/arcane/pull/5008) by @TRPostma)
- update image tag variables in .env instead of rewriting compose.yaml ([\#5009](https://github.com/getarcaneapp/arcane/pull/5009) by @neurekadev)
- update follower services when an image variable changes ([e93232a](https://github.com/getarcaneapp/arcane/commit/e93232a24b553969a3aead0b8eb40fc1e34b6ce5) by @kmendell)
- stop blocking compose updates on schema validation errors ([\#5019](https://github.com/getarcaneapp/arcane/pull/5019) by @kmendell)
- show first error in bulk action toasts ([\#5022](https://github.com/getarcaneapp/arcane/pull/5022) by @kmendell)
- cap daemon digest fallback to half the remaining deadline ([\#5023](https://github.com/getarcaneapp/arcane/pull/5023) by @kmendell)
- size environments widget for cards board view ([\#5027](https://github.com/getarcaneapp/arcane/pull/5027) by @kmendell)
- explain permission errors when project files are not writable ([\#5043](https://github.com/getarcaneapp/arcane/pull/5043) by @kmendell)
- retry locked project snapshots during gitops backup ([\#5044](https://github.com/getarcaneapp/arcane/pull/5044) by @kmendell)
- include restart dependents when namespacing compose projects ([\#5046](https://github.com/getarcaneapp/arcane/pull/5046) by @kmendell)

### CLI - Bug fixes

- update projects only when a new image exists ([\#4985](https://github.com/getarcaneapp/arcane/pull/4985) by @neurekadev)

### Performance improvements

- speed up image update scanning across registries ([\#4970](https://github.com/getarcaneapp/arcane/pull/4970) by @kmendell)
- reuse digests and cache registry auth during image update checks ([\#4972](https://github.com/getarcaneapp/arcane/pull/4972) by @kmendell)
- lazy load editor language packs and split frontend chunks ([\#4973](https://github.com/getarcaneapp/arcane/pull/4973) by @kmendell)
- batch image update activity messages and release links ([\#4978](https://github.com/getarcaneapp/arcane/pull/4978) by @kmendell)
- skip manager-only middleware, routes, and services on agents ([\#4992](https://github.com/getarcaneapp/arcane/pull/4992) by @kmendell)
- reduce job status memory allocation spikes ([\#5041](https://github.com/getarcaneapp/arcane/pull/5041) by @kmendell)
- cache disk usage and skip redundant compose tag reconciliation ([\#5042](https://github.com/getarcaneapp/arcane/pull/5042) by @kmendell)
- parallelize page loads and patch target inspection ([\#5048](https://github.com/getarcaneapp/arcane/pull/5048) by @kmendell)

### Other

- remove duplicate function wrappers and update deps ([7417206](https://github.com/getarcaneapp/arcane/commit/7417206ef9379343a9ac337a9345b8f535528286) by @kmendell)
- use kits semver moodule ([0de0f9b](https://github.com/getarcaneapp/arcane/commit/0de0f9bc38cc580e81c21f842856bd517e124a94) by @kmendell)
- cleanup some ui elements ([695d770](https://github.com/getarcaneapp/arcane/commit/695d770ae97a4df93d34dd059bffd32f92173801) by @kmendell)
- export, import and transfer projects through the shared backup capture ([\#4999](https://github.com/getarcaneapp/arcane/pull/4999) by @neurekadev)
- back up and restore volumes through the shared backup engine ([\#5000](https://github.com/getarcaneapp/arcane/pull/5000) by @neurekadev)
- back up and restore Arcane through the shared backup engine ([\#5001](https://github.com/getarcaneapp/arcane/pull/5001) by @neurekadev)
- keep every backup schedule in the shared policy table ([\#5002](https://github.com/getarcaneapp/arcane/pull/5002) by @neurekadev)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.1.1...v3.2.0

## v3.1.1

### Bug fixes

- quote download filenames and share download flow ([\#4871](https://github.com/getarcaneapp/arcane/pull/4871) by @kmendell)
- skip update checks for Podman localhost images ([\#4873](https://github.com/getarcaneapp/arcane/pull/4873) by @kmendell)
- run overlapping scheduled system backups in turn instead of skipping ([\#4876](https://github.com/getarcaneapp/arcane/pull/4876) by @neurekadev)
- support Compose job runs in projects ([\#4877](https://github.com/getarcaneapp/arcane/pull/4877) by @kmendell)
- align table row action button and hover corners ([\#4882](https://github.com/getarcaneapp/arcane/pull/4882) by @kmendell)
- restore a new volume's root owner and mode from the archive ([\#4887](https://github.com/getarcaneapp/arcane/pull/4887) by @neurekadev)
- set up frontend telemetry reactively instead of blocking load ([\#4891](https://github.com/getarcaneapp/arcane/pull/4891) by @kmendell)
- align container create and edit page headers ([\#4892](https://github.com/getarcaneapp/arcane/pull/4892) by @kmendell)
- skip missing volumes in project transfer and archive validation ([\#4893](https://github.com/getarcaneapp/arcane/pull/4893) by @kmendell)
- clear pending redeploy when Arcane refuses to redeploy itself ([\#4905](https://github.com/getarcaneapp/arcane/pull/4905) by @astronaute77)
- mount Rustic CA bundle from the data dir instead of copying it into the container ([\#4875](https://github.com/getarcaneapp/arcane/pull/4875) by @neurekadev)
- show unreachable picked environments inline instead of erroring ([\#4908](https://github.com/getarcaneapp/arcane/pull/4908) by @kmendell)
- run overlapping scheduled backups of the same volume in turn ([\#4879](https://github.com/getarcaneapp/arcane/pull/4879) by @neurekadev)

### Other

- cleanup frontend queries and remove ky as http client ([4fbe070](https://github.com/getarcaneapp/arcane/commit/4fbe070017b6bc82119aeabd6ee0003dd4544125) by @kmendell)
- migrate Playwright E2E tests to vite-plus test runner ([\#4896](https://github.com/getarcaneapp/arcane/pull/4896) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.1.0...v3.1.1

## v3.1.0

### New features

- read image attestations from local daemon first ([28f9491](https://github.com/getarcaneapp/arcane/commit/28f949184f1c464f22135e27af00bfb728655b30) by @kmendell)
- track agent readiness with renewable leases ([\#4804](https://github.com/getarcaneapp/arcane/pull/4804) by @kmendell)
- add LDAP login and user sync ([\#4822](https://github.com/getarcaneapp/arcane/pull/4822) by @kmendell)
- aggregate environment data for remaining endpoints ([\#4829](https://github.com/getarcaneapp/arcane/pull/4829) by @kmendell)
- add project copy and move between environments ([\#4838](https://github.com/getarcaneapp/arcane/pull/4838) by @kmendell)
- create missing external resources during project transfer ([\#4858](https://github.com/getarcaneapp/arcane/pull/4858) by @kmendell)
- add adjustable background image blur ([\#4865](https://github.com/getarcaneapp/arcane/pull/4865) by @kmendell)

### Bug fixes

- re-enable goreleaser announce step on release ([\#4798](https://github.com/getarcaneapp/arcane/pull/4798) by @kmendell)
- retry short registry rate limits and drop schedule jitter ([\#4802](https://github.com/getarcaneapp/arcane/pull/4802) by @kmendell)
- return 400 for malformed references in the image update check ([\#4815](https://github.com/getarcaneapp/arcane/pull/4815) by @jmrplens)
- return 400 for unknown updater scope types ([\#4814](https://github.com/getarcaneapp/arcane/pull/4814) by @jmrplens)
- return 400 for invalid swarm address pools and specs ([\#4816](https://github.com/getarcaneapp/arcane/pull/4816) by @jmrplens)
- match federated issuers whose iss ends with a slash ([\#4811](https://github.com/getarcaneapp/arcane/pull/4811) by @jmrplens)
- return 400 for API key grants on unknown environments ([\#4813](https://github.com/getarcaneapp/arcane/pull/4813) by @jmrplens)
- sort database lists by json field names ([\#4809](https://github.com/getarcaneapp/arcane/pull/4809) by @jmrplens)
- keep encoded path segments when proxying to agent environments ([\#4807](https://github.com/getarcaneapp/arcane/pull/4807) by @jmrplens)
- unblock agent requests stalled by DB cursors and env lookups ([\#4832](https://github.com/getarcaneapp/arcane/pull/4832) by @kmendell)
- preserve executable mode in gitops backups ([\#4833](https://github.com/getarcaneapp/arcane/pull/4833) by @kmendell)
- tolerate already-removed images during prune ([\#4834](https://github.com/getarcaneapp/arcane/pull/4834) by @kmendell)
- fall back to KEV mirror when CISA feed fails ([\#4835](https://github.com/getarcaneapp/arcane/pull/4835) by @kmendell)
- compress JSON API responses with gzip ([\#4827](https://github.com/getarcaneapp/arcane/pull/4827) by @zichen0116)
- list only environments with updates in update-all plan ([\#4836](https://github.com/getarcaneapp/arcane/pull/4836) by @kmendell)
- prevent update-all dialog title text overlap ([\#4853](https://github.com/getarcaneapp/arcane/pull/4853) by @kmendell)
- skip rewriting unchanged compose on env-only project save ([\#4850](https://github.com/getarcaneapp/arcane/pull/4850) by @MaxWang007)
- wrap resource card footer metadata in grid view ([\#4854](https://github.com/getarcaneapp/arcane/pull/4854) by @kmendell)
- open SQLite read pool in agent mode ([\#4855](https://github.com/getarcaneapp/arcane/pull/4855) by @kmendell)
- show specific labels for activity center entries ([\#4859](https://github.com/getarcaneapp/arcane/pull/4859) by @kmendell)
- refresh version stream on image update events ([\#4860](https://github.com/getarcaneapp/arcane/pull/4860) by @kmendell)
- resume unsettled auto-update targets on retry ([\#4864](https://github.com/getarcaneapp/arcane/pull/4864) by @kmendell)

### Performance improvements

- reuse cached data for instant detail navigation ([\#4818](https://github.com/getarcaneapp/arcane/pull/4818) by @kmendell)

### Documentation

- describe GitOps sync and Git repository request fields ([\#4805](https://github.com/getarcaneapp/arcane/pull/4805) by @jmrplens)

### Other

- sync Crowdin translations through main before release ([\#4839](https://github.com/getarcaneapp/arcane/pull/4839) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.0.1...v3.1.0

## v3.0.1

### Bug fixes

- strip CR and LF from agent tunnel values in logs ([\#4771](https://github.com/getarcaneapp/arcane/pull/4771) by @kmendell)
- match digest-strategy containers to tag update records ([\#4772](https://github.com/getarcaneapp/arcane/pull/4772) by @kmendell)
- time out docker disk usage requests ([\#4774](https://github.com/getarcaneapp/arcane/pull/4774) by @kmendell)
- skip manager-only RBAC and OIDC backfills on agent startup ([\#4776](https://github.com/getarcaneapp/arcane/pull/4776) by @gongloo)
- skip global env file writes when unchanged or read-only ([\#4794](https://github.com/getarcaneapp/arcane/pull/4794) by @kmendell)
- reject legacy edge SPIFFE client certificates ([\#4795](https://github.com/getarcaneapp/arcane/pull/4795) by @kmendell)
- pass enabled features into Docker backend builds ([\#4793](https://github.com/getarcaneapp/arcane/pull/4793) by @kmendell)
- keep stack .env across git syncs and editor saves ([\#4783](https://github.com/getarcaneapp/arcane/pull/4783) by @NullishUsername)
- bump kit.getarcane.app/acfs to v0.10.3 ([\#4796](https://github.com/getarcaneapp/arcane/pull/4796) by @kmendell)
- copy Rustic CA bundle into container before start ([\#4797](https://github.com/getarcaneapp/arcane/pull/4797) by @kmendell)

### Performance improvements

- exclude embedded Scalar bundle when building without frontend ([\#4777](https://github.com/getarcaneapp/arcane/pull/4777) by @gongloo)
- avoid redundant SQLite prepared statement cache and read pool on agent ([\#4778](https://github.com/getarcaneapp/arcane/pull/4778) by @gongloo)
- skip manager-only scheduled jobs in agent mode ([\#4779](https://github.com/getarcaneapp/arcane/pull/4779) by @gongloo)

### Other

- remove newSelfUpdater preview and always verify updates ([\#4773](https://github.com/getarcaneapp/arcane/pull/4773) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v3.0.0...v3.0.1

## v3.0.0

### New features

- redesigned loading bar ([6b7ac72](https://github.com/getarcaneapp/arcane/commit/6b7ac728f9ca1e4f991161ab659ce577c36ec0e3) by @kmendell)
- animate status badges while updating or redeploying ([5442a9f](https://github.com/getarcaneapp/arcane/commit/5442a9f682ed3686d73d8206b574515e825b8b94) by @kmendell)
- stream upgrade progress and logs live for single and all-environment upgrades ([743a49e](https://github.com/getarcaneapp/arcane/commit/743a49eac18ff414e18a0ba4ac8d4b038253641b) by @kmendell)
- aggregate activities across all environments ([387b17c](https://github.com/getarcaneapp/arcane/commit/387b17ce103c5737d3ce30b1c52c8c8121b50e43) by @kmendell)
- redesign update status popovers for images and projects ([8fbf5b8](https://github.com/getarcaneapp/arcane/commit/8fbf5b83ed8d07a8c1b3ddb2ebbf785e9e2ea8ec) by @kmendell)
- center stats inside of stat ring ([7d04b16](https://github.com/getarcaneapp/arcane/commit/7d04b16007a220b6688e4bbed866fcd758998504) by @kmendell)
- pull risk score toward riskiest image and overdue KEV ([835b5ca](https://github.com/getarcaneapp/arcane/commit/835b5cad567fb5b535d53f94b38925cdefe0bbe1) by @kmendell)
- add grid view to list views ([fdc093c](https://github.com/getarcaneapp/arcane/commit/fdc093c82ea5a7ae8d41fd45dd3c8b3fde51d76d) by @kmendell)
- redesigned activity center ([32acf02](https://github.com/getarcaneapp/arcane/commit/32acf023861660ca758dc1848db11f14df6629fa) by @kmendell)
- show commit notes for next-channel updates ([b55472a](https://github.com/getarcaneapp/arcane/commit/b55472a3b113a5b8552a96bed50e138bfe9d48d2) by @kmendell)
- show release notes for image updates ([948386d](https://github.com/getarcaneapp/arcane/commit/948386d8ed1dc637e018940cc9ac2af235f3136b) by @kmendell)
- move all-environments limit to environments settings dialog ([f01697e](https://github.com/getarcaneapp/arcane/commit/f01697ee442ae1ea50c8b18a0e29127fff2973a8) by @kmendell)
- show health icons in container status column ([3910558](https://github.com/getarcaneapp/arcane/commit/3910558bdd88e4433f935c642299ea06dc391e95) by @kmendell)
- add toast position preference to account settings ([4bf7909](https://github.com/getarcaneapp/arcane/commit/4bf7909c088afde5545cba3537a3c7fc6e471121) by @kmendell)
- show memory usage amount in container stats ring ([29072e3](https://github.com/getarcaneapp/arcane/commit/29072e3b691aedbbf02ab5f772081b064a1d3e2f) by @kmendell)
- pick environment colors from a popover swatch ([a0abd9b](https://github.com/getarcaneapp/arcane/commit/a0abd9b775be128ab751d421e673e2991290b1d9) by @kmendell)
- add custom color dialog to environment color picker ([6163994](https://github.com/getarcaneapp/arcane/commit/6163994f0b2dde4a854d5f233a2bf1b4a741e03d) by @kmendell)
- add setting for parallel agent upgrades in Update all ([74f9187](https://github.com/getarcaneapp/arcane/commit/74f9187c3097a392cd9aed1c5be5b287d65100e1) by @kmendell)
- add syntax-highlighted code blocks to frontend ([611e826](https://github.com/getarcaneapp/arcane/commit/611e826d6e79745131401cdad0c2924340676801) by @kmendell)
- show memory ring in dashboard environments table ([66aae0d](https://github.com/getarcaneapp/arcane/commit/66aae0d6088938ae492d851736465733a44771ea) by @kmendell)
- move engine info to environment detail tab ([0902f7c](https://github.com/getarcaneapp/arcane/commit/0902f7c3434c8e8f3eb1de4000ca0beaa676a3ef) by @kmendell)
- add customizable dashboard widgets with saved layout ([5dcfc6c](https://github.com/getarcaneapp/arcane/commit/5dcfc6cd9fc68b77898b45ec89372667d7968998) by @kmendell)
- add free-form dashboard widget grid ([d0f0cf1](https://github.com/getarcaneapp/arcane/commit/d0f0cf1c580ccfe43ff4da8ad84863f4fe1f8083) by @kmendell)
- show reclaimable space per environment in dashboard ([9cde649](https://github.com/getarcaneapp/arcane/commit/9cde649cc016268b8f7dd2384f4b5fc6ab9698b4) by @kmendell)
- add glow hover state to dashboard list rows ([9547293](https://github.com/getarcaneapp/arcane/commit/9547293a38c6b0ecbf4c037619ef0cc5adca9130) by @kmendell)
- split settings into category pages and system area ([c628b0f](https://github.com/getarcaneapp/arcane/commit/c628b0f7b444db307d0268eb0789876b6d992adc) by @kmendell)
- show per-environment values in mixed settings popover ([3a811a0](https://github.com/getarcaneapp/arcane/commit/3a811a03370363e123f7a7076beb5895713b791c) by @kmendell)
- add context menus to code editor and workspace file tree ([86584e7](https://github.com/getarcaneapp/arcane/commit/86584e790b10d710624720066109bae15791e572) by @kmendell)
- add configurable editor tab width and inline environment picker ([5fdd04d](https://github.com/getarcaneapp/arcane/commit/5fdd04ddec46013fc79f47a1b580e036b19491f0) by @kmendell)
- show read-only environment prefix in project and stack headers ([40696ed](https://github.com/getarcaneapp/arcane/commit/40696ed8d6867ce74a76bf1f3f6b33db472c22d3) by @kmendell)
- add custom application theme import ([136c903](https://github.com/getarcaneapp/arcane/commit/136c903c0907638905dd6482dc767013328d2c41) by @kmendell)
- show job run details beside run list ([4701c63](https://github.com/getarcaneapp/arcane/commit/4701c639218617eed11d5db3ce6f7a88d4b852c8) by @kmendell)
- add configurable dashboard widgets and label filters ([8d4223f](https://github.com/getarcaneapp/arcane/commit/8d4223ffa9d2979cba1cb2e6405da445241c0cf5) by @kmendell)
- refresh component styling for tabs, badges, and tables ([617f012](https://github.com/getarcaneapp/arcane/commit/617f012c6af44466f29d3f2cc5063259be8fc9a9) by @kmendell)
- show agent host info and tunnel stats ([8378277](https://github.com/getarcaneapp/arcane/commit/8378277d0ee4c2dc769bec0769a17705233db85b) by @kmendell)
- accept PROXY protocol headers from trusted proxies ([054aa6b](https://github.com/getarcaneapp/arcane/commit/054aa6b38697a1b5f262bf8322a348e2349a48ba) by @kmendell)
- show scheduler timezone in automation schedule dialog ([283a612](https://github.com/getarcaneapp/arcane/commit/283a61276afba22882625076a52b3a6c48e16c88) by @kmendell)
- add restart action for environment agent tunnels ([d52ad50](https://github.com/getarcaneapp/arcane/commit/d52ad508136e1d4ca0944164c081b31a7e66b3f7) by @kmendell)
- add GitHub token for release notes lookup ([0e2dd1d](https://github.com/getarcaneapp/arcane/commit/0e2dd1d5d1129075acf7c94e4e11286095ffe87d) by @kmendell)
- migrate agents to use enrollment tokens with multiple uses ([\#4646](https://github.com/getarcaneapp/arcane/pull/4646) by @NullishUsername)
- allow global variables to be substitution-only ([\#4651](https://github.com/getarcaneapp/arcane/pull/4651) by @Dim145)
- show image created dates and versions in updates ([\#4665](https://github.com/getarcaneapp/arcane/pull/4665) by @kmendell)
- add interface, monospace, and code font preferences ([\#4666](https://github.com/getarcaneapp/arcane/pull/4666) by @kmendell)
- updated layout and design ([5a3fc6b](https://github.com/getarcaneapp/arcane/commit/5a3fc6b84f54bac4284b02f8c567a84c80d92a10) by @kmendell)
- prune unmanaged backups after a retention window ([\#4673](https://github.com/getarcaneapp/arcane/pull/4673) by @neurekadev)
- move editor status into tab strip and drop auto layout ([a5c97ea](https://github.com/getarcaneapp/arcane/commit/a5c97ea05f5f31129cfde9c9b0499fb067d1b0f1) by @kmendell)
- modernized log viewer ([4c8a574](https://github.com/getarcaneapp/arcane/commit/4c8a574aa6035e8620596dcc2ebc780870d536c6) by @kmendell)
- show Docker Hardened Image status from image labels ([\#4692](https://github.com/getarcaneapp/arcane/pull/4692) by @kmendell)
- hide sensitive values ([704c5ee](https://github.com/getarcaneapp/arcane/commit/704c5ee6421f4e54ccbf920e91f139ec59edcf3b) by @kmendell)
- update build workspace view ([18017b8](https://github.com/getarcaneapp/arcane/commit/18017b84c6eed6351a26dc59bbcf82bb09500b68) by @kmendell)
- show image update status and pull action on detail page ([\#4708](https://github.com/getarcaneapp/arcane/pull/4708) by @kmendell)
- add git repository provider for web links ([\#4710](https://github.com/getarcaneapp/arcane/pull/4710) by @kmendell)
- add env config for default admin username and password ([\#4709](https://github.com/getarcaneapp/arcane/pull/4709) by @kmendell)
- back up remote environments with system backups ([\#4715](https://github.com/getarcaneapp/arcane/pull/4715) by @kmendell)
- support multiple projects directories ([\#4740](https://github.com/getarcaneapp/arcane/pull/4740) by @kmendell)
- compose override selection and sync env variables ([\#4718](https://github.com/getarcaneapp/arcane/pull/4718) by @NullishUsername)
- add custom logo, favicon, and PWA icon uploads ([\#4746](https://github.com/getarcaneapp/arcane/pull/4746) by @kmendell)
- split password policy into granular settings ([\#4747](https://github.com/getarcaneapp/arcane/pull/4747) by @kmendell)
- add copy button to error and warning toasts ([\#4749](https://github.com/getarcaneapp/arcane/pull/4749) by @kmendell)
- block image updates that exceed vulnerability limits ([\#4760](https://github.com/getarcaneapp/arcane/pull/4760) by @kmendell)
- add agent update queue and update count to update-all dialog ([494e56e](https://github.com/getarcaneapp/arcane/commit/494e56e1d1b776d65dc8676e6d4edc29cc24cde7) by @kmendell)
- pull Git backup changes into linked projects ([\#4763](https://github.com/getarcaneapp/arcane/pull/4763) by @kmendell)

### Bug fixes

- update status badge design ([a0cf0dc](https://github.com/getarcaneapp/arcane/commit/a0cf0dc092f66112490530841c03fbecfaeb20d6) by @kmendell)
- shrink environment column to minimum width ([d6c91df](https://github.com/getarcaneapp/arcane/commit/d6c91df91571a15c60d0b5b41b78f8d7faf3c9b9) by @kmendell)
- show update available section on -beta builds ([f4c615b](https://github.com/getarcaneapp/arcane/commit/f4c615bd3c142ffee09bf369a75aa9819164aaae) by @kmendell)
- hide disabled environments from the dashboard ([da69ea6](https://github.com/getarcaneapp/arcane/commit/da69ea6b6a63cd13db8fb7fa08c35827461234f3) by @kmendell)
- cleanup update view ([ccb052b](https://github.com/getarcaneapp/arcane/commit/ccb052b6acb657e26f905511b180e4db7798bb84) by @kmendell)
- finalize upgrade jobs when manager was upgraded externally ([e63f8f5](https://github.com/getarcaneapp/arcane/commit/e63f8f5c218c7373db239786a159e4f38d0bf36c) by @kmendell)
- split digest references out of image repo tags ([bbb7fa8](https://github.com/getarcaneapp/arcane/commit/bbb7fa82d9f73002de01359997401b6403f35507) by @kmendell)
- auto-select repo, branch, and unbacked projects in gitops backup ([8f97870](https://github.com/getarcaneapp/arcane/commit/8f97870fb7a563a81b12fcc407e876e35d6d2fe8) by @kmendell)
- wait for agent tunnel and reconnect faster after drops ([1fd0dc2](https://github.com/getarcaneapp/arcane/commit/1fd0dc212f2f74bc011eeb9b797007e00329dbb8) by @kmendell)
- compute container CPU from the last cached sample ([153e00d](https://github.com/getarcaneapp/arcane/commit/153e00d5d0d46734af779c156dd6f98995510092) by @kmendell)
- stop browser autofill on Trivy and Depot credential fields ([7c3e8a5](https://github.com/getarcaneapp/arcane/commit/7c3e8a50f187b8a1f2b25b8970f704e78bd58c60) by @kmendell)
- keep gitops sync draft defaults from settings refetches ([079211f](https://github.com/getarcaneapp/arcane/commit/079211f3366555d679b5fad857db6816f5d87811) by @kmendell)
- return field-level validation errors for invalid input ([17ce4ad](https://github.com/getarcaneapp/arcane/commit/17ce4ada1ecd99f906d3035a1cbdf364b20cff85) by @kmendell)
- stabilize table layout and log viewer rendering ([dc4b0c1](https://github.com/getarcaneapp/arcane/commit/dc4b0c106feac68e407db47fb6ab572d5ce4ce10) by @kmendell)
- keep project dirty state and volume workspace in sync ([f29922a](https://github.com/getarcaneapp/arcane/commit/f29922a4cce95691f0b5a2eec0798581f69b1d31) by @kmendell)
- preserve current version when seeding after snapshots ([b4b5965](https://github.com/getarcaneapp/arcane/commit/b4b5965cf333b9f9336004e2e39308de013b82ce) by @kmendell)
- show env file when server already has env content ([36cf97c](https://github.com/getarcaneapp/arcane/commit/36cf97c501f510a9b32cccdf1087e86214036eb1) by @kmendell)
- hide navigation for users with no permissions ([e6b98a5](https://github.com/getarcaneapp/arcane/commit/e6b98a5779561f9d4e468f525e2a5eeaa86a7d1d) by @kmendell)
- make theme picker more minimal ([12650c6](https://github.com/getarcaneapp/arcane/commit/12650c6533f35b0f67637719eb7f2f888ab83b2c) by @kmendell)
- skip events queries without events:read permission ([21a014c](https://github.com/getarcaneapp/arcane/commit/21a014c70f2cf8558898bd2b98e29c078da89d5e) by @kmendell)
- shut down OpenTelemetry meter provider on app stop ([353ab2a](https://github.com/getarcaneapp/arcane/commit/353ab2af06ad25571cd8761e85261d3d5545863d) by @kmendell)
- stop layout and security loads from failing on query errors ([7174532](https://github.com/getarcaneapp/arcane/commit/71745328c4ac50c163507b9c448af9811f404596) by @kmendell)
- exec runtime identity in place instead of a child process ([51f9bb4](https://github.com/getarcaneapp/arcane/commit/51f9bb4a2ebe30cf51aa3dcda3744ba046f60e4d) by @kmendell)
- persist workspace file deletes on project and volume pages ([1070cd9](https://github.com/getarcaneapp/arcane/commit/1070cd9b894c65382e209d782c971a14cfd587c7) by @kmendell)
- give scheduled disk usage its own timeout and fall back to direct prune ([\#4641](https://github.com/getarcaneapp/arcane/pull/4641) by @kmendell)
- keep the Rustic image during prune and stagger repository prune per instance ([0971972](https://github.com/getarcaneapp/arcane/commit/097197275b2ad040a0b0522975eff230f22183cd) by @kmendell)
- only resolve changed images when saving a stack ([2a69649](https://github.com/getarcaneapp/arcane/commit/2a69649b186f004149fa1c6b9f0497a61ab23e2e) by @kmendell)
- show real path and uid/gid when a compose file is not writable ([f93a51d](https://github.com/getarcaneapp/arcane/commit/f93a51decb0d3144c524da484990db3983b97cdb) by @kmendell)
- correct podman host tracking and container unit resolution ([\#4643](https://github.com/getarcaneapp/arcane/pull/4643) by @kmendell)
- redeploy a synced commit that never finished deploying ([\#4644](https://github.com/getarcaneapp/arcane/pull/4644) by @kmendell)
- drop whole-run deadline for scoped updates and return partial results ([7960d6a](https://github.com/getarcaneapp/arcane/commit/7960d6ac8a003a337115ed289767231f0e8df2d4) by @kmendell)
- always dispatch agent notifications over the tunnel ([22fbc2c](https://github.com/getarcaneapp/arcane/commit/22fbc2ce80439816e554419a72fd2354901d6de9) by @kmendell)
- show versions or short digests in every message format ([6ea76d7](https://github.com/getarcaneapp/arcane/commit/6ea76d7c783b97b1621f8381948a1376473f969b) by @kmendell)
- list volume backups from all environments ([\#4649](https://github.com/getarcaneapp/arcane/pull/4649) by @kmendell)
- keep stats samples past the freshness window so CPU sort stays fast ([\#4658](https://github.com/getarcaneapp/arcane/pull/4658) by @somaz94)
- skip result verification for pending self-updates ([\#4661](https://github.com/getarcaneapp/arcane/pull/4661) by @kmendell)
- remove duplicated otel data and only send useful metrics ([796f04f](https://github.com/getarcaneapp/arcane/commit/796f04f6c6edb85996de56ea41af0d401fced817) by @kmendell)
- send hostnames for agent tunnel ([43d2cb5](https://github.com/getarcaneapp/arcane/commit/43d2cb5370e747a7cc25b1b6cb41823d1827e3fd) by @kmendell)
- keep exactly "Backups to keep" volume backups ([\#4675](https://github.com/getarcaneapp/arcane/pull/4675) by @neurekadev)
- blur is too strong on light backgronds ([128ed88](https://github.com/getarcaneapp/arcane/commit/128ed887d163a181384285f2d3d03ee01d74f9b2) by @kmendell)
- use the correct prune icon across the frontend ([ace2cc5](https://github.com/getarcaneapp/arcane/commit/ace2cc577eb8a050523c5b2b42f8feff2101b761) by @kmendell)
- move the pin view button out of the actions menu ([6dc1a60](https://github.com/getarcaneapp/arcane/commit/6dc1a6065f79697879deb124c4e5765223efaddc) by @kmendell)
- keep variables in creation order ([\#4677](https://github.com/getarcaneapp/arcane/pull/4677) by @kmendell)
- remove inline actions in workspace and rely on context menu ([057c794](https://github.com/getarcaneapp/arcane/commit/057c79471cd5560024392a213a935671402f3214) by @kmendell)
- let container name column fill available width ([0402fee](https://github.com/getarcaneapp/arcane/commit/0402feee636042d99441cc2ca320f65fa43795ac) by @kmendell)
- return 4xx for system backup restore and upload client errors ([\#4672](https://github.com/getarcaneapp/arcane/pull/4672) by @jmrplens)
- back up on save without auto sync ([\#4682](https://github.com/getarcaneapp/arcane/pull/4682) by @kmendell)
- validate swarm stack name when saving a sync ([\#4659](https://github.com/getarcaneapp/arcane/pull/4659) by @NullishUsername)
- enforce required password change on the server ([3e27477](https://github.com/getarcaneapp/arcane/commit/3e27477e4c67fc40ed6255541a1296d42cd26f4c) by @kmendell)
- prefill prune dialogs only with values shared across environments ([\#4683](https://github.com/getarcaneapp/arcane/pull/4683) by @kmendell)
- restore volume workspace files from Rustic backups ([\#4687](https://github.com/getarcaneapp/arcane/pull/4687) by @neurekadev)
- send terminal size to container exec sessions ([\#4700](https://github.com/getarcaneapp/arcane/pull/4700) by @Mczubi)
- allow deleting archived projects ([\#4703](https://github.com/getarcaneapp/arcane/pull/4703) by @kmendell)
- decode numeric ulimits in project JSON ([\#4706](https://github.com/getarcaneapp/arcane/pull/4706) by @kmendell)
- let scheduler admissions replace stale leases on startup ([\#4707](https://github.com/getarcaneapp/arcane/pull/4707) by @kmendell)
- bump echo/v4 to v4.16.3 to patch IP header spoofing ([\#4712](https://github.com/getarcaneapp/arcane/pull/4712) by @kmendell)
- strip CR and LF from upload path in denied request log ([\#4713](https://github.com/getarcaneapp/arcane/pull/4713) by @kmendell)
- scan selected image by ID instead of name ([\#4719](https://github.com/getarcaneapp/arcane/pull/4719) by @kmendell)
- resolve scan target to repo digest before trivy runs ([\#4724](https://github.com/getarcaneapp/arcane/pull/4724) by @kmendell)
- clear orphaned workflow cancel jobs on startup ([\#4725](https://github.com/getarcaneapp/arcane/pull/4725) by @kmendell)
- shorten project stat labels for uniformity and mobile fit ([\#4728](https://github.com/getarcaneapp/arcane/pull/4728) by @Mczubi)
- accept legacy environment upgrade path on agent tunnel ([\#4732](https://github.com/getarcaneapp/arcane/pull/4732) by @kmendell)
- harden Podman quadlet and systemd handling ([\#4730](https://github.com/getarcaneapp/arcane/pull/4730) by @kmendell)
- retry agent tunnel requests after connection loss ([\#4733](https://github.com/getarcaneapp/arcane/pull/4733) by @kmendell)
- filter response headers proxied from agents ([d7f6065](https://github.com/getarcaneapp/arcane/commit/d7f60651a040055c3269b9dfdeeef08264f80789) by @kmendell)
- block email changes while OIDC account merging is enabled ([\#4741](https://github.com/getarcaneapp/arcane/pull/4741) by @kmendell)
- keep page actions in the top header on mobile ([\#4738](https://github.com/getarcaneapp/arcane/pull/4738) by @Mczubi)
- keep page position on first tap in mobile code editor ([\#4737](https://github.com/getarcaneapp/arcane/pull/4737) by @neurekadev)
- sign agent mTLS certs from agent-generated CSRs ([\#4742](https://github.com/getarcaneapp/arcane/pull/4742) by @kmendell)
- harden security headers, WebSocket limits, and builds directory ([\#4743](https://github.com/getarcaneapp/arcane/pull/4743) by @kmendell)
- defer token refresh scheduling until client init ([\#4745](https://github.com/getarcaneapp/arcane/pull/4745) by @kmendell)
- prevent overlapping auto-heal runs and keep restoring on errors ([d4a2aa1](https://github.com/getarcaneapp/arcane/commit/d4a2aa12fd614d463af27423f4c06503cd29eac0) by @kmendell)
- record container names in container events ([\#4759](https://github.com/getarcaneapp/arcane/pull/4759) by @jmrplens)
- return 400 for negative GitOps sync limits ([\#4756](https://github.com/getarcaneapp/arcane/pull/4756) by @jmrplens)
- return 400 for path parameters with dot segments ([f20f081](https://github.com/getarcaneapp/arcane/commit/f20f081e7cf6534643ad94b9ab61dfa85633d976) by @kmendell)
- reject whitespace-padded dot segment path parameters ([e91e96c](https://github.com/getarcaneapp/arcane/commit/e91e96c0e853e8642daa6014f70c5a377b277af3) by @kmendell)
- cap volume folder listings and fix staged rename paths ([\#4768](https://github.com/getarcaneapp/arcane/pull/4768) by @kmendell)

### CLI - Bug fixes

- probe health endpoint over HTTPS when TLS is enabled ([d51ad43](https://github.com/getarcaneapp/arcane/commit/d51ad43a100b103dd0291272ee128cc672eb4683) by @kmendell)

### Performance improvements

- speed up startup, first load, list queries and SQLite ([9eeddc4](https://github.com/getarcaneapp/arcane/commit/9eeddc4bd7463d51697fb9536fa72fc69c355e0c) by @kmendell)
- paginate image vulnerabilities in the database ([a2b2e95](https://github.com/getarcaneapp/arcane/commit/a2b2e95ec7152c323470fbcc6782af19ebfc3b2e) by @kmendell)
- reduce memory use and speed up API key validation ([0f45f14](https://github.com/getarcaneapp/arcane/commit/0f45f149090ff69292de8347a0d4dd0bad32acfd) by @kmendell)
- cache Docker container and image lists between events ([08659b1](https://github.com/getarcaneapp/arcane/commit/08659b117986d07bc518392701c544e4820d1b82) by @kmendell)
- lazy-load zod locales and first-login password dialog ([c4e8477](https://github.com/getarcaneapp/arcane/commit/c4e8477b840ef92132a3cf6d94a2ee7982f27c14) by @kmendell)
- speed up agent proxying and drop forwarded user credentials ([f505fb7](https://github.com/getarcaneapp/arcane/commit/f505fb733e4a669669e903cad283698c89487f47) by @kmendell)
- reduce scheduler snapshot cost and Postgres idle connections ([7b689c9](https://github.com/getarcaneapp/arcane/commit/7b689c9afcfe5cbcacf0e85beb3f29806cfa1ba7) by @kmendell)
- scope job run reads and compact retained run history ([13bb0dd](https://github.com/getarcaneapp/arcane/commit/13bb0dd1ff30074fab39bda6557d8027b7ee7e1d) by @kmendell)
- make agent tunnel and HTTP/2 windows configurable ([\#4662](https://github.com/getarcaneapp/arcane/pull/4662) by @kmendell)
- prune each repository once per system-managed backup run ([\#4674](https://github.com/getarcaneapp/arcane/pull/4674) by @neurekadev)
- load volume workspace folders on demand ([\#4689](https://github.com/getarcaneapp/arcane/pull/4689) by @neurekadev)
- load project workspace folders on demand ([\#4690](https://github.com/getarcaneapp/arcane/pull/4690) by @neurekadev)
- gzip agent tunnel responses and adapt write buffer to link speed ([\#4720](https://github.com/getarcaneapp/arcane/pull/4720) by @kmendell)
- split frontend build output into named chunks ([\#4726](https://github.com/getarcaneapp/arcane/pull/4726) by @kmendell)
- serve cached frontend list data while revalidating ([\#4729](https://github.com/getarcaneapp/arcane/pull/4729) by @kmendell)
- check backup restore selections per folder ([\#4688](https://github.com/getarcaneapp/arcane/pull/4688) by @neurekadev)

### Documentation

- describe S3 destination request fields ([\#4757](https://github.com/getarcaneapp/arcane/pull/4757) by @jmrplens)
- describe container create and edit request fields ([\#4762](https://github.com/getarcaneapp/arcane/pull/4762) by @jmrplens)
- describe swarm request fields ([\#4766](https://github.com/getarcaneapp/arcane/pull/4766) by @jmrplens)

### Other

- consolidate types into unified package ([94c1413](https://github.com/getarcaneapp/arcane/commit/94c1413a00d100d275d76f585f11cd8d4a5b99e4) by @kmendell)
- remove legacy arcane container images tags ([7242793](https://github.com/getarcaneapp/arcane/commit/72427930ea15af2c9a632eab7dca794ac191d184) by @kmendell)
- remove mixed-version job run resolution endpoint ([10a60d1](https://github.com/getarcaneapp/arcane/commit/10a60d1cd13910b5fb3d06f32d4a8087076d02a2) by @kmendell)
- remove legacy agent-owned run adoption ([4790e9c](https://github.com/getarcaneapp/arcane/commit/4790e9c7e0823f82b45c34c5a4d05367e35eab36) by @kmendell)
- remove legacy remote job resolution protocol ([2952f6b](https://github.com/getarcaneapp/arcane/commit/2952f6bdda761fdf8a8cdac1387a21decf126cd7) by @kmendell)
- remove legacy edge message protocol ([f5ffa8e](https://github.com/getarcaneapp/arcane/commit/f5ffa8ec8cb3d1e4f1c5a7d9f3233de1c10a686b) by @kmendell)
- remove legacy migration state adoption ([2033389](https://github.com/getarcaneapp/arcane/commit/20333898dfe8b8a900a04ed72ee2f5106f6ce4b7) by @kmendell)
- remove legacy Francis store migration ([844d6f7](https://github.com/getarcaneapp/arcane/commit/844d6f7d4f6ca4530bde2c821ce3acee220633bd) by @kmendell)
- remove legacy actor work cleanup ([4e9c354](https://github.com/getarcaneapp/arcane/commit/4e9c354c74111d860dee00a90dcc88b1cd97d407) by @kmendell)
- remove deprecated CLI flags ([11c0bfa](https://github.com/getarcaneapp/arcane/commit/11c0bfafab6d7073abe276c8ed881d7bffbd634b) by @kmendell)
- remove CLI config token fallback ([df23008](https://github.com/getarcaneapp/arcane/commit/df23008ca6522d4415e87b7f02a45311bc1cdcef) by @kmendell)
- cleanup and reuse api endpoints ([68d21f1](https://github.com/getarcaneapp/arcane/commit/68d21f11cd058b1955e4a4a8eb97e3b8e990d6cb) by @kmendell)
- prefix config env vars with ARCANE\_ and bump modules to v3 ([d04e6cb](https://github.com/getarcaneapp/arcane/commit/d04e6cb6bd73f2a5adc0f50d891f3f530d34d89c) by @kmendell)
- update sidebar layout ([58b6c3e](https://github.com/getarcaneapp/arcane/commit/58b6c3e9ac9f25fe945ec8e9d78fd8d17abf8514) by @kmendell)
- adjust settings page layout padding ([f8613a1](https://github.com/getarcaneapp/arcane/commit/f8613a1d8fc1622a8545fdd6f31282bee9c85705) by @kmendell)
- remove polling agent and rename edge agents to arcane agent ([41e0699](https://github.com/getarcaneapp/arcane/commit/41e06992a06b5ed7c9338f03c00b057c31192db4) by @kmendell)
- replace SQL migrations with Goose Go migrations and a v2 baseline ([4cff77a](https://github.com/getarcaneapp/arcane/commit/4cff77a8c50517db8cf17c6a54f16bd0a4b2a86b) by @kmendell)
- make notification settings global to the manager ([8fe5a39](https://github.com/getarcaneapp/arcane/commit/8fe5a3947eebcffb2cd9c4740519462847452970) by @kmendell)
- read initial CPU sample directly in system stats sampler ([860dc74](https://github.com/getarcaneapp/arcane/commit/860dc746e4bf90a74d7dacf888fc8ece5d5c06ab) by @kmendell)
- simplify environment proxy and aggregate dispatch ([67ad7c8](https://github.com/getarcaneapp/arcane/commit/67ad7c829facbadffa907eab15a3d5c66e3cf9e7) by @kmendell)
- load list pages through the query cache ([ece3b0a](https://github.com/getarcaneapp/arcane/commit/ece3b0a22711880ef7c2ad8ede2c25d17593dc90) by @kmendell)
- replace nested ternaries in frontend components ([1c79f25](https://github.com/getarcaneapp/arcane/commit/1c79f251a5d4e4e4b82bbed3f61716ad76b32905) by @kmendell)
- move tabbed page header into scroll container ([b27f503](https://github.com/getarcaneapp/arcane/commit/b27f503d446a8820054230efef2158d24423d9e9) by @kmendell)
- move frontend routes to typed resolve and query modules ([9333270](https://github.com/getarcaneapp/arcane/commit/9333270a7aaf7182a57cc89b754da7808becfca0) by @kmendell)
- split gitops sync dialog and move loads to queries ([0127a27](https://github.com/getarcaneapp/arcane/commit/0127a276709057850e2b983e00fc2cbe8aa95b51) by @kmendell)
- remove dashboard:read permission ([3faa602](https://github.com/getarcaneapp/arcane/commit/3faa602e640e8838ddb55c119b593a0238f2f5e4) by @kmendell)
- fix create project button and scoped login flow in e2e ([a60d6f2](https://github.com/getarcaneapp/arcane/commit/a60d6f29e2f423f09f4871d74cd3d5f0f130ffb7) by @kmendell)
- wait for create button before submitting projects ([711f017](https://github.com/getarcaneapp/arcane/commit/711f0179277f8a56aaee9e9c6e6b00871130e66d) by @kmendell)
- adopt keyed literals and kit pointer helpers ([36851d3](https://github.com/getarcaneapp/arcane/commit/36851d374c362a14ce3b035ba280ea4a2683159a) by @kmendell)
- drop nil checks on injected dependencies ([ca7ab2b](https://github.com/getarcaneapp/arcane/commit/ca7ab2b6bf72115e156869ef339e3b87acda467d) by @kmendell)
- remove forwarding wrappers ([ec4a261](https://github.com/getarcaneapp/arcane/commit/ec4a2614ac2c604be0cf347bd6f601a7df037af4) by @kmendell)
- use request structs and drop helper wrappers ([bece2b4](https://github.com/getarcaneapp/arcane/commit/bece2b4544bdb830fae3ff2283bbbff1f6866d03) by @kmendell)
- finish fx.In params and drop injected-dep nil checks ([8bae251](https://github.com/getarcaneapp/arcane/commit/8bae2519786ad54e329e7956e4fb9be2b02fc5e0) by @kmendell)
- drop Internal suffixes, forwarders, and encoding/json v1 ([a34a154](https://github.com/getarcaneapp/arcane/commit/a34a15486afc94b5e12914dcff9c69ae116adbd6) by @kmendell)
- use kit.getarcane.app/tripwire for file system watcher ([f6aad86](https://github.com/getarcaneapp/arcane/commit/f6aad8689d791723e8dbe593f868889c867f089e) by @kmendell)
- switch cron schedules to standard five-field syntax ([a52a9d1](https://github.com/getarcaneapp/arcane/commit/a52a9d15982baefc1b0c951d5e248d2734d7e8dd) by @kmendell)
- reorder backend files ([f52756d](https://github.com/getarcaneapp/arcane/commit/f52756d14037cf6903ee91dfa5c5367ee821897f) by @kmendell)
- cleanup code and change module path ([e3bd5b7](https://github.com/getarcaneapp/arcane/commit/e3bd5b763742381f3a43903f427731b7bb46cc26) by @kmendell)
- target Update Projects through More actions menu ([5ff12c2](https://github.com/getarcaneapp/arcane/commit/5ff12c20c97c94c935b00ec2fdfb09ee14fec6b1) by @kmendell)
- move Echo routes to Huma with permission conditions ([563517d](https://github.com/getarcaneapp/arcane/commit/563517d902ccbf224a996d01c1fba6b2a0233534) by @kmendell)
- remove nil guards for injected services ([0d7d549](https://github.com/getarcaneapp/arcane/commit/0d7d549cdc2386407fc9442a4adde38db5850eba) by @kmendell)
- use omitzero for project read-only flags ([17edc97](https://github.com/getarcaneapp/arcane/commit/17edc9727688c7c825e200ec7319c4da82fff0fc) by @kmendell)
- use SvelteSet and Map.groupBy in frontend components ([db48c45](https://github.com/getarcaneapp/arcane/commit/db48c45fb0bdc6a72c2d7330f8b326bee4aed54e) by @kmendell)
- cache pnpm store explicitly in workflows ([0e30356](https://github.com/getarcaneapp/arcane/commit/0e303569581c6d3e92b4ec4ae0dcec9a05d6a7f1) by @kmendell)
- inject required services without nil guards ([\#4645](https://github.com/getarcaneapp/arcane/pull/4645) by @kmendell)
- move tunnel protobuf to opaque API ([\#4647](https://github.com/getarcaneapp/arcane/pull/4647) by @kmendell)
- move customize pages into owning domain routes ([\#4660](https://github.com/getarcaneapp/arcane/pull/4660) by @kmendell)
- switch paraglide to virtual build and ignore inlang cache ([\#4704](https://github.com/getarcaneapp/arcane/pull/4704) by @kmendell)
- use acfs for file operations ([\#4705](https://github.com/getarcaneapp/arcane/pull/4705) by @kmendell)
- rename environment routes to agents ([\#4731](https://github.com/getarcaneapp/arcane/pull/4731) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.17.3...v3.0.0

## v2.17.3

### Bug fixes

- warn at startup when direct agent mode is used ([\#4619](https://github.com/getarcaneapp/arcane/pull/4619) by @kmendell)
- sort containers by name case-insensitively ([\#4620](https://github.com/getarcaneapp/arcane/pull/4620) by @kmendell)
- redact secrets from logged request paths ([\#4623](https://github.com/getarcaneapp/arcane/pull/4623) by @kmendell)
- mount CA bundle into Rustic container via staged volume ([\#4621](https://github.com/getarcaneapp/arcane/pull/4621) by @kmendell)
- skip superseded workflow cancel when instance is missing ([\#4624](https://github.com/getarcaneapp/arcane/pull/4624) by @kmendell)
- drop stale image-level pending updates before planning ([\#4637](https://github.com/getarcaneapp/arcane/pull/4637) by @kmendell)
- show configured image for compose services ([\#4638](https://github.com/getarcaneapp/arcane/pull/4638) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.17.2...v2.17.3

## v2.17.2

### Bug fixes

- allow selecting .tar.gz and .tar.xz image uploads in Safari ([3bf2c36](https://github.com/getarcaneapp/arcane/commit/3bf2c362f56439b19853d0576d96b87b0aafa7bb) by @kmendell)
- link vulnerability IDs to their advisory database ([\#4583](https://github.com/getarcaneapp/arcane/pull/4583) by @kmendell)
- skip local Rustic prune when no local backups exist ([\#4584](https://github.com/getarcaneapp/arcane/pull/4584) by @kmendell)
- warn when running deprecated Arcane images ([\#4585](https://github.com/getarcaneapp/arcane/pull/4585) by @kmendell)
- snapshot service spec before saving in service editor ([\#4603](https://github.com/getarcaneapp/arcane/pull/4603) by @kmendell)
- return 4xx for build workspace path errors ([\#4595](https://github.com/getarcaneapp/arcane/pull/4595) by @jmrplens)
- return 4xx instead of 500 for unknown records and invalid requests ([\#4596](https://github.com/getarcaneapp/arcane/pull/4596) by @jmrplens)
- skip stored update state for digest-pinned images ([\#4610](https://github.com/getarcaneapp/arcane/pull/4610) by @kmendell)
- return 404 for manager-side routes of an unknown environment ([\#4597](https://github.com/getarcaneapp/arcane/pull/4597) by @jmrplens)
- build project images before redeploying after Git sync ([\#4611](https://github.com/getarcaneapp/arcane/pull/4611) by @kmendell)
- map Docker not-found and conflict errors to 4xx on more routes ([\#4598](https://github.com/getarcaneapp/arcane/pull/4598) by @jmrplens)
- serve Scalar API reference from the frontend instead of CDN ([\#4613](https://github.com/getarcaneapp/arcane/pull/4613) by @kmendell)
- keep proxied request bodies readable while the agent answers ([\#4592](https://github.com/getarcaneapp/arcane/pull/4592) by @jmrplens)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.17.1...v2.17.2

## v2.17.1

### Bug fixes

- require saved job enablement before manual runs ([\#4550](https://github.com/getarcaneapp/arcane/pull/4550) by @grootbro)
- trust Arcane's CA roots inside the Rustic container ([\#4554](https://github.com/getarcaneapp/arcane/pull/4554) by @Mczubi)
- ignore project name when compose file sets name ([\#4561](https://github.com/getarcaneapp/arcane/pull/4561) by @kmendell)
- use mount-time environment and volume in workspace cache listener ([\#4563](https://github.com/getarcaneapp/arcane/pull/4563) by @kmendell)
- ignore update opt-outs for manual updater runs ([\#4564](https://github.com/getarcaneapp/arcane/pull/4564) by @kmendell)
- resolve orphaned job run activities on startup ([\#4572](https://github.com/getarcaneapp/arcane/pull/4572) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.17.0...v2.17.1

## v2.17.0

### New features

- add Hostname configuration ([\#4391](https://github.com/getarcaneapp/arcane/pull/4391) by @RobLoach)
- add auto-update delay for new images ([\#4459](https://github.com/getarcaneapp/arcane/pull/4459) by @kmendell)
- add native Podman support ([\#4514](https://github.com/getarcaneapp/arcane/pull/4514) by @kmendell)

### Bug fixes

- use the opened resource's environment in the tab title with all environments enabled ([\#4450](https://github.com/getarcaneapp/arcane/pull/4450) by @DominikZublasing)
- honor update-check in x-arcane compose metadata ([\#4457](https://github.com/getarcaneapp/arcane/pull/4457) by @kmendell)
- remove accept-encoding header for gcs compatibility ([\#4446](https://github.com/getarcaneapp/arcane/pull/4446) by @mbegerau)
- recover scheduled runs whose finished result was never recorded ([\#4458](https://github.com/getarcaneapp/arcane/pull/4458) by @kmendell)
- skip volume backup prune when the local repository was never created ([\#4448](https://github.com/getarcaneapp/arcane/pull/4448) by @GiulioSavini)
- keep a global admin when updating or deleting a role ([\#4472](https://github.com/getarcaneapp/arcane/pull/4472) by @jmrplens)
- update containers whose image tag was moved by an interrupted run ([8928c09](https://github.com/getarcaneapp/arcane/commit/8928c098a978cb79cc4386707daabb7c2deb2f4f) by @kmendell)
- keep folder templates intact and require templates:create for download ([\#4473](https://github.com/getarcaneapp/arcane/pull/4473) by @jmrplens)
- count default networks as in use ([\#4476](https://github.com/getarcaneapp/arcane/pull/4476) by @kmendell)
- include tagged images in olderThan prune ([48539a1](https://github.com/getarcaneapp/arcane/commit/48539a169acedea1c012a07cb1011107becbffa0) by @kmendell)
- default S3 signing region to us-east-1 for rustic ([\#4478](https://github.com/getarcaneapp/arcane/pull/4478) by @kmendell)
- walk project workspace level-by-level and show truncation alert ([\#4479](https://github.com/getarcaneapp/arcane/pull/4479) by @kmendell)
- keep pulled digest reference when tagging image ([\#4482](https://github.com/getarcaneapp/arcane/pull/4482) by @kmendell)
- default password fields to new-password autocomplete ([\#4485](https://github.com/getarcaneapp/arcane/pull/4485) by @kmendell)
- make backup restores and recovery key changes data-safe ([\#4487](https://github.com/getarcaneapp/arcane/pull/4487) by @kmendell)
- stabilize container redeploys, exec sessions, and streams ([\#4488](https://github.com/getarcaneapp/arcane/pull/4488) by @kmendell)
- harden auth and authorization, keep browser sessions alive across tabs ([\#4492](https://github.com/getarcaneapp/arcane/pull/4492) by @kmendell)
- bound shutdown waits and harden scheduler lifecycle ([\#4493](https://github.com/getarcaneapp/arcane/pull/4493) by @kmendell)
- harden edge environment access and health checks ([\#4489](https://github.com/getarcaneapp/arcane/pull/4489) by @kmendell)
- harden backend stability and attestation fetches ([\#4491](https://github.com/getarcaneapp/arcane/pull/4491) by @kmendell)
- list networks with bare-address IPAM ranges ([\#4498](https://github.com/getarcaneapp/arcane/pull/4498) by @kmendell)
- skip locally built services in project update all ([\#4499](https://github.com/getarcaneapp/arcane/pull/4499) by @kmendell)
- return correct status codes for project detail errors ([d2b1412](https://github.com/getarcaneapp/arcane/commit/d2b14125858704b7aca85d378250086f9d055010) by @kmendell)
- hide lifecycle actions for archived projects ([\#4502](https://github.com/getarcaneapp/arcane/pull/4502) by @kmendell)
- send prune and update notifications after context cancel ([\#4501](https://github.com/getarcaneapp/arcane/pull/4501) by @kmendell)
- compact table pagination layout on mobile ([\#4503](https://github.com/getarcaneapp/arcane/pull/4503) by @kmendell)
- stream build workspace file downloads ([\#4508](https://github.com/getarcaneapp/arcane/pull/4508) by @jmrplens)
- unlock locked managers, accept spec durations, fix stack source and delete ([\#4505](https://github.com/getarcaneapp/arcane/pull/4505) by @jmrplens)
- apply search and order to the ignored vulnerabilities list ([\#4509](https://github.com/getarcaneapp/arcane/pull/4509) by @jmrplens)
- keep pending edge environments pending on heartbeat ([\#4507](https://github.com/getarcaneapp/arcane/pull/4507) by @jmrplens)
- bump updater dependency to v0.11.10 ([\#4512](https://github.com/getarcaneapp/arcane/pull/4512) by @kmendell)
- return 4xx instead of 500 or 200 for not-found and conflict errors ([\#4506](https://github.com/getarcaneapp/arcane/pull/4506) by @jmrplens)
- use grouped pending path for scoped project and image updates ([\#4513](https://github.com/getarcaneapp/arcane/pull/4513) by @kmendell)
- exclude gitops scratch clones from system backups ([\#4519](https://github.com/getarcaneapp/arcane/pull/4519) by @kmendell)
- keep create button visible and treat unchanged env as valid ([4d28457](https://github.com/getarcaneapp/arcane/commit/4d28457c19f2cf77d78da244521b657297994c08) by @kmendell)
- cleanup podman ui to match the existing ui ([7f06db1](https://github.com/getarcaneapp/arcane/commit/7f06db1250ac0bf0dd3a5f338df2be7ebb6c3f90) by @kmendell)
- update e2e tests for disabled create button on editor errors ([52b2eed](https://github.com/getarcaneapp/arcane/commit/52b2eedf1c1fd91536061ebde508dcae4f76c092) by @kmendell)
- lock updates per project instead of globally ([\#4520](https://github.com/getarcaneapp/arcane/pull/4520) by @kmendell)
- run bulk project updates sequentially ([\#4524](https://github.com/getarcaneapp/arcane/pull/4524) by @kmendell)

### CLI - Bug fixes

- pass container ID when preparing recreate host config ([59b3616](https://github.com/getarcaneapp/arcane/commit/59b36160137a5498c7ce4a2655a7732bbe5e2929) by @kmendell)

### Performance improvements

- batch queries and cache hot paths across services ([\#4438](https://github.com/getarcaneapp/arcane/pull/4438) by @kmendell)
- share stats sampling and dashboard producers, back off idle job scans ([\#4486](https://github.com/getarcaneapp/arcane/pull/4486) by @kmendell)

### Other

- vulnerability and jobs migration to composite literals, drop DI nil checks ([9d10c2a](https://github.com/getarcaneapp/arcane/commit/9d10c2a543556868fa2af92498843c09126ca6b2) by @kmendell)
- migrate containers environments and networks to composite structure ([d2b4166](https://github.com/getarcaneapp/arcane/commit/d2b4166dfbb66f5e67c0801ceb0725825c7b79c2) by @kmendell)
- migrate updater image updates, and images to composite literals ([4036598](https://github.com/getarcaneapp/arcane/commit/40365984a0b77645418f075026562ef00ad5432b) by @kmendell)
- rework the Docker boundary, image ownership, and other logic ([\#4484](https://github.com/getarcaneapp/arcane/pull/4484) by @kmendell)
- inline notification email templates in Go ([\#4517](https://github.com/getarcaneapp/arcane/pull/4517) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.16.1...v2.17.0

## v2.16.1

### Bug fixes

- bind-mount volume subpaths on daemons older than API 1.45 ([\#4399](https://github.com/getarcaneapp/arcane/pull/4399) by @kmendell)
- only send request checksums when required for gcs compatibility ([\#4401](https://github.com/getarcaneapp/arcane/pull/4401) by @kmendell)
- report down when the francis host exits and extend its health check deadline ([\#4402](https://github.com/getarcaneapp/arcane/pull/4402) by @kmendell)
- name the absolute path and uid in project directory permission errors ([\#4404](https://github.com/getarcaneapp/arcane/pull/4404) by @kmendell)
- keep build image refs when compose fails to load and document the update-check label ([\#4406](https://github.com/getarcaneapp/arcane/pull/4406) by @kmendell)
- exclude swarm task containers from the standalone filter ([\#4405](https://github.com/getarcaneapp/arcane/pull/4405) by @kmendell)
- write s3-only system backups directly to s3 without a local repository ([\#4400](https://github.com/getarcaneapp/arcane/pull/4400) by @kmendell)
- restrict ssh host key algorithms to known_hosts entries ([\#4403](https://github.com/getarcaneapp/arcane/pull/4403) by @kmendell)
- lock virtualized table column widths in pixels so cells are not clipped ([\#4407](https://github.com/getarcaneapp/arcane/pull/4407) by @kmendell)
- localize settings backup cards and role presets and fix long label overflow ([\#4408](https://github.com/getarcaneapp/arcane/pull/4408) by @kmendell)
- drop the digest name a frozen pull leaves behind after tagging ([\#4409](https://github.com/getarcaneapp/arcane/pull/4409) by @kmendell)
- stop re-sending image update pushes on every poll ([cd7c39c](https://github.com/getarcaneapp/arcane/commit/cd7c39cfcb6c364751d4b55bab887c11b5ebd859) by @kmendell)
- reset invalid cron settings to defaults at startup ([\#4425](https://github.com/getarcaneapp/arcane/pull/4425) by @kmendell)
- clear caches on workspace refresh ([\#4427](https://github.com/getarcaneapp/arcane/pull/4427) by @kmendell)
- treat TLS handshake timeouts as retryable digest errors ([\#4428](https://github.com/getarcaneapp/arcane/pull/4428) by @kmendell)
- match email lookups case-insensitively ([\#4429](https://github.com/getarcaneapp/arcane/pull/4429) by @kmendell)
- allow manual updates for updater-disabled services ([\#4430](https://github.com/getarcaneapp/arcane/pull/4430) by @kmendell)

### Performance improvements

- batch live stats per environment and cut table render cost ([3330f4e](https://github.com/getarcaneapp/arcane/commit/3330f4e0f53bb152cc4720be8ae724cdb1bd8cbb) by @kmendell)

### Other

- merge all-environments reosurce lists on the server ([\#4419](https://github.com/getarcaneapp/arcane/pull/4419) by @kmendell)
- use composite literals and inline helpers ([00daf44](https://github.com/getarcaneapp/arcane/commit/00daf4441a6724cc9ff991f2927d73dcd61f4b89) by @kmendell)
- use composite literals, merge duplicates, drop DI nil checks ([a432f2c](https://github.com/getarcaneapp/arcane/commit/a432f2c80c44017d1cba7042cf971bb03a63c410) by @kmendell)
- use composite literals, drop DI nil checks and mappers ([cdfe49e](https://github.com/getarcaneapp/arcane/commit/cdfe49e8cbe0110e60e582aba3a4ce93c8fdb962) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.16.0...v2.16.1

## v2.16.0

### New features

- remember last-used shell per compose service ([\#4348](https://github.com/getarcaneapp/arcane/pull/4348) by @kmendell)
- disable Gravatar by default and allow ENABLE_GRAVATAR on any in… ([\#4349](https://github.com/getarcaneapp/arcane/pull/4349) by @kmendell)
- confirm before bulk updating containers and projects ([\#4347](https://github.com/getarcaneapp/arcane/pull/4347) by @kmendell)
- middle-click to close editor tabs and Ctrl/Cmd+S to save projects ([\#4333](https://github.com/getarcaneapp/arcane/pull/4333) by @DominikZublasing)
- support icon_url in remote template registries ([\#4350](https://github.com/getarcaneapp/arcane/pull/4350) by @kmendell)
- add development/beta version branding ([2158fe7](https://github.com/getarcaneapp/arcane/commit/2158fe7da7d4009c8e46397ddbf8e5996ff319ad) by @kmendell)
- add OpenTelemetry metrics, traces, and logs ([\#4367](https://github.com/getarcaneapp/arcane/pull/4367) by @kmendell)
- allow ECR registries to use the AWS default credential chain ([\#4357](https://github.com/getarcaneapp/arcane/pull/4357) by @Guik)
- improve ntfy notification formatting ([\#4336](https://github.com/getarcaneapp/arcane/pull/4336) by @maghuro)
- multiplexed edge tunnel and redesigned connection view ([\#4375](https://github.com/getarcaneapp/arcane/pull/4375) by @kmendell)
- add all environments ui preview ([\#4389](https://github.com/getarcaneapp/arcane/pull/4389) by @kmendell)

### CLI - New features

- add all environment preview to cli ([c8ec324](https://github.com/getarcaneapp/arcane/commit/c8ec324170782afb1f755ac1f632f58f362de465) by @kmendell)
- add sigstore-verified self-update preview ([\#4380](https://github.com/getarcaneapp/arcane/pull/4380) by @kmendell)

### Bug fixes

- duplicate role assignments cause a 500 in the user editor ([\#4332](https://github.com/getarcaneapp/arcane/pull/4332) by @DominikZublasing)
- enforce SQLite foreign keys and remove orphaned authorization records ([\#4339](https://github.com/getarcaneapp/arcane/pull/4339) by @kmendell)
- allow schedule updates for disabled jobs ([e7317f0](https://github.com/getarcaneapp/arcane/commit/e7317f0262761fced7783981724cf7716b3948e9) by @kmendell)
- recognize JSON in container logs ([20c2438](https://github.com/getarcaneapp/arcane/commit/20c24389f7d9ec91da0dac1361098b977f8b0893) by @kmendell)
- virtualize large tables and confirm loading all vulnerabilities ([\#4340](https://github.com/getarcaneapp/arcane/pull/4340) by @kmendell)
- lock table height to viewport ([7d8b207](https://github.com/getarcaneapp/arcane/commit/7d8b207a32f9393110312e76b5ccf14ce85fd7c7) by @kmendell)
- reuse unclaimed project directories on create ([\#4343](https://github.com/getarcaneapp/arcane/pull/4343) by @kmendell)
- prune local backup repositories daily to free deleted backup data ([\#4235](https://github.com/getarcaneapp/arcane/pull/4235) by @GiulioSavini)
- trust only configured TRUSTED_PROXIES for client IP extraction ([\#4351](https://github.com/getarcaneapp/arcane/pull/4351) by @kmendell)
- mark direct agents online when the dashboard reaches them ([\#4362](https://github.com/getarcaneapp/arcane/pull/4362) by @kmendell)
- only report environment count from the manager ([17c223a](https://github.com/getarcaneapp/arcane/commit/17c223aa07020058362174161cd904b30def5159) by @kmendell)
- stop the app when the Francis host fails ([\#4371](https://github.com/getarcaneapp/arcane/pull/4371) by @kmendell)
- keep SQLite tuning on the actor store and stop fsyncing on commit ([\#4372](https://github.com/getarcaneapp/arcane/pull/4372) by @kmendell)
- stop checking api path for auto login when disabled ([64eb4d3](https://github.com/getarcaneapp/arcane/commit/64eb4d3588a9ea4f35f684a90bf2539ce80ebab3) by @kmendell)
- require verified email before merging OIDC accounts ([\#4381](https://github.com/getarcaneapp/arcane/pull/4381) by @kmendell)
- gate actions on variables permissions instead of templates:update ([\#4382](https://github.com/getarcaneapp/arcane/pull/4382) by @kmendell)
- allow self-upgrade helpers through Wollomatic socket proxy ([\#4383](https://github.com/getarcaneapp/arcane/pull/4383) by @kmendell)
- match scans by layer diff IDs ([ebb5a1f](https://github.com/getarcaneapp/arcane/commit/ebb5a1ff6da46e5fe41e4b003b48f91c120d9a0d) by @kmendell)
- stop stale user writes from overwriting profiles ([ae7641d](https://github.com/getarcaneapp/arcane/commit/ae7641d7f477973b3832799b888fe581a742895b) by @kmendell)
- correct action button overflow and compact menus ([94b1658](https://github.com/getarcaneapp/arcane/commit/94b16586821322962f0cc3316f483d905a131789) by @kmendell)

### CLI - Bug fixes

- show json stream output ([ace2c8d](https://github.com/getarcaneapp/arcane/commit/ace2c8da5ff7aa59d6d8b8c2432f34085b8fc85f) by @kmendell)
- show correct formatted config ([e8b83db](https://github.com/getarcaneapp/arcane/commit/e8b83db33039e8eb8168c13a943dc4647e296691) by @kmendell)

### Performance improvements

- stream edge responses, pool proxy connections, and clean up edge package ([\#4354](https://github.com/getarcaneapp/arcane/pull/4354) by @kmendell)

### Other

- migrate jobs to use fan out workflows ([\#4356](https://github.com/getarcaneapp/arcane/pull/4356) by @kmendell)
- standardize on github.com/docker/go-units ([\#4377](https://github.com/getarcaneapp/arcane/pull/4377) by @kmendell)
- constructor-based commands, generic helpers, shared types ([0d07bea](https://github.com/getarcaneapp/arcane/commit/0d07bea3fd7699a345d0347502f5ffe5c93dfd8d) by @kmendell)
- store auth config in a seperate auth.json file ([\#4379](https://github.com/getarcaneapp/arcane/pull/4379) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.15.1...v2.16.0

## v2.15.1

### Bug fixes

- remove table header blur ([4d9bca0](https://github.com/getarcaneapp/arcane/commit/4d9bca092d6006b7265a6ce07928860b47ab84a5) by @kmendell)
- interpolate variables in Compose include paths ([\#4298](https://github.com/getarcaneapp/arcane/pull/4298) by @kmendell)
- resolve webhook target names on remote environments ([\#4299](https://github.com/getarcaneapp/arcane/pull/4299) by @kmendell)
- default notifySelf to true and add setting for Signal notifications ([\#4302](https://github.com/getarcaneapp/arcane/pull/4302) by @Shraymonks)
- use persistent Git storage for SSH host keys on native installs ([\#4300](https://github.com/getarcaneapp/arcane/pull/4300) by @kmendell)
- stop logout from hanging on permission errors after OIDC login ([\#4309](https://github.com/getarcaneapp/arcane/pull/4309) by @kmendell)
- stop system backups failing on live project files during capture ([\#4311](https://github.com/getarcaneapp/arcane/pull/4311) by @kmendell)
- move Francis actor state into its own SQLite database ([\#4312](https://github.com/getarcaneapp/arcane/pull/4312) by @kmendell)
- keep selected tag on self-update and refresh stale project update status ([\#4313](https://github.com/getarcaneapp/arcane/pull/4313) by @kmendell)
- report accurate reclaimed space in scheduled prune ([\#4317](https://github.com/getarcaneapp/arcane/pull/4317) by @kmendell)
- allow deleting backups whose S3 repository no longer exists ([\#4319](https://github.com/getarcaneapp/arcane/pull/4319) by @kmendell)
- navigate to the selected environment on environment-scoped routes ([\#4320](https://github.com/getarcaneapp/arcane/pull/4320) by @kmendell)
- only release arcane-cli on apple silicon (arm64) drop amd64 support ([b3acb52](https://github.com/getarcaneapp/arcane/commit/b3acb52dd02f39e39489203ce04ab316b47de8f6) by @kmendell)
- keep the Compose image spelling during updates and self-updates ([\#4330](https://github.com/getarcaneapp/arcane/pull/4330) by @kmendell)

### Other

- move docker utils package in go.getarcane.app/docker ([\#4296](https://github.com/getarcaneapp/arcane/pull/4296) by @kmendell)
- inline logic in project services ([\#4316](https://github.com/getarcaneapp/arcane/pull/4316) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.15.0...v2.15.1

## v2.15.0

### New features

- browse repositories and tags of configured registries ([\#4162](https://github.com/getarcaneapp/arcane/pull/4162) by @Laval13)
- add mobile sorting to shared table view menu ([\#4225](https://github.com/getarcaneapp/arcane/pull/4225) by @kmendell)
- mutiple ui/ux changes, backup login, and show both digest values ([\#4271](https://github.com/getarcaneapp/arcane/pull/4271) by @kmendell)
- add actor statuses to diagnostics page ([01a8964](https://github.com/getarcaneapp/arcane/commit/01a8964d69ba443b7462e83d2913e43b8a8c5133) by @kmendell)
- add unsaved changes message when deploying or redploying projects ([32f1e33](https://github.com/getarcaneapp/arcane/commit/32f1e33526c112fbb01d870f153ba969e69a866e) by @kmendell)

### Bug fixes

- handle .env directories in project scan, env saves and workspace ([\#4213](https://github.com/getarcaneapp/arcane/pull/4213) by @Mczubi)
- reduce remote agent egress from manager polling and config sync ([\#4218](https://github.com/getarcaneapp/arcane/pull/4218) by @kmendell)
- honour \*\_FILE on the environment-managed settings path ([\#4203](https://github.com/getarcaneapp/arcane/pull/4203) by @mortencombat)
- align editor themes with selected application theme ([\#4219](https://github.com/getarcaneapp/arcane/pull/4219) by @kmendell)
- prevent overlapping columns in virtualized tables ([\#4220](https://github.com/getarcaneapp/arcane/pull/4220) by @kmendell)
- remove duplicate deployment event on redeploy ([1b31dd9](https://github.com/getarcaneapp/arcane/commit/1b31dd9cb233726c49c768b5a0cb619af04609e1) by @kmendell)
- omit SQL parameters to prevent oversized query logs ([\#4221](https://github.com/getarcaneapp/arcane/pull/4221) by @kmendell)
- stop directory sync from copying unrelated project data ([\#4222](https://github.com/getarcaneapp/arcane/pull/4222) by @kmendell)
- prevent detail page errors when navigating away ([\#4229](https://github.com/getarcaneapp/arcane/pull/4229) by @kmendell)
- automatically clean up upgrade logs with configurable retention ([\#4230](https://github.com/getarcaneapp/arcane/pull/4230) by @kmendell)
- add ecr public to docker image list ([0d3cd41](https://github.com/getarcaneapp/arcane/commit/0d3cd419ed7d3c2763dac662bf80e98d7a06230f) by @kmendell)
- reject events from cancelled stream connections ([\#4241](https://github.com/getarcaneapp/arcane/pull/4241) by @kmendell)
- prevent loaded associations from overriding repository updates ([\#4243](https://github.com/getarcaneapp/arcane/pull/4243) by @kmendell)
- allow redeploy with restricted bind sources ([\#4260](https://github.com/getarcaneapp/arcane/pull/4260) by @kmendell)
- prevent stale cache fills and harden stream cleanup ([\#4267](https://github.com/getarcaneapp/arcane/pull/4267) by @kmendell)
- remove manual review and fix Francis scheduling ([\#4268](https://github.com/getarcaneapp/arcane/pull/4268) by @kmendell)
- recover oversized legacy job histories on startup ([\#4270](https://github.com/getarcaneapp/arcane/pull/4270) by @kmendell)
- show upgrade status for arcanes self-upgrade ([\#4278](https://github.com/getarcaneapp/arcane/pull/4278) by @kmendell)

### Performance improvements

- reduce database chatter and simplify hot queries ([\#4239](https://github.com/getarcaneapp/arcane/pull/4239) by @kmendell)

### Other

- use go.getarcane.app for common utilities ([\#4223](https://github.com/getarcaneapp/arcane/pull/4223) by @kmendell)
- cleanup crowded action button ui ([\#4233](https://github.com/getarcaneapp/arcane/pull/4233) by @kmendell)
- use francis for distrbuted actors ([\#4261](https://github.com/getarcaneapp/arcane/pull/4261) by @kmendell)
- use std lib errors ([\#4263](https://github.com/getarcaneapp/arcane/pull/4263) by @kmendell)
- update header design on dashboard ([\#4269](https://github.com/getarcaneapp/arcane/pull/4269) by @kmendell)
- remove viper config loading and use raw yaml marshalling ([e4c1c0a](https://github.com/getarcaneapp/arcane/commit/e4c1c0a335af7d63a19a5f3eb86c37205e51bfea) by @kmendell)
- regroup commands and add loading states ([0f6591f](https://github.com/getarcaneapp/arcane/commit/0f6591f7d3162ae3e01946a5f6f1f39779a09180) by @kmendell)
- use standardized layout for domain packages ([7d41c58](https://github.com/getarcaneapp/arcane/commit/7d41c588ac9ae0b81defb81e2f679e6fa2fec581) by @kmendell)
- use sse over json log line streaming ([\#4276](https://github.com/getarcaneapp/arcane/pull/4276) by @kmendell)
- simplify json serializer ([b47a8b9](https://github.com/getarcaneapp/arcane/commit/b47a8b90dec588ab2c516f4e24601f4e10880337) by @kmendell)
- relayout login screen ([3226230](https://github.com/getarcaneapp/arcane/commit/32262306cabef7d9809651996243898cda51bdc6) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.14.0...v2.15.0

## v2.14.0

### New features

- bulk ignore and restore for vulnerability findings ([\#4158](https://github.com/getarcaneapp/arcane/pull/4158) by @kmendell)
- add search to template selection dialog ([\#4183](https://github.com/getarcaneapp/arcane/pull/4183) by @kmendell)
- add container processes tab ([\#4187](https://github.com/getarcaneapp/arcane/pull/4187) by @kmendell)
- redesigned risk based security view ([\#4204](https://github.com/getarcaneapp/arcane/pull/4204) by @kmendell)

### Bug fixes

- environment-admin resource pages request globally protected data ([\#4151](https://github.com/getarcaneapp/arcane/pull/4151) by @kmendell)
- keep project Save action mounted so toolbar layout stays stable ([\#4157](https://github.com/getarcaneapp/arcane/pull/4157) by @kmendell)
- isolate subscriber payloads to prevent concurrent writes ([\#4159](https://github.com/getarcaneapp/arcane/pull/4159) by @kmendell)
- allow token re-entry when changing agent API URL ([\#4160](https://github.com/getarcaneapp/arcane/pull/4160) by @kmendell)
- allow deleting records for missing snapshots ([\#4161](https://github.com/getarcaneapp/arcane/pull/4161) by @kmendell)
- run container updates through the activity system ([\#4167](https://github.com/getarcaneapp/arcane/pull/4167) by @kmendell)
- forward proxy config to Trivy scan containers ([\#4168](https://github.com/getarcaneapp/arcane/pull/4168) by @kmendell)
- keep Compose formatting when applying tag updates ([\#4172](https://github.com/getarcaneapp/arcane/pull/4172) by @kmendell)
- recreate namespace dependents when updating Compose services ([\#4179](https://github.com/getarcaneapp/arcane/pull/4179) by @kmendell)
- keep pinned Compose tags unless updater strategy opts in ([\#4180](https://github.com/getarcaneapp/arcane/pull/4180) by @kmendell)
- keep checking updates for containers excluded from automatic updates ([\#4181](https://github.com/getarcaneapp/arcane/pull/4181) by @kmendell)
- resolve pending update status consistently across containers, projects, and dashboard ([\#4189](https://github.com/getarcaneapp/arcane/pull/4189) by @kmendell)
- surface Docker join errors and allow manager-address override in Easy Join ([\#4191](https://github.com/getarcaneapp/arcane/pull/4191) by @kmendell)
- allow dots and hyphens in .env variable names ([\#4199](https://github.com/getarcaneapp/arcane/pull/4199) by @DominikZublasing)
- only log project update on git sync when content changed ([\#4206](https://github.com/getarcaneapp/arcane/pull/4206) by @kmendell)
- skip symlinked external bind sources when preparing project updates ([\#4207](https://github.com/getarcaneapp/arcane/pull/4207) by @kmendell)
- accept Safari's unrequested appid=false on passkey assertions ([\#4208](https://github.com/getarcaneapp/arcane/pull/4208) by @kmendell)

### Other

- improve risk score model ([\#4205](https://github.com/getarcaneapp/arcane/pull/4205) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.13.1...v2.14.0

## v2.13.1

### Bug fixes

- create missing project bind directories as the runtime user ([\#4138](https://github.com/getarcaneapp/arcane/pull/4138) by @kmendell)
- update compose example to include DISTRIBUTION=1 ([1b21e5c](https://github.com/getarcaneapp/arcane/commit/1b21e5c3594d3e60d8f8a449981a078a989790d6) by @kmendell)
- allow manual updates of containers excluded from auto-update ([\#4139](https://github.com/getarcaneapp/arcane/pull/4139) by @kmendell)
- preserve data volumes when recreating containers during upgrade ([\#4141](https://github.com/getarcaneapp/arcane/pull/4141) by @kmendell)
- include separately mounted projects in system backups ([\#4144](https://github.com/getarcaneapp/arcane/pull/4144) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.13.0...v2.13.1

## v2.13.0

### New features

- add stream label toggle for STDOUT/STDERR ([#3976](https://github.com/getarcaneapp/arcane/pull/3976) by @kmendell)
- add Telegram topic destinations ([#3978](https://github.com/getarcaneapp/arcane/pull/3978) by @kmendell)
- add timestamp toggle to log viewer controls ([#3979](https://github.com/getarcaneapp/arcane/pull/3979) by @kmendell)
- add personal default for the project editor layout ([#3986](https://github.com/getarcaneapp/arcane/pull/3986) by @kmendell)
- allow bulk updates for selected containers ([#3971](https://github.com/getarcaneapp/arcane/pull/3971) by @mewajda)
- allow viewing retained logs for stopped projects ([#4097](https://github.com/getarcaneapp/arcane/pull/4097) by @kmendell)

### Bug fixes

- nest services/networks under their section in compose outline ([#3985](https://github.com/getarcaneapp/arcane/pull/3985) by @angst911)
- let backend generate run IDs for manual job submissions ([#3987](https://github.com/getarcaneapp/arcane/pull/3987) by @kmendell)
- add a separate tag-listing timeout for large registries ([#3990](https://github.com/getarcaneapp/arcane/pull/3990) by @kmendell)
- sort containers by live CPU and memory usage globally ([#4099](https://github.com/getarcaneapp/arcane/pull/4099) by @kmendell)
- surface Update All start errors and adopt an already-running job ([#4104](https://github.com/getarcaneapp/arcane/pull/4104) by @kmendell)
- sort subnet and gateway columns numerically ([#4119](https://github.com/getarcaneapp/arcane/pull/4119) by @kmendell)
- stop header actions overlapping badges and add per-device layout mode ([#4121](https://github.com/getarcaneapp/arcane/pull/4121) by @kmendell)
- include container image references in update discovery ([#4126](https://github.com/getarcaneapp/arcane/pull/4126) by @kmendell)
- show project-scoped versions instead of image digests ([#4127](https://github.com/getarcaneapp/arcane/pull/4127) by @kmendell)

### Performance improvements

- skip per-message visibility rereads and source lookups on the local stream ([#4105](https://github.com/getarcaneapp/arcane/pull/4105) by @kmendell)
- resolve GitOps compose paths once per list request ([#4106](https://github.com/getarcaneapp/arcane/pull/4106) by @kmendell)
- enrich filtered project lists after pagination ([#4108](https://github.com/getarcaneapp/arcane/pull/4108) by @kmendell)
- dedupe and parallelize container tag checks ([#4109](https://github.com/getarcaneapp/arcane/pull/4109) by @kmendell)
- replace repeated update-record scans with indexed lookups ([#4110](https://github.com/getarcaneapp/arcane/pull/4110) by @kmendell)

### Other

- update sidebar update item ([#4003](https://github.com/getarcaneapp/arcane/pull/4003) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.12.0...v2.13.0

## v2.12.0

### New features

- add Back up to Git sync mode and link existing projects to syncs ([#3932](https://github.com/getarcaneapp/arcane/pull/3932) by @kmendell)
- add CSV export to the security vulnerabilities table ([#3936](https://github.com/getarcaneapp/arcane/pull/3936) by @kmendell)
- add subnet and gateway columns to the networks table ([#3942](https://github.com/getarcaneapp/arcane/pull/3942) by @kmendell)
- add shift-select ranges to selectable tables ([#3943](https://github.com/getarcaneapp/arcane/pull/3943) by @kmendell)
- add fix available filter to the security vulnerabilities table ([#3944](https://github.com/getarcaneapp/arcane/pull/3944) by @kmendell)
- add vulnerability count sorting to the images table ([#3945](https://github.com/getarcaneapp/arcane/pull/3945) by @kmendell)
- allow binary files in git backups, reuse editor file tree in sync dialog ([#3946](https://github.com/getarcaneapp/arcane/pull/3946) by @kmendell)
- add trivy config and ignore file settings for vulnerability scans ([#3949](https://github.com/getarcaneapp/arcane/pull/3949) by @kmendell)
- clarify ntfy token auth, require matrix credential, and tidy test menu labels ([#3951](https://github.com/getarcaneapp/arcane/pull/3951) by @kmendell)
- carry pre-deploy hook and deploy options through gitops sync import ([#3952](https://github.com/getarcaneapp/arcane/pull/3952) by @kmendell)
- display IPv6 addresses for containers and network members ([#3957](https://github.com/getarcaneapp/arcane/pull/3957) by @kmendell)
- link container overview volume and network counts to their tabs ([#3958](https://github.com/getarcaneapp/arcane/pull/3958) by @kmendell)
- add optional IP range to network creation ([#3959](https://github.com/getarcaneapp/arcane/pull/3959) by @kmendell)
- support for downloading container logs ([#3960](https://github.com/getarcaneapp/arcane/pull/3960) by @kmendell)
- discover S3 backups and re-key volume backups to the recovery key ([#3885](https://github.com/getarcaneapp/arcane/pull/3885) by @neurekadev)
- allow decimal CPU limits for Trivy scans ([#3972](https://github.com/getarcaneapp/arcane/pull/3972) by @kmendell)

### Bug fixes

- allow defining git identity for pushes ([#3935](https://github.com/getarcaneapp/arcane/pull/3935) by @kmendell)
- add explicit env backup switch with warning for project backup ([#3937](https://github.com/getarcaneapp/arcane/pull/3937) by @kmendell)
- surface OIDC and settings errors, allow clearing the OIDC secret, require it while enabled ([#3954](https://github.com/getarcaneapp/arcane/pull/3954) by @kmendell)
- hide Automations tab and stop jobs polling without jobs:manage ([#3963](https://github.com/getarcaneapp/arcane/pull/3963) by @kmendell)
- run legacy users.roles backfill once ([#3964](https://github.com/getarcaneapp/arcane/pull/3964) by @kmendell)
- use port number from agent address input in docker snippets ([#3955](https://github.com/getarcaneapp/arcane/pull/3955) by @tinkrynite)
- add missing job commands to edge tunnel([6af4589](https://github.com/getarcaneapp/arcane/commit/6af4589a12376f7fe40a9f1d8778fbbe6e5afbf4) by @kmendell)

### Other

- update theme colors and allow inheriting from them colors ([#3965](https://github.com/getarcaneapp/arcane/pull/3965) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.11.1...v2.12.0

## v2.11.1

### Bug fixes

- align first-login password validation with configured policy([b71892d](https://github.com/getarcaneapp/arcane/commit/b71892d0902480a5e430bf4c10439d167508301c) by @kmendell)
- fall back to cpuset for trivy when the docker host lacks CFS quota support ([#3910](https://github.com/getarcaneapp/arcane/pull/3910) by @kmendell)
- allow disabling vulnerability management per environment ([#3914](https://github.com/getarcaneapp/arcane/pull/3914) by @kmendell)
- pull pre-deploy runner images with configured registry credentials ([#3918](https://github.com/getarcaneapp/arcane/pull/3918) by @kmendell)
- preserve existing file mode when saving project and global env files ([#3919](https://github.com/getarcaneapp/arcane/pull/3919) by @kmendell)
- preserve configured directory mode for gitops directory-sync project roots ([#3920](https://github.com/getarcaneapp/arcane/pull/3920) by @kmendell)
- keep environment detail page stable during navigation back to the list ([#3921](https://github.com/getarcaneapp/arcane/pull/3921) by @kmendell)
- sort projects by live status instead of the stale persisted column ([#3923](https://github.com/getarcaneapp/arcane/pull/3923) by @kmendell)
- treat identity bind mounts as mapped when re-resolving escaped relative compose paths ([#3924](https://github.com/getarcaneapp/arcane/pull/3924) by @kmendell)
- preserve notification event subscriptions on partial settings updates and warn when none are subscribed ([#3925](https://github.com/getarcaneapp/arcane/pull/3925) by @kmendell)
- prevent passkey MFA failures caused by reactive options ([#3926](https://github.com/getarcaneapp/arcane/pull/3926) by @kmendell)
- stop project log panel from recursing on viewer stop callback ([#3927](https://github.com/getarcaneapp/arcane/pull/3927) by @kmendell)
- fail image patching early when Docker lacks the containerd image store ([#3928](https://github.com/getarcaneapp/arcane/pull/3928) by @kmendell)
- end dashboard stats loading on stream failure and retry on refresh ([#3930](https://github.com/getarcaneapp/arcane/pull/3930) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.11.0...v2.11.1

## v2.11.0

### New features

- allow uploading non-UTF-8 files to workspaces ([#3859](https://github.com/getarcaneapp/arcane/pull/3859) by @neurekadev)
- stream docker daemon events to arcanes event log ([#3862](https://github.com/getarcaneapp/arcane/pull/3862) by @kmendell)
- add durable job execution and offline recovery ([#3863](https://github.com/getarcaneapp/arcane/pull/3863) by @kmendell)
- allow for tag based updates for containers ([#3865](https://github.com/getarcaneapp/arcane/pull/3865) by @kmendell)
- add support for filtering containers and projects by labels ([#3874](https://github.com/getarcaneapp/arcane/pull/3874) by @kmendell)
- support hidden containers via labels and Compose metadata ([#3875](https://github.com/getarcaneapp/arcane/pull/3875) by @kmendell)
- link Git-managed projects and synced files to their repository ([#3879](https://github.com/getarcaneapp/arcane/pull/3879) by @FusselTV)
- add recovery key dropdown with import and reset confirmation ([#3884](https://github.com/getarcaneapp/arcane/pull/3884) by @neurekadev)

### Bug fixes

- surface sync failures and track manual sync as an activity ([#3854](https://github.com/getarcaneapp/arcane/pull/3854) by @kmendell)
- improve user validation and password policy feedback ([#3851](https://github.com/getarcaneapp/arcane/pull/3851) by @baejihoon)
- surface JWKS initialization errors instead of readiness timeouts([eeb79a6](https://github.com/getarcaneapp/arcane/commit/eeb79a68e86702825eca2531b933c9bd801d6201) by @kmendell)
- normalize identity and display text with Kit struct tags ([#3856](https://github.com/getarcaneapp/arcane/pull/3856) by @kmendell)
- repair auto-update recovery and integrate jobs with activities ([#3867](https://github.com/getarcaneapp/arcane/pull/3867) by @kmendell)
- detect missing S3 repositories and pause remote backups ([#3869](https://github.com/getarcaneapp/arcane/pull/3869) by @kmendell)
- surface per-container auto-update outcomes in the job output ([#3872](https://github.com/getarcaneapp/arcane/pull/3872) by @kmendell)
- enforce admin requirements for environment tokens ([#3881](https://github.com/getarcaneapp/arcane/pull/3881) by @kmendell)
- add missing routes to edge tunnel([88514f7](https://github.com/getarcaneapp/arcane/commit/88514f756319179e407c96a5b9226825944ccdc0) by @kmendell)
- clarify credential requirements when changing repository URLs ([#3886](https://github.com/getarcaneapp/arcane/pull/3886) by @kmendell)
- handle Easy Join discovery on non-manager environments ([#3902](https://github.com/getarcaneapp/arcane/pull/3902) by @kmendell)
- stack labels in mobile navigation([de66d63](https://github.com/getarcaneapp/arcane/commit/de66d6330d6cf19584b38aa201ae56f8047ebda1) by @kmendell)
- discover and diagnose projects with an unreadable .env ([#3909](https://github.com/getarcaneapp/arcane/pull/3909) by @kmendell)

### Performance improvements

- improve table scrolling while preserving glass effects([ca9917f](https://github.com/getarcaneapp/arcane/commit/ca9917fc5cbdd462734754409c5657908bd30475) by @kmendell)

### Dependencies

- bump go.getarcane.app/acfs to v0.6.0 ([#3857](https://github.com/getarcaneapp/arcane/pull/3857) by @kmendell)
- bump charm.land/log/v2 from 2.0.0 to 2.0.1 in /cli ([#3890](https://github.com/getarcaneapp/arcane/pull/3890) by @dependabot[bot])
- bump github.com/containerd/containerd/v2 from 2.3.4 to 2.3.5 in /backend ([#3895](https://github.com/getarcaneapp/arcane/pull/3895) by @dependabot[bot])
- bump golang.org/x/time from 0.15.0 to 0.16.0 in /backend ([#3894](https://github.com/getarcaneapp/arcane/pull/3894) by @dependabot[bot])
- bump golang.org/x/sys from 0.47.0 to 0.48.0 in /backend ([#3889](https://github.com/getarcaneapp/arcane/pull/3889) by @dependabot[bot])
- bump golang.org/x/oauth2 from 0.36.0 to 0.37.0 in /backend ([#3892](https://github.com/getarcaneapp/arcane/pull/3892) by @dependabot[bot])
- bump golang.org/x/sync from 0.22.0 to 0.23.0 in /backend ([#3893](https://github.com/getarcaneapp/arcane/pull/3893) by @dependabot[bot])
- bump golang.org/x/mod from 0.40.0 to 0.41.0 in /backend ([#3888](https://github.com/getarcaneapp/arcane/pull/3888) by @dependabot[bot])
- bump modernc.org/sqlite from 1.57.0 to 1.58.0 in /backend ([#3891](https://github.com/getarcaneapp/arcane/pull/3891) by @dependabot[bot])

### Other

- centralize Compose workflows and consolidate files ([#3860](https://github.com/getarcaneapp/arcane/pull/3860) by @kmendell)
- move from svelte-check-rs to official svelte-check([3dac10c](https://github.com/getarcaneapp/arcane/commit/3dac10c2d53e2cae90e63b18e468c9263347c693) by @kmendell)
- consolidate frontend components ([#3864](https://github.com/getarcaneapp/arcane/pull/3864) by @kmendell)
- adopt Echo request IDs and SPA static middleware ([#3873](https://github.com/getarcaneapp/arcane/pull/3873) by @kmendell)
- cleanup effect usage and use proper svelte reactivity ([#3904](https://github.com/getarcaneapp/arcane/pull/3904) by @kmendell)
- align frontend stores and attachments with sveltes best practices ([#3907](https://github.com/getarcaneapp/arcane/pull/3907) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.10.2...v2.11.0

## v2.10.2

### Bug fixes

- surface container shell close reasons and drop websocket compression([30e1bb5](https://github.com/getarcaneapp/arcane/commit/30e1bb590a34d9aeded744a71d39e8709b3b7b33) by @kmendell)
- surface container shell close reasons and drop websocket compression ([#3814](https://github.com/getarcaneapp/arcane/pull/3814) by @kmendell)
- skip overlapping cron job runs([51cf6bb](https://github.com/getarcaneapp/arcane/commit/51cf6bb6a1049a01596a5933ddb2508de6938dea) by @kmendell)
- skip overlapping cron job runs ([#3815](https://github.com/getarcaneapp/arcane/pull/3815) by @kmendell)
- refactor image digest inspection logic ([#3826](https://github.com/getarcaneapp/arcane/pull/3826) by @jdrouhard)
- keep first-login password dialog open and clear the flag on admin password change ([#3831](https://github.com/getarcaneapp/arcane/pull/3831) by @kmendell)
- let the frontend recover from stale chunks after a redeploy([8c294a7](https://github.com/getarcaneapp/arcane/commit/8c294a7316f3616a704edfec366f4adccd91a577) by @kmendell)
- keep edge agents on gRPC after a manager restart([4febf6d](https://github.com/getarcaneapp/arcane/commit/4febf6d0dcf64997b53cba7743d082b4c7550979) by @kmendell)
- show digest-pinned image references ([#3836](https://github.com/getarcaneapp/arcane/pull/3836) by @kmendell)
- hide passkey login when no credentials are registered([b7b568e](https://github.com/getarcaneapp/arcane/commit/b7b568e1a6911bf1b8369de129af792fb0f23e4e) by @kmendell)
- honor SSH usernames in Git repository URLs([837fe10](https://github.com/getarcaneapp/arcane/commit/837fe10c92ddbb2391d7b13475d475a68f7fca2c) by @kmendell)
- support host memory accounting for Docker inside LXC ([#3846](https://github.com/getarcaneapp/arcane/pull/3846) by @kmendell)
- load project digests automatically on page entry([8d5eaeb](https://github.com/getarcaneapp/arcane/commit/8d5eaeb9dda0072736eb67272de4d7d781d7472b) by @kmendell)
- sort environments by name with current selection first([4e0f1dc](https://github.com/getarcaneapp/arcane/commit/4e0f1dcfc074a4562b59ef03ee49dabbd68f40f5) by @kmendell)
- rate-limit webhook triggers by token instead of client IP ([#3742](https://github.com/getarcaneapp/arcane/pull/3742) by @ohOgil)
- run backups in an activity instead of locking the ui ([#3847](https://github.com/getarcaneapp/arcane/pull/3847) by @kmendell)

### Performance improvements

- serve cached auth token state([65fcfa6](https://github.com/getarcaneapp/arcane/commit/65fcfa637919992c81b373396265455a1f08ae3c) by @kmendell)
- serve cached auth token state ([#3816](https://github.com/getarcaneapp/arcane/pull/3816) by @kmendell)
- route docker deamon calls through singleflight callers ([#3818](https://github.com/getarcaneapp/arcane/pull/3818) by @kmendell)
- shared one stream producer across all clients ([#3819](https://github.com/getarcaneapp/arcane/pull/3819) by @kmendell)
- lookup copa targets by digest vs db queries ([#3821](https://github.com/getarcaneapp/arcane/pull/3821) by @kmendell)
- validate metadata cache by file mtime and resolve in parallel ([#3823](https://github.com/getarcaneapp/arcane/pull/3823) by @kmendell)
- serve the CVE list from a normalized table ([#3825](https://github.com/getarcaneapp/arcane/pull/3825) by @kmendell)
- bound scheduled scans, skip unchanged images, stop remounting on navigation ([#3829](https://github.com/getarcaneapp/arcane/pull/3829) by @kmendell)
- dispatch notification providers concuurently ([#3820](https://github.com/getarcaneapp/arcane/pull/3820) by @kmendell)

### Dependencies

- bump ky from 2.0.2 to 2.1.0([5700fb7](https://github.com/getarcaneapp/arcane/commit/5700fb7f52a95e3e21ab0fce8d5a7e453cb0201c) by @dependabot[bot])
- bump ky from 2.0.2 to 2.1.0 ([#3802](https://github.com/getarcaneapp/arcane/pull/3802) by @kmendell)
- bump the tanstack-table group across 1 directory with 2 updates([f58bc47](https://github.com/getarcaneapp/arcane/commit/f58bc47404cbc61ca0c2a62a4d48436e5b2b5688) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3799](https://github.com/getarcaneapp/arcane/pull/3799) by @kmendell)
- bump svelte from 5.56.10 to 5.57.0([3db4f4a](https://github.com/getarcaneapp/arcane/commit/3db4f4a591fd43aff54d5d9ca679780f6d9c5e35) by @dependabot[bot])
- bump svelte from 5.56.10 to 5.57.0 ([#3808](https://github.com/getarcaneapp/arcane/pull/3808) by @kmendell)
- bump react-email from 6.9.2 to 6.9.3([0cbb259](https://github.com/getarcaneapp/arcane/commit/0cbb2590792d935ff2c7a20468e91edc3b318304) by @dependabot[bot])
- bump react-email from 6.9.2 to 6.9.3 ([#3806](https://github.com/getarcaneapp/arcane/pull/3806) by @kmendell)
- bump @tanstack/svelte-query from 6.1.43 to 6.1.48([917e6c2](https://github.com/getarcaneapp/arcane/commit/917e6c267748da315f93855dadbea3444466f12c) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.43 to 6.1.48 ([#3807](https://github.com/getarcaneapp/arcane/pull/3807) by @kmendell)
- bump pnpm to v12.2.1([7d33837](https://github.com/getarcaneapp/arcane/commit/7d33837fd5a2d8bfd9617dabe7347f1ea06ca1c2) by @kmendell)
- bump @xyflow/svelte from 1.6.3 to 1.6.5 ([#3810](https://github.com/getarcaneapp/arcane/pull/3810) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.18.0 to 0.19.0 in /backend ([#3840](https://github.com/getarcaneapp/arcane/pull/3840) by @dependabot[bot])
- bump golang.org/x/crypto from 0.55.0 to 0.56.0 in /backend ([#3844](https://github.com/getarcaneapp/arcane/pull/3844) by @dependabot[bot])
- bump github.com/coreos/go-oidc/v3 from 3.20.0 to 3.21.0 in /backend ([#3845](https://github.com/getarcaneapp/arcane/pull/3845) by @dependabot[bot])
- bump github.com/pressly/goose/v3 from 3.27.3 to 3.28.0 in /backend ([#3841](https://github.com/getarcaneapp/arcane/pull/3841) by @dependabot[bot])
- bump github.com/klauspost/compress from 1.19.2 to 1.20.0 in /backend ([#3843](https://github.com/getarcaneapp/arcane/pull/3843) by @dependabot[bot])
- bump github.com/mattn/go-runewidth from 0.0.28 to 0.0.29 in /cli ([#3838](https://github.com/getarcaneapp/arcane/pull/3838) by @dependabot[bot])

### Other

- allow choosing the registries for arcane-tools and trivy dbs ([#3830](https://github.com/getarcaneapp/arcane/pull/3830) by @kmendell)
- cleanup duplicate http client logic([8a74c1b](https://github.com/getarcaneapp/arcane/commit/8a74c1b729e6bd0b02e1bcf17a824cc445cb2eb3) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.10.1...v2.10.2

## v2.10.1

### Bug fixes

- fallback to username when display name is unset in sidebar user menu([0c7174f](https://github.com/getarcaneapp/arcane/commit/0c7174f1089079d79535563ac2d54b032ea6914a) by @kmendell)
- issue a compact browser session cookie instead of the bigger ML-DSA access JWT([df7c24c](https://github.com/getarcaneapp/arcane/commit/df7c24c85e9d4fa9d380532db928ecc3aa13dc17) by @kmendell)
- issue a compact browser session cookie instead of the bigger ML-DSA access JWT ([#3813](https://github.com/getarcaneapp/arcane/pull/3813) by @kmendell)

### Dependencies

- bump zod from 4.4.3 to 4.5.4 ([#3812](https://github.com/getarcaneapp/arcane/pull/3812) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 in /backend([c9ad2e6](https://github.com/getarcaneapp/arcane/commit/c9ad2e6f9f9751764e5608128b7e55abf9349b88) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.26.7 to 4.26.8 in /backend ([#3798](https://github.com/getarcaneapp/arcane/pull/3798) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.10.0...v2.10.1

## v2.10.0

### New features

- add selective system restores and harden recovery ([#3708](https://github.com/getarcaneapp/arcane/pull/3708) by @neurekadev)
- add experimental Convert to Compose for running containers ([#3746](https://github.com/getarcaneapp/arcane/pull/3746) by @kmendell)
- add copacetic direct image patching ([#3744](https://github.com/getarcaneapp/arcane/pull/3744) by @kmendell)
- add native apple push notifications for the ios app ([#3783](https://github.com/getarcaneapp/arcane/pull/3783) by @kmendell)
- honor COMPOSE_FILE and other pre-defined env vars ([#3709](https://github.com/getarcaneapp/arcane/pull/3709) by @kmendell)
- sessions, OIDC, passkeys, and edge mTLS now signed and verified with ML-DSA-87 ([#3785](https://github.com/getarcaneapp/arcane/pull/3785) by @kmendell)
- add system-managed volume backup scheduling ([#3737](https://github.com/getarcaneapp/arcane/pull/3737) by @neurekadev)

### Bug fixes

- only patch os level issues with copa([e95c553](https://github.com/getarcaneapp/arcane/commit/e95c55326a59a615993113e0ee809df734a40b0a) by @kmendell)
- return 200 from environment health check([6b46c36](https://github.com/getarcaneapp/arcane/commit/6b46c36a237328fc0728ac8fd02e8bc79a149986) by @kmendell)
- serialize explicit empty values in partial-update DTOs with omitzero([2459256](https://github.com/getarcaneapp/arcane/commit/24592561d9154da35d7fecd380e12c50e3c5783a) by @kmendell)
- write workspace files as the volume's runtime identity instead of root ([#3745](https://github.com/getarcaneapp/arcane/pull/3745) by @kmendell)
- store raw trivy reports in the database and fix patch-target pagination([53e7e82](https://github.com/getarcaneapp/arcane/commit/53e7e82715bfebd9ed0d1a27dc0b777d0bbd68b0) by @kmendell)
- honor UI container exclusions in image update discovery ([#3763](https://github.com/getarcaneapp/arcane/pull/3763) by @kmendell)
- match Docker CLI memory accounting for cgroup v1 containers([4c479f1](https://github.com/getarcaneapp/arcane/commit/4c479f1c5b01ae6932e2de2ad91ca79aa6874edc) by @kmendell)
- stop checking Arcane-built local images against a registry([8d10b7d](https://github.com/getarcaneapp/arcane/commit/8d10b7db2d34aefa44f0f9a684f3b84b2ae355d7) by @kmendell)
- purge leftover git clone scratch directories ([#3771](https://github.com/getarcaneapp/arcane/pull/3771) by @kmendell)
- resolve upgrade target image for blank-target self-upgrades ([#3772](https://github.com/getarcaneapp/arcane/pull/3772) by @kmendell)
- preserve stderr stream and Docker timestamps in project logs ([#3770](https://github.com/getarcaneapp/arcane/pull/3770) by @kmendell)
- query image update info directly instead of caching per container listing([509c6e8](https://github.com/getarcaneapp/arcane/commit/509c6e81babef8c3ac0b4bf9c418c1d3115c50a8) by @kmendell)
- cut S3 backup download amplification ([#3773](https://github.com/getarcaneapp/arcane/pull/3773) by @kmendell)
- allow Viewer role to browse Swarm resources ([#3779](https://github.com/getarcaneapp/arcane/pull/3779) by @kmendell)
- accept display name in email notification From Address ([#3776](https://github.com/getarcaneapp/arcane/pull/3776) by @ohOgil)
- keep dialog width wrapped inside the content([5e7acb6](https://github.com/getarcaneapp/arcane/commit/5e7acb61d3bb6ef4bc60a80266c424f1d40d02c2) by @kmendell)
- trigger agent self-upgrades asynchronously and pass the manager's resolved target version ([#3786](https://github.com/getarcaneapp/arcane/pull/3786) by @kmendell)
- forward registry auth when deploying a Swarm stack from Git Sync or a source edit ([#3787](https://github.com/getarcaneapp/arcane/pull/3787) by @elfensky)

### Performance improvements

- fix performance issues when scrolling tables in all views([1243d8e](https://github.com/getarcaneapp/arcane/commit/1243d8e0bafdc110b8443ef710d999e5104ce632) by @kmendell)

### Dependencies

- bump github.com/aquasecurity/trivy from 0.69.3 to 0.72.0 in /backend ([#3748](https://github.com/getarcaneapp/arcane/pull/3748) by @dependabot[bot])
- bump github.com/sirupsen/logrus from 1.10.0 to 1.10.1 in /backend ([#3753](https://github.com/getarcaneapp/arcane/pull/3753) by @dependabot[bot])
- bump github.com/quay/claircore from 1.5.52 to 1.5.53 in /backend ([#3747](https://github.com/getarcaneapp/arcane/pull/3747) by @dependabot[bot])
- bump github.com/samber/hot from 0.13.0 to 0.13.1 in /backend ([#3754](https://github.com/getarcaneapp/arcane/pull/3754) by @dependabot[bot])
- bump charm.land/bubbles/v2 from 2.2.0 to 2.2.1 in /cli ([#3752](https://github.com/getarcaneapp/arcane/pull/3752) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.39 to 6.1.43 ([#3761](https://github.com/getarcaneapp/arcane/pull/3761) by @dependabot[bot])
- bump github.com/google/go-containerregistry from 0.21.9 to 0.22.0 in /backend ([#3755](https://github.com/getarcaneapp/arcane/pull/3755) by @dependabot[bot])
- bump marked from 18.0.10 to 18.0.11 ([#3759](https://github.com/getarcaneapp/arcane/pull/3759) by @dependabot[bot])

### Other

- move frontend files into more maintainable structure([938882a](https://github.com/getarcaneapp/arcane/commit/938882a174322a1bbc6fe50fe926a4c61820797b) by @kmendell)
- use generics to eliminate rudundant logic ([#3683](https://github.com/getarcaneapp/arcane/pull/3683) by @kmendell)
- migrate JWT and JWKS handling to jwx v4 ([#3790](https://github.com/getarcaneapp/arcane/pull/3790) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.9.0...v2.10.0

## v2.9.0

### New features

- automated s3 backup ([#3459](https://github.com/getarcaneapp/arcane/pull/3459) by @affeldt28)
- batch container-update notifications ([#3650](https://github.com/getarcaneapp/arcane/pull/3650) by @wyx1818)
- add ability to edit standalone containers ([#3646](https://github.com/getarcaneapp/arcane/pull/3646) by @kmendell)
- add unused volume rename ([#3704](https://github.com/getarcaneapp/arcane/pull/3704) by @neurekadev)
- pull and redeploy images after GitOps sync for stopped projects ([#3698](https://github.com/getarcaneapp/arcane/pull/3698) by @ohOgil)

### CLI - New features

- add commands for latest server features and adopt hyphen-free command naming([d84511b](https://github.com/getarcaneapp/arcane/commit/d84511b8d67bef5fe3117832c9173ecc987e38da) by @kmendell)
- add vulnerabilities, activities, and webhooks commands with e2e coverage([f4f9df0](https://github.com/getarcaneapp/arcane/commit/f4f9df0e8f1373a9e7fcba145383fcda8b4b3fc2) by @kmendell)

### Bug fixes

- stable ordering for page walks without an explicit sort ([#3648](https://github.com/getarcaneapp/arcane/pull/3648) by @kmendell)
- percent-decode path parameters before use ([#3682](https://github.com/getarcaneapp/arcane/pull/3682) by @kmendell)
- show git-synced project files read-only instead of hiding or crashing ([#3690](https://github.com/getarcaneapp/arcane/pull/3690) by @kmendell)
- backend not sending build directive for projects ([#3691](https://github.com/getarcaneapp/arcane/pull/3691) by @kmendell)
- allow assigning roles to OIDC users and handle username collisions on OIDC login ([#3692](https://github.com/getarcaneapp/arcane/pull/3692) by @kmendell)
- make update-all dialog list scroll with large fleets([b7a619b](https://github.com/getarcaneapp/arcane/commit/b7a619b2c7f8f08f05cc78f3db51ac6aa63e9ef4) by @kmendell)
- validate cgroup-derived container ID during self-detection under network_mode service ([#3710](https://github.com/getarcaneapp/arcane/pull/3710) by @kmendell)
- handle discovered Compose project updates ([#3711](https://github.com/getarcaneapp/arcane/pull/3711) by @kmendell)

### Dependencies

- bump @sveltejs/kit from 3.0.0-next.21 to 3.0.0-next.23 ([#3672](https://github.com/getarcaneapp/arcane/pull/3672) by @dependabot[bot])
- bump svelte from 5.56.8 to 5.56.9 ([#3666](https://github.com/getarcaneapp/arcane/pull/3666) by @dependabot[bot])
- bump svelte-sonner from 1.1.1 to 1.2.1 ([#3670](https://github.com/getarcaneapp/arcane/pull/3670) by @dependabot[bot])
- bump @xyflow/svelte from 1.6.2 to 1.6.3 ([#3668](https://github.com/getarcaneapp/arcane/pull/3668) by @dependabot[bot])
- bump charm.land/lipgloss/v2 from 2.0.5 to 2.0.6 in /cli ([#3662](https://github.com/getarcaneapp/arcane/pull/3662) by @dependabot[bot])
- bump @codemirror/view from 6.43.8 to 6.43.9 in the codemirror group across 1 directory ([#3664](https://github.com/getarcaneapp/arcane/pull/3664) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 5 updates ([#3731](https://github.com/getarcaneapp/arcane/pull/3731) by @dependabot[bot])
- bump github.com/samber/slog-echo/v2 from 2.0.0 to 2.1.0 in /backend ([#3735](https://github.com/getarcaneapp/arcane/pull/3735) by @dependabot[bot])
- bump go.getarcane.app/acfs from 0.4.1 to 0.4.2 in /cli ([#3722](https://github.com/getarcaneapp/arcane/pull/3722) by @dependabot[bot])
- bump github.com/mattn/go-runewidth from 0.0.27 to 0.0.28 in /cli ([#3719](https://github.com/getarcaneapp/arcane/pull/3719) by @dependabot[bot])
- bump go.getarcane.app/acfs from 0.4.1 to 0.4.2 in /backend ([#3732](https://github.com/getarcaneapp/arcane/pull/3732) by @dependabot[bot])
- bump go.getarcane.app/updater from 0.7.2 to 0.7.3 in /backend ([#3733](https://github.com/getarcaneapp/arcane/pull/3733) by @dependabot[bot])
- bump go.getarcane.app/docker/convert from 0.1.0 to 0.2.0 in /backend ([#3734](https://github.com/getarcaneapp/arcane/pull/3734) by @dependabot[bot])
- bump charm.land/bubbletea/v2 from 2.0.8 to 2.0.9 in /cli ([#3720](https://github.com/getarcaneapp/arcane/pull/3720) by @dependabot[bot])
- bump charm.land/bubbles/v2 from 2.1.1 to 2.2.0 in /cli ([#3721](https://github.com/getarcaneapp/arcane/pull/3721) by @dependabot[bot])
- bump @sveltejs/kit from 3.0.0-next.23 to 3.0.0-next.25 ([#3727](https://github.com/getarcaneapp/arcane/pull/3727) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.38 to 6.1.39 ([#3725](https://github.com/getarcaneapp/arcane/pull/3725) by @dependabot[bot])
- bump bits-ui from 2.18.1 to 2.19.0 ([#3728](https://github.com/getarcaneapp/arcane/pull/3728) by @dependabot[bot])
- bump marked from 18.0.9 to 18.0.10 ([#3729](https://github.com/getarcaneapp/arcane/pull/3729) by @dependabot[bot])
- bump vite-plus to 0.3.0([f3002cb](https://github.com/getarcaneapp/arcane/commit/f3002cbd30db67f0bd4e05feaf9dec830b1b35a3) by @kmendell)
- bump svelte from 5.56.9 to 5.56.10 ([#3724](https://github.com/getarcaneapp/arcane/pull/3724) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.7 to 3.17.8 ([#3723](https://github.com/getarcaneapp/arcane/pull/3723) by @dependabot[bot])

### Other

- upgrade to go 1.27.0 ([#3680](https://github.com/getarcaneapp/arcane/pull/3680) by @kmendell)
- use native temporal for time/date parsing ([#3714](https://github.com/getarcaneapp/arcane/pull/3714) by @kmendell)
- use ai generation for github release notes ([#3739](https://github.com/getarcaneapp/arcane/pull/3739) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.8.1...v2.9.0

## v2.8.1

### Bug fixes

- report never-pulled image refs as a distinct 'not pulled' state instead of failing the update check ([#3631](https://github.com/getarcaneapp/arcane/pull/3631) by @kmendell)
- localize category cards ([#3596](https://github.com/getarcaneapp/arcane/pull/3596) by @InfinityPacer)
- coalesce concurrent Docker image/container list calls to cut duplicate decodes ([#3635](https://github.com/getarcaneapp/arcane/pull/3635) by @kmendell)
- gate project archiving on live Docker state instead of stale persisted status([c487936](https://github.com/getarcaneapp/arcane/commit/c487936819c6dfbc8ed651293f149d89bf76edfd) by @kmendell)
- use stored credentials for non-Docker Hub registries ([#3639](https://github.com/getarcaneapp/arcane/pull/3639) by @BobzTH)
- add missing options to project redeploy dropdown([f7cb885](https://github.com/getarcaneapp/arcane/commit/f7cb8856213112e994132dbf8380bfca91dd4ecf) by @kmendell)
- go1.26.6 h2c ReadHeaderTimeout regression([6d4f222](https://github.com/getarcaneapp/arcane/commit/6d4f222389cfa48e52d575bc3ae4a459904053cc) by @kmendell)
- use errors.Is(err, fs.ErrNotExist) for acfs error checks ([#3647](https://github.com/getarcaneapp/arcane/pull/3647) by @rohitkumbhar)
- unblock git sync workspaces and pre-deploy hooks on permission edges ([#3637](https://github.com/getarcaneapp/arcane/pull/3637) by @kmendell)

### Dependencies

- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3616](https://github.com/getarcaneapp/arcane/pull/3616) by @dependabot[bot])
- bump golang.org/x/mod from 0.38.0 to 0.39.0 in /backend ([#3618](https://github.com/getarcaneapp/arcane/pull/3618) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3613](https://github.com/getarcaneapp/arcane/pull/3613) by @dependabot[bot])
- bump github.com/docker/compose to v5.5.0 ([#3643](https://github.com/getarcaneapp/arcane/pull/3643) by @kmendell)
- bump to go v1.26.6([ce37184](https://github.com/getarcaneapp/arcane/commit/ce371847f03e061e4adabdbaf36b52933512b9cb) by @kmendell)

### Other

- move models into standalone domain packages ([#3636](https://github.com/getarcaneapp/arcane/pull/3636) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.8.0...v2.8.1

## v2.8.0

### New features

- update ui layout and consolidate views ([#3534](https://github.com/getarcaneapp/arcane/pull/3534) by @kmendell)
- add volume workspace ([#3497](https://github.com/getarcaneapp/arcane/pull/3497) by @NeurekaSoftware)
- add animated logos([a2f597e](https://github.com/getarcaneapp/arcane/commit/a2f597e8d4113e2ba912772ab075b8dd703e2cc0) by @kmendell)
- chunked upload sessions for large-file endpoints ([#3595](https://github.com/getarcaneapp/arcane/pull/3595) by @kmendell)
- add ability to tag projects ([#3601](https://github.com/getarcaneapp/arcane/pull/3601) by @kmendell)

### Bug fixes

- move ios app passkey logic to backend([3b0fc6a](https://github.com/getarcaneapp/arcane/commit/3b0fc6aabea534c6d1aaad37098e182f05428c6e) by @kmendell)
- return actual passkey identity([1ef7cc5](https://github.com/getarcaneapp/arcane/commit/1ef7cc5cc171f0f0f085b699c40558c3c678cac6) by @kmendell)
- keep detecting passkeys with old ids([bfc35fb](https://github.com/getarcaneapp/arcane/commit/bfc35fbce03a59c6208b7087fd2ccf1ee856692b) by @kmendell)
- serialize concurrent per-container updates to prevent stranded recreate ([#3541](https://github.com/getarcaneapp/arcane/pull/3541) by @JoeJoeflyn)
- put arcane binary on $PATH in container images ([#3547](https://github.com/getarcaneapp/arcane/pull/3547) by @JoeJoeflyn)
- editor line highlight and selection rendering fully opaque on default accent color ([#3554](https://github.com/getarcaneapp/arcane/pull/3554) by @kmendell)
- git sync no longer fails on sockets or unreadable files outside the repo ([#3561](https://github.com/getarcaneapp/arcane/pull/3561) by @kmendell)
- allow saving compose files with includes outside the project directory ([#3556](https://github.com/getarcaneapp/arcane/pull/3556) by @kmendell)
- make compose up wait timeout configurable so long depends_on conditions don't abort deploys ([#3557](https://github.com/getarcaneapp/arcane/pull/3557) by @kmendell)
- webhook trigger endpoint responds 202 immediately instead of blocking until action completes ([#3558](https://github.com/getarcaneapp/arcane/pull/3558) by @kmendell)
- redeploy swarm stack when saving edited stack source ([#3559](https://github.com/getarcaneapp/arcane/pull/3559) by @kmendell)
- allow logging in with email address ([#3555](https://github.com/getarcaneapp/arcane/pull/3555) by @kmendell)
- actionable error when the projects directory is unreadable by the runtime user([802ab89](https://github.com/getarcaneapp/arcane/commit/802ab891393089fe4f829c3b7b7daec12e176cef) by @kmendell)
- only log environment connect/disconnect events on real state transitions ([#3564](https://github.com/getarcaneapp/arcane/pull/3564) by @kmendell)
- resolve docker.sock host path for self-upgrade when using network_mode service ([#3565](https://github.com/getarcaneapp/arcane/pull/3565) by @kmendell)
- pick a DOCKER_HOST-reachable network for the self-update upgrader ([#3566](https://github.com/getarcaneapp/arcane/pull/3566) by @kmendell)
- dispatch agent notifications over the edge tunnel so remote environments send notifications ([#3567](https://github.com/getarcaneapp/arcane/pull/3567) by @kmendell)
- report CPU count from scheduler affinity so LXC core limits are respected ([#3568](https://github.com/getarcaneapp/arcane/pull/3568) by @kmendell)
- surface container shell websocket close codes for disconnect diagnostics ([#3569](https://github.com/getarcaneapp/arcane/pull/3569) by @kmendell)
- serve named pprof profiles instead of the index page ([#3563](https://github.com/getarcaneapp/arcane/pull/3563) by @rknightion)
- false 409 workspace conflict when saving files in imported projects ([#3560](https://github.com/getarcaneapp/arcane/pull/3560) by @kmendell)
- prevent white flash on page load and refreshes([a680185](https://github.com/getarcaneapp/arcane/commit/a68018557486f1f3ca2b70efcc97cc792afbcf13) by @kmendell)
- stop loading every scan blob to serve one list page ([#3610](https://github.com/getarcaneapp/arcane/pull/3610) by @kmendell)
- show the real v2.x.x-next.xx upgrade target for next builds([5321b2a](https://github.com/getarcaneapp/arcane/commit/5321b2a776ecacfe0c6f4b924fe21fb81f5cf79f) by @kmendell)

### Performance improvements

- cache validated API keys and debounce last_used_at writes ([#3603](https://github.com/getarcaneapp/arcane/pull/3603) by @kmendell)
- omit the output column from the build history list query ([#3604](https://github.com/getarcaneapp/arcane/pull/3604) by @kmendell)
- filter unhealthy containers at the daemon in auto-heal ([#3605](https://github.com/getarcaneapp/arcane/pull/3605) by @kmendell)
- stop building a new Docker CLI per compose call ([#3607](https://github.com/getarcaneapp/arcane/pull/3607) by @kmendell)
- share snapshot production and cheapen badge queries ([#3608](https://github.com/getarcaneapp/arcane/pull/3608) by @kmendell)
- cache GPU stats and pace the system-stats sampler to subscribers ([#3609](https://github.com/getarcaneapp/arcane/pull/3609) by @kmendell)
- batch message appends and drop the per-line re-SELECT ([#3611](https://github.com/getarcaneapp/arcane/pull/3611) by @kmendell)
- materialize the effective config once per refresh ([#3619](https://github.com/getarcaneapp/arcane/pull/3619) by @kmendell)

### Dependencies

- bump github.com/google/go-containerregistry from 0.21.7 to 0.21.8 in /backend ([#3529](https://github.com/getarcaneapp/arcane/pull/3529) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.26.6 to 4.26.7 in /backend ([#3530](https://github.com/getarcaneapp/arcane/pull/3530) by @dependabot[bot])
- bump gorm.io/driver/postgres from 1.6.1 to 1.6.2 in /backend ([#3528](https://github.com/getarcaneapp/arcane/pull/3528) by @dependabot[bot])
- bump the aws-sdk-go-v2 group across 1 directory with 3 updates ([#3527](https://github.com/getarcaneapp/arcane/pull/3527) by @dependabot[bot])
- bump @internationalized/date from 3.12.2 to 3.12.3 ([#3521](https://github.com/getarcaneapp/arcane/pull/3521) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3514](https://github.com/getarcaneapp/arcane/pull/3514) by @dependabot[bot])
- bump tailwind-variants from 3.3.0 to 3.3.1 ([#3523](https://github.com/getarcaneapp/arcane/pull/3523) by @dependabot[bot])
- bump pnpm to v11.21.0([9e2fe2f](https://github.com/getarcaneapp/arcane/commit/9e2fe2f2af615338e8fc55edb91b43c2f86ad96a) by @kmendell)
- bump github.com/docker/cli from 29.7.1+incompatible to 29.7.2+incompatible in /backend ([#3590](https://github.com/getarcaneapp/arcane/pull/3590) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3575](https://github.com/getarcaneapp/arcane/pull/3575) by @dependabot[bot])
- bump github.com/moby/buildkit from 0.32.1 to 0.32.2 in /backend ([#3587](https://github.com/getarcaneapp/arcane/pull/3587) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.16.3 to 0.17.0 in /backend ([#3585](https://github.com/getarcaneapp/arcane/pull/3585) by @dependabot[bot])
- bump github.com/libtnb/sqlite from 1.2.1 to 1.2.2 in /backend ([#3592](https://github.com/getarcaneapp/arcane/pull/3592) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3584](https://github.com/getarcaneapp/arcane/pull/3584) by @dependabot[bot])
- bump github.com/google/go-containerregistry from 0.21.8 to 0.21.9 in /backend ([#3593](https://github.com/getarcaneapp/arcane/pull/3593) by @dependabot[bot])
- bump github.com/klauspost/compress from 1.19.1 to 1.19.2 in /backend ([#3588](https://github.com/getarcaneapp/arcane/pull/3588) by @dependabot[bot])
- bump the codemirror group across 1 directory with 2 updates ([#3576](https://github.com/getarcaneapp/arcane/pull/3576) by @dependabot[bot])
- bump react-email from 6.9.1 to 6.9.2 ([#3583](https://github.com/getarcaneapp/arcane/pull/3583) by @dependabot[bot])
- bump marked from 18.0.7 to 18.0.9 ([#3591](https://github.com/getarcaneapp/arcane/pull/3591) by @dependabot[bot])
- bump go.getarcane.app/builds to v0.3.1([6d2ec79](https://github.com/getarcaneapp/arcane/commit/6d2ec79bdfe810ec5422e30b7198ffbc86c28c17) by @kmendell)
- bump @sveltejs/kit from 3.0.0-next.13 to 3.0.0-next.21 ([#3579](https://github.com/getarcaneapp/arcane/pull/3579) by @dependabot[bot])
- bump google.golang.org/protobuf from 1.36.12-0.20260120151049-f2248ac996af to 1.36.12 in /backend ([#3617](https://github.com/getarcaneapp/arcane/pull/3617) by @dependabot[bot])

### Other

- use proper tanstack-table v9 logic([5c3c7b7](https://github.com/getarcaneapp/arcane/commit/5c3c7b703564aec47a77a72fcf69dc4805334127) by @kmendell)
- reorganize services into domain packages ([#3546](https://github.com/getarcaneapp/arcane/pull/3546) by @kmendell)
- move manual file reading/writing/parsing to go.getarcane.app/acfs ([#3552](https://github.com/getarcaneapp/arcane/pull/3552) by @kmendell)
- finish consolidating backend file handling onto acfs ([#3570](https://github.com/getarcaneapp/arcane/pull/3570) by @kmendell)
- migrate to vite plus ([#3612](https://github.com/getarcaneapp/arcane/pull/3612) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.7.0...v2.8.0

## v2.7.0

### New features

- simplify build registry image references ([#3243](https://github.com/getarcaneapp/arcane/pull/3243) by @traeli)
- add gated admin password reset to interal CLI ([#3470](https://github.com/getarcaneapp/arcane/pull/3470) by @kmendell)
- per user passkey mfa / passwordless login support ([#3493](https://github.com/getarcaneapp/arcane/pull/3493) by @kmendell)
- custom payload generic webhooks and google chat notifications ([#3417](https://github.com/getarcaneapp/arcane/pull/3417) by @khanhx)
- bump docker/compose to v5.4.0, gate diverged-volume recreation behind deploy option, pull pre_start hook and image-volume images ([#3502](https://github.com/getarcaneapp/arcane/pull/3502) by @kmendell)

### Bug fixes

- synchronize structured log toggle state ([#3418](https://github.com/getarcaneapp/arcane/pull/3418) by @Kstateag)
- project log timestamps ([#3456](https://github.com/getarcaneapp/arcane/pull/3456) by @Kstateag)
- improve lifecycle permission diagnostics ([#3404](https://github.com/getarcaneapp/arcane/pull/3404) by @Kstateag)
- gate image event watcher to prevent registry rate limits ([#3467](https://github.com/getarcaneapp/arcane/pull/3467) by @kmendell)
- serialize bulk deletes and refresh image data ([#3466](https://github.com/getarcaneapp/arcane/pull/3466) by @kmendell)
- refresh image labels during self-upgrade ([#3479](https://github.com/getarcaneapp/arcane/pull/3479) by @kmendell)
- forward icon catalog setting over tunnel endpoints ([#3495](https://github.com/getarcaneapp/arcane/pull/3495) by @kmendell)
- update overridden env keys in place in effective .env instead of appending duplicates ([#3496](https://github.com/getarcaneapp/arcane/pull/3496) by @kmendell)
- bulk remove doing nothing on non-HTTPS deployments ([#3498](https://github.com/getarcaneapp/arcane/pull/3498) by @kmendell)
- stale environment bootstrap API keys accumulating and being undeletable ([#3501](https://github.com/getarcaneapp/arcane/pull/3501) by @kmendell)
- sheet panel animation restarting on hover during open ([#3503](https://github.com/getarcaneapp/arcane/pull/3503) by @kmendell)
- only grant default admin role during bootstrap or zero-admin recovery, not to any account named arcane ([#3504](https://github.com/getarcaneapp/arcane/pull/3504) by @kmendell)
- enforce configured password policy on all password creation and reset paths ([#3505](https://github.com/getarcaneapp/arcane/pull/3505) by @kmendell)
- stop leaking Arcane's own process environment into compose variable interpolation ([#3508](https://github.com/getarcaneapp/arcane/pull/3508) by @kmendell)

### CLI - Bug fixes

- allow self updating for riscv64([7fc48a3](https://github.com/getarcaneapp/arcane/commit/7fc48a33b61877e9e3f252dc197564e15fb009d9) by @kmendell)

### Dependencies

- bump the tanstack-table group across 1 directory with 2 updates ([#3435](https://github.com/getarcaneapp/arcane/pull/3435) by @dependabot[bot])
- bump svelte from 5.56.7 to 5.56.8 ([#3448](https://github.com/getarcaneapp/arcane/pull/3448) by @dependabot[bot])
- bump marked from 18.0.6 to 18.0.7 ([#3449](https://github.com/getarcaneapp/arcane/pull/3449) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.5 to 3.17.6 ([#3453](https://github.com/getarcaneapp/arcane/pull/3453) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.37 to 6.1.38 ([#3440](https://github.com/getarcaneapp/arcane/pull/3440) by @dependabot[bot])
- bump docker/login-action from 4 to 4.5.2 ([#3432](https://github.com/getarcaneapp/arcane/pull/3432) by @dependabot[bot])
- bump github.com/mattn/go-runewidth from 0.0.24 to 0.0.27 in /cli ([#3433](https://github.com/getarcaneapp/arcane/pull/3433) by @dependabot[bot])
- bump react-dom from 19.2.7 to 19.2.8 ([#3450](https://github.com/getarcaneapp/arcane/pull/3450) by @dependabot[bot])
- bump github.com/moby/moby/client from 0.5.0 to 0.5.1 in /types ([#3434](https://github.com/getarcaneapp/arcane/pull/3434) by @dependabot[bot])
- bump react-email from 6.9.0 to 6.9.1 ([#3455](https://github.com/getarcaneapp/arcane/pull/3455) by @dependabot[bot])
- bump github.com/moby/buildkit from 0.31.2 to 0.32.0 in /backend ([#3436](https://github.com/getarcaneapp/arcane/pull/3436) by @dependabot[bot])
- bump github.com/moby/moby/client from 0.5.0 to 0.5.1 in /backend ([#3438](https://github.com/getarcaneapp/arcane/pull/3438) by @dependabot[bot])
- bump react from 19.2.7 to 19.2.8 ([#3446](https://github.com/getarcaneapp/arcane/pull/3446) by @dependabot[bot])
- bump tailwind-variants from 3.2.2 to 3.3.0 ([#3451](https://github.com/getarcaneapp/arcane/pull/3451) by @dependabot[bot])
- bump @codemirror/view from 6.43.6 to 6.43.7 in the codemirror group across 1 directory ([#3437](https://github.com/getarcaneapp/arcane/pull/3437) by @dependabot[bot])
- bump github.com/docker/cli to v29.7.1+incompatible([c5d6abc](https://github.com/getarcaneapp/arcane/commit/c5d6abc7d2b1b0430676b6ca12e599e6f955d609) by @kmendell)
- bump github.com/go-git/go-git/v5 from 5.19.1 to 5.19.2 in /backend ([#3474](https://github.com/getarcaneapp/arcane/pull/3474) by @dependabot[bot])
- bump gorm.io/driver/postgres from 1.6.0 to 1.6.1 in /backend ([#3477](https://github.com/getarcaneapp/arcane/pull/3477) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.16.2 to 0.16.3 in /backend ([#3476](https://github.com/getarcaneapp/arcane/pull/3476) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3473](https://github.com/getarcaneapp/arcane/pull/3473) by @dependabot[bot])
- bump @sveltejs/kit from 3.0.0-next.11 to 3.0.0-next.13 ([#3444](https://github.com/getarcaneapp/arcane/pull/3444) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.5.0 to 2.6.0 in /cli ([#3472](https://github.com/getarcaneapp/arcane/pull/3472) by @dependabot[bot])
- bump github.com/danielgtaylor/huma/v2 from 2.39.0 to 2.39.1 in /backend ([#3475](https://github.com/getarcaneapp/arcane/pull/3475) by @dependabot[bot])
- bump github.com/compose-spec/compose-go/v2 from 2.13.0 to 2.14.0 in /backend ([#3482](https://github.com/getarcaneapp/arcane/pull/3482) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.6 to 3.17.7 ([#3484](https://github.com/getarcaneapp/arcane/pull/3484) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3483](https://github.com/getarcaneapp/arcane/pull/3483) by @dependabot[bot])
- bump google.golang.org/grpc from 1.82.1 to 1.83.0 in /backend ([#3481](https://github.com/getarcaneapp/arcane/pull/3481) by @dependabot[bot])
- bump pnpm to v11.20.0([8bfd331](https://github.com/getarcaneapp/arcane/commit/8bfd331fb12977e628fcec0cf4b90c5cb5e43d3e) by @kmendell)
- bump fast-uri to v3.1.5([eaf4eec](https://github.com/getarcaneapp/arcane/commit/eaf4eec4e4e5aedc54fe3ac1f873ce6c809cd548) by @kmendell)
- bump brace-expansion to v5.0.9([014a972](https://github.com/getarcaneapp/arcane/commit/014a9720db3c4672e1606a8696f7440034f23713) by @kmendell)
- bump postcss to v8.5.23([b9ec592](https://github.com/getarcaneapp/arcane/commit/b9ec592095a1fdfae2884edcd36b78f64c92afb3) by @kmendell)

### Other

- move to coder/websocket library as it is actively maintained ([#3431](https://github.com/getarcaneapp/arcane/pull/3431) by @kmendell)
- move automation logic to use actors ([#3458](https://github.com/getarcaneapp/arcane/pull/3458) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.6.0...v2.7.0

## v2.6.0

### New features

- raw docker CLI output for all operations + interactive watch mode ([#3376](https://github.com/getarcaneapp/arcane/pull/3376) by @kmendell)
- clickable dashboard tiles, volumes tile, and default landing page ([#3383](https://github.com/getarcaneapp/arcane/pull/3383) by @kmendell)
- add row, bulk, and Update All actions to the updates page ([#3398](https://github.com/getarcaneapp/arcane/pull/3398) by @kmendell)

### Bug fixes

- harden gRPC tunnel reliability and request lifecycle ([#3325](https://github.com/getarcaneapp/arcane/pull/3325) by @kmendell)
- prevent image update checks from getting stuck in a running state ([#3327](https://github.com/getarcaneapp/arcane/pull/3327) by @kmendell)
- preserve IPAM fields in network inspect responses ([#3335](https://github.com/getarcaneapp/arcane/pull/3335) by @kmendell)
- remove full stack trace from logging([1bed071](https://github.com/getarcaneapp/arcane/commit/1bed0714fc36f9bd0d0c170f0fcedd1bfe33e380) by @kmendell)
- correct swarm resource scoping and stack deploy conformance ([#3385](https://github.com/getarcaneapp/arcane/pull/3385) by @kmendell)
- tear down abandoned dashboard and activity streams promptly ([#3388](https://github.com/getarcaneapp/arcane/pull/3388) by @kmendell)
- skip unreadable directories instead of discarding the project file tree ([#3393](https://github.com/getarcaneapp/arcane/pull/3393) by @kmendell)
- preserve duplicate diagnostic log entries ([#3390](https://github.com/getarcaneapp/arcane/pull/3390) by @Kstateag)
- resolve relative compose paths that escape the projects mount ([#3401](https://github.com/getarcaneapp/arcane/pull/3401) by @kmendell)
- harden credential targets and browse paths ([#3403](https://github.com/getarcaneapp/arcane/pull/3403) by @kmendell)
- resolve nil dereferences and a database pool leak([c89ac52](https://github.com/getarcaneapp/arcane/commit/c89ac52288eadaea1a47354e0461644259272fc7) by @kmendell)
- handle unchecked error returns across backend and CLI([e4a5420](https://github.com/getarcaneapp/arcane/commit/e4a54203bc955afe30d4fb5bf4c1726b3544d8ad) by @kmendell)
- honor updater opt-out labels during image scans ([#3405](https://github.com/getarcaneapp/arcane/pull/3405) by @Kstateag)
- stream environment liveness over a multiplexed client stream ([#3406](https://github.com/getarcaneapp/arcane/pull/3406) by @kmendell)
- crashes, goroutine leaks, and hot-path performance in the backend ([#3425](https://github.com/getarcaneapp/arcane/pull/3425) by @kmendell)
- enforce actor privilege checks in user service ([#3426](https://github.com/getarcaneapp/arcane/pull/3426) by @kmendell)

### CLI - Bug fixes

- align commands with backend API contract ([#3400](https://github.com/getarcaneapp/arcane/pull/3400) by @kmendell)

### Dependencies

- bump actions/setup-go from 6 to 7 ([#3342](https://github.com/getarcaneapp/arcane/pull/3342) by @dependabot[bot])
- bump pnpm to v11.16.0([d0339d4](https://github.com/getarcaneapp/arcane/commit/d0339d4f22d19c0f427510e331776d9c330262b0) by @kmendell)
- bump @tanstack/svelte-query from 6.1.36 to 6.1.37 ([#3363](https://github.com/getarcaneapp/arcane/pull/3363) by @dependabot[bot])
- bump @fontsource-variable/montserrat from 5.2.8 to 5.3.0 ([#3360](https://github.com/getarcaneapp/arcane/pull/3360) by @dependabot[bot])
- bump react-email from 6.8.1 to 6.9.0 ([#3352](https://github.com/getarcaneapp/arcane/pull/3352) by @dependabot[bot])
- bump svelte from 5.56.4 to 5.56.7 ([#3351](https://github.com/getarcaneapp/arcane/pull/3351) by @dependabot[bot])
- bump github.com/docker/cli from 29.6.1+incompatible to 29.6.2+incompatible in /backend ([#3340](https://github.com/getarcaneapp/arcane/pull/3340) by @dependabot[bot])
- bump @fontsource-variable/geist-mono from 5.2.8 to 5.3.0 ([#3364](https://github.com/getarcaneapp/arcane/pull/3364) by @dependabot[bot])
- bump github.com/klauspost/compress from 1.19.0 to 1.19.1 in /backend ([#3339](https://github.com/getarcaneapp/arcane/pull/3339) by @dependabot[bot])
- bump google.golang.org/grpc from 1.82.0 to 1.82.1 in /backend ([#3337](https://github.com/getarcaneapp/arcane/pull/3337) by @dependabot[bot])
- bump github.com/moby/buildkit from 0.31.1 to 0.31.2 in /backend ([#3336](https://github.com/getarcaneapp/arcane/pull/3336) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3341](https://github.com/getarcaneapp/arcane/pull/3341) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.4 to 3.17.5 ([#3355](https://github.com/getarcaneapp/arcane/pull/3355) by @dependabot[bot])
- bump @sveltejs/kit from 3.0.0-next.8 to 3.0.0-next.11 ([#3362](https://github.com/getarcaneapp/arcane/pull/3362) by @dependabot[bot])
- bump @codemirror/lang-markdown from 6.5.0 to 6.5.1 in the codemirror group across 1 directory ([#3344](https://github.com/getarcaneapp/arcane/pull/3344) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.16.1 to 0.16.2 in /backend ([#3396](https://github.com/getarcaneapp/arcane/pull/3396) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3394](https://github.com/getarcaneapp/arcane/pull/3394) by @dependabot[bot])
- bump github.com/libtnb/sqlite from 1.2.0 to 1.2.1 in /backend ([#3395](https://github.com/getarcaneapp/arcane/pull/3395) by @dependabot[bot])
- bump github.com/pressly/goose/v3 from 3.27.2 to 3.27.3 in /backend ([#3397](https://github.com/getarcaneapp/arcane/pull/3397) by @dependabot[bot])

### Other

- consolidate internal helpers ([#3320](https://github.com/getarcaneapp/arcane/pull/3320) by @kmendell)
- standardize optional values with samber/mo ([#3322](https://github.com/getarcaneapp/arcane/pull/3322) by @kmendell)
- replace google/wire DI with uber-go/fx ([#3323](https://github.com/getarcaneapp/arcane/pull/3323) by @kmendell)
- centralize/replace manual caching with samber/hot ([#3324](https://github.com/getarcaneapp/arcane/pull/3324) by @kmendell)
- unify error handling ([#3328](https://github.com/getarcaneapp/arcane/pull/3328) by @kmendell)
- migrate from echo/v4 to echo/v5 ([#3365](https://github.com/getarcaneapp/arcane/pull/3365) by @kmendell)
- redesign environment settings page layout and tabs ([#3377](https://github.com/getarcaneapp/arcane/pull/3377) by @kmendell)
- move all appearance settings to the user profile view ([#3384](https://github.com/getarcaneapp/arcane/pull/3384) by @kmendell)
- bump go.getarcane.app/updater to v0.7.0 ([#3387](https://github.com/getarcaneapp/arcane/pull/3387) by @kmendell)
- cleanup docker info dialog([497d234](https://github.com/getarcaneapp/arcane/commit/497d2343340582df49d93c28b3a55f5a85cc2407) by @kmendell)
- redesign update view and show environment version in the tables ([#3389](https://github.com/getarcaneapp/arcane/pull/3389) by @kmendell)
- unify edge tunnel transport lifecycle and relocate proto to backend/proto ([#3416](https://github.com/getarcaneapp/arcane/pull/3416) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.5.0...v2.6.0

## v2.5.0

### New features

- unify swarm node agent deployment and easy join swarm agent/nodes ([#3279](https://github.com/getarcaneapp/arcane/pull/3279) by @kmendell)
- replace scheduled image polling with Docker event-driven update checks ([#3290](https://github.com/getarcaneapp/arcane/pull/3290) by @kmendell)
- redesigned events view to remove bulky dialog ([#3301](https://github.com/getarcaneapp/arcane/pull/3301) by @kmendell)
- redesigned templates browser and view ([#3304](https://github.com/getarcaneapp/arcane/pull/3304) by @kmendell)
- redesign global variables with environment scoping and secrets ([#3311](https://github.com/getarcaneapp/arcane/pull/3311) by @kmendell)
- rework activity center ui/ux and backend lifecycle ([#3313](https://github.com/getarcaneapp/arcane/pull/3313) by @kmendell)

### Bug fixes

- preserve tag when saving update records for tag@digest-pinned images ([#3242](https://github.com/getarcaneapp/arcane/pull/3242) by @pkoutsovasilis)
- tab routing for all pages can cuase in correct tabs to tr yand be shown ([#3249](https://github.com/getarcaneapp/arcane/pull/3249) by @kmendell)
- generate remote swarm node agent tokens on the manager([a0a77dc](https://github.com/getarcaneapp/arcane/commit/a0a77dcfaf2fc7be1a7f84109aa0b89cb8b5849f) by @kmendell)
- recover auth and reload after self-update ([#3289](https://github.com/getarcaneapp/arcane/pull/3289) by @kmendell)
- show correct host IP in service port tooltips ([#3299](https://github.com/getarcaneapp/arcane/pull/3299) by @kmendell)
- classify remote Compose build images as local only ([#3300](https://github.com/getarcaneapp/arcane/pull/3300) by @kmendell)
- move project image backfill into image watcher startup ([#3307](https://github.com/getarcaneapp/arcane/pull/3307) by @kmendell)
- restore image polling in additon to watcher bus([9690722](https://github.com/getarcaneapp/arcane/commit/96907227c2348919aa3ae7719b3722dd2e845bab) by @kmendell)
- prevent credential reuse after target URL changes ([#3317](https://github.com/getarcaneapp/arcane/pull/3317) by @kmendell)
- prevent size volume sorting from blocking navigation ([#3316](https://github.com/getarcaneapp/arcane/pull/3316) by @kmendell)

### Performance improvements

- defer optional route bundles([ac6b57b](https://github.com/getarcaneapp/arcane/commit/ac6b57b3d80c4a98dd319033f93b617e77a6f477) by @kmendell)
- limit service worker precaching to only sveltekit files([92e9e1b](https://github.com/getarcaneapp/arcane/commit/92e9e1bd0ab10758538bceab9f3c12c377e609f1) by @kmendell)
- parallelize root data loading ([#3276](https://github.com/getarcaneapp/arcane/pull/3276) by @kmendell)
- batch API key permission hydration ([#3277](https://github.com/getarcaneapp/arcane/pull/3277) by @kmendell)
- make API key usage updates request scoped ([#3278](https://github.com/getarcaneapp/arcane/pull/3278) by @kmendell)

### Dependencies

- bump go.getarcane.app/builds to v0.1.1([347c85b](https://github.com/getarcaneapp/arcane/commit/347c85bf3a816c762272f6885da0ff498bc1ca31) by @kmendell)
- bump marked from 18.0.5 to 18.0.6 ([#3275](https://github.com/getarcaneapp/arcane/pull/3275) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.3.2 to 2.4.0 in /cli ([#3253](https://github.com/getarcaneapp/arcane/pull/3253) by @dependabot[bot])
- bump github.com/wneessen/go-mail from 0.8.1-0.20260707133953-7c4d4401589c to 0.8.1 in /backend ([#3263](https://github.com/getarcaneapp/arcane/pull/3263) by @dependabot[bot])
- bump golang.org/x/net from 0.56.0 to 0.57.0 in /backend ([#3261](https://github.com/getarcaneapp/arcane/pull/3261) by @dependabot[bot])
- bump golang.org/x/mod from 0.37.0 to 0.38.0 in /backend ([#3266](https://github.com/getarcaneapp/arcane/pull/3266) by @dependabot[bot])
- bump react-email from 6.6.6 to 6.7.0 ([#3256](https://github.com/getarcaneapp/arcane/pull/3256) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 2 updates ([#3259](https://github.com/getarcaneapp/arcane/pull/3259) by @dependabot[bot])
- bump github.com/libtnb/sqlite from 1.1.2 to 1.2.0 in /backend ([#3268](https://github.com/getarcaneapp/arcane/pull/3268) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3254](https://github.com/getarcaneapp/arcane/pull/3254) by @dependabot[bot])
- bump @uiw/codemirror-themes from 4.25.10 to 4.25.11 ([#3274](https://github.com/getarcaneapp/arcane/pull/3274) by @dependabot[bot])
- bump @sveltejs/kit to 3.0.0-next.8([f75cd06](https://github.com/getarcaneapp/arcane/commit/f75cd062b6f0c0ed7fde84876814f8438d5ac985) by @kmendell)
- bump go.getarcane.app/streams to v0.2.0([78dbace](https://github.com/getarcaneapp/arcane/commit/78dbacea3d4511bf7dd62563d3109a55e1a7f77a) by @kmendell)
- bump react-email from 6.7.0 to 6.8.1 ([#3284](https://github.com/getarcaneapp/arcane/pull/3284) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3281](https://github.com/getarcaneapp/arcane/pull/3281) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3287](https://github.com/getarcaneapp/arcane/pull/3287) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.3 to 3.17.4 ([#3283](https://github.com/getarcaneapp/arcane/pull/3283) by @dependabot[bot])
- bump github.com/lmittmann/tint from 1.1.3 to 1.2.0 in /backend ([#3288](https://github.com/getarcaneapp/arcane/pull/3288) by @dependabot[bot])

### Other

- repair edge tunnel proxy benchmark([7b6b1b9](https://github.com/getarcaneapp/arcane/commit/7b6b1b9c079bf826658047e3ede8b62f64229167) by @kmendell)
- unify badge styling([bc742f7](https://github.com/getarcaneapp/arcane/commit/bc742f77df771e7535e96ed13a323208717730a3) by @kmendell)
- optimize struct field alignment([e668617](https://github.com/getarcaneapp/arcane/commit/e668617119a7cc1f5995d8b8a310c0720b421e5d) by @kmendell)
- use encoding/json/v2 for the backend api ([#3303](https://github.com/getarcaneapp/arcane/pull/3303) by @kmendell)
- cleanup fallow maintainability score ([#3306](https://github.com/getarcaneapp/arcane/pull/3306) by @kmendell)
- show update count instead of environemnt count([61fb47d](https://github.com/getarcaneapp/arcane/commit/61fb47d4ffffb418b7b5c2294449e32f3f59312f) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.4.0...v2.5.0

## v2.4.0

### New features

- restart dependent services on project-level service restart ([#3103](https://github.com/getarcaneapp/arcane/pull/3103) by @pkoutsovasilis)
- support for docker override files ([#3104](https://github.com/getarcaneapp/arcane/pull/3104) by @kmendell)
- increase max session timeout limit to 1 year ([#3222](https://github.com/getarcaneapp/arcane/pull/3222) by @OlziYT)
- localized timezone based on current locale ([#3238](https://github.com/getarcaneapp/arcane/pull/3238) by @kmendell)

### Bug fixes

- scope project update backup to changed files and lazy-load file tree ([#3158](https://github.com/getarcaneapp/arcane/pull/3158) by @kmendell)
- workspace editor showing stale file content after save ([#3188](https://github.com/getarcaneapp/arcane/pull/3188) by @kmendell)
- don't overwrite good image update records on registry rate-limit errors ([#3190](https://github.com/getarcaneapp/arcane/pull/3190) by @kmendell)
- skip SMTP auth without full credentials and add none auth mode ([#3192](https://github.com/getarcaneapp/arcane/pull/3192) by @kmendell)
- git clone failures with Azure DevOps repositories ([#3197](https://github.com/getarcaneapp/arcane/pull/3197) by @kmendell)
- fix https links on containers list ([#3191](https://github.com/getarcaneapp/arcane/pull/3191) by @ribbal)
- gitops sync failing with 'invalid hostPort: /placeholder-undefined' for compose files using variable defaults ([#3198](https://github.com/getarcaneapp/arcane/pull/3198) by @kmendell)
- allow updater to update specific resource id's ([#3206](https://github.com/getarcaneapp/arcane/pull/3206) by @kmendell)
- remove rbac from notification dispatch endpoint for agents ([#3223](https://github.com/getarcaneapp/arcane/pull/3223) by @kmendell)
- fix image polling schedule rescheduling api shape ([#3224](https://github.com/getarcaneapp/arcane/pull/3224) by @kmendell)
- overlay arcane env overrides on top of git env instead of copying ([#3226](https://github.com/getarcaneapp/arcane/pull/3226) by @kmendell)
- scope aggregate access and isolate frontend session state ([#3227](https://github.com/getarcaneapp/arcane/pull/3227) by @kmendell)
- prevent stale data across environment switches ([#3228](https://github.com/getarcaneapp/arcane/pull/3228) by @kmendell)
- prevent invalidated fetches from repopulating caches ([#3229](https://github.com/getarcaneapp/arcane/pull/3229) by @kmendell)
- wait for schedulers during shutdown ([#3230](https://github.com/getarcaneapp/arcane/pull/3230) by @kmendell)
- preserve external .env symlinks on save ([#3236](https://github.com/getarcaneapp/arcane/pull/3236) by @kmendell)
- restore tooltips and focus behavior for dashboard actions ([#3237](https://github.com/getarcaneapp/arcane/pull/3237) by @kmendell)
- aggregate hub overload warnings ([#3240](https://github.com/getarcaneapp/arcane/pull/3240) by @kmendell)

### CLI - Bug fixes

- align image update checks with API contract ([#3231](https://github.com/getarcaneapp/arcane/pull/3231) by @kmendell)

### Dependencies

- switch to github.com/libtnb/sqlite for sqlite dialect library([5f61022](https://github.com/getarcaneapp/arcane/commit/5f610225c65277a3288e43eef98a8fb74f3d0b6e) by @kmendell)
- bump docker/login-action from 4.2.0 to 4.4.0 ([#3174](https://github.com/getarcaneapp/arcane/pull/3174) by @dependabot[bot])
- bump charm.land/bubbletea/v2 from 2.0.7 to 2.0.8 in /cli ([#3173](https://github.com/getarcaneapp/arcane/pull/3173) by @dependabot[bot])
- bump marocchino/sticky-pull-request-comment from 3 to 3.0.4 ([#3175](https://github.com/getarcaneapp/arcane/pull/3175) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3176](https://github.com/getarcaneapp/arcane/pull/3176) by @dependabot[bot])
- bump react-email from 6.6.5 to 6.6.6 ([#3179](https://github.com/getarcaneapp/arcane/pull/3179) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.2 to 3.17.3 ([#3181](https://github.com/getarcaneapp/arcane/pull/3181) by @dependabot[bot])
- bump github.com/wneessen/go-mail from 0.7.3 to 0.8.0 in /backend ([#3201](https://github.com/getarcaneapp/arcane/pull/3201) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.3.1 to 2.3.2 in /cli ([#3202](https://github.com/getarcaneapp/arcane/pull/3202) by @dependabot[bot])
- bump charm.land/bubbles/v2 from 2.1.0 to 2.1.1 in /cli ([#3200](https://github.com/getarcaneapp/arcane/pull/3200) by @dependabot[bot])
- bump pnpm to v11.10.0([6777c3e](https://github.com/getarcaneapp/arcane/commit/6777c3e14f13255f3eb6843b2adf132c4eba44f2) by @kmendell)
- bump golang.org/x/sync from 0.21.0 to 0.22.0 in /backend ([#3203](https://github.com/getarcaneapp/arcane/pull/3203) by @dependabot[bot])
- bump @sveltejs/kit from 3.0.0-next.4 to 3.0.0-next.7 ([#3184](https://github.com/getarcaneapp/arcane/pull/3184) by @dependabot[bot])
- bump docker/compose to 5.3.1([ae1cee5](https://github.com/getarcaneapp/arcane/commit/ae1cee5c7896e8619aa734d6a502d011f59a40bd) by @kmendell)
- bump the aws-sdk-go-v2 group across 1 directory with 3 updates ([#3217](https://github.com/getarcaneapp/arcane/pull/3217) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3209](https://github.com/getarcaneapp/arcane/pull/3209) by @dependabot[bot])
- bump @xyflow/svelte from 1.6.1 to 1.6.2 ([#3216](https://github.com/getarcaneapp/arcane/pull/3216) by @dependabot[bot])
- bump @codemirror/view from 6.43.5 to 6.43.6 ([#3211](https://github.com/getarcaneapp/arcane/pull/3211) by @dependabot[bot])
- bump marocchino/sticky-pull-request-comment from 3.0.4 to 3.0.5 ([#3208](https://github.com/getarcaneapp/arcane/pull/3208) by @dependabot[bot])
- bump go.getarcane.app/updater to v0.5.3([e66f816](https://github.com/getarcaneapp/arcane/commit/e66f8167c7c9e660fc4a4a1321bd1200ffcf1992) by @kmendell)
- bump go to v1.26.5([bffa8ce](https://github.com/getarcaneapp/arcane/commit/bffa8ce4a9ac007dda3d0f7a034995337a8995b5) by @kmendell)

### Other

- use go.getarcane.app/docker/convert for docker run to yaml conversions ([#3165](https://github.com/getarcaneapp/arcane/pull/3165) by @kmendell)
- move crypto logic into go.getarcane.app/sys/crypto ([#3164](https://github.com/getarcaneapp/arcane/pull/3164) by @kmendell)
- extract streaming logic to go.getarcane.app/streams ([#3166](https://github.com/getarcaneapp/arcane/pull/3166) by @kmendell)
- import shadcn-svelte css and cleanup frontned css files ([#3172](https://github.com/getarcaneapp/arcane/pull/3172) by @kmendell)
- always pull latest updates for environment updater ([#3196](https://github.com/getarcaneapp/arcane/pull/3196) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.3.2...v2.4.0

## v2.3.2

### Bug fixes

- dialog now owning there own close states, cause mutiple to show at one time([d253fc5](https://github.com/getarcaneapp/arcane/commit/d253fc5d7c081ca43c1385d13da2e127d8bc9e3e) by @kmendell)
- hide phantom projects from showing in the frontend when deleted ([#3136](https://github.com/getarcaneapp/arcane/pull/3136) by @kmendell)
- keep modals and menus opaque in dark mode when Glass & Blur is off ([#3139](https://github.com/getarcaneapp/arcane/pull/3139) by @othyn)
- nested compose files discovery permission issues ([#3096](https://github.com/getarcaneapp/arcane/pull/3096) by @kmendell)
- ntfy tls regression, image update notifcation flag not be recognized ([#3143](https://github.com/getarcaneapp/arcane/pull/3143) by @kmendell)
- notification sending rework for reliability ([#3144](https://github.com/getarcaneapp/arcane/pull/3144) by @kmendell)
- use explicit context for notifications([6987b5e](https://github.com/getarcaneapp/arcane/commit/6987b5e046c3a00c54c88ee54219dc8f79d87c1e) by @kmendell)
- preserve .env overrides during git directory sync ([#3095](https://github.com/getarcaneapp/arcane/pull/3095) by @kmendell)
- use correct compose name so services match the project ([#3156](https://github.com/getarcaneapp/arcane/pull/3156) by @kmendell)
- pass registry auth to compose-initiated pulls during up ([#3162](https://github.com/getarcaneapp/arcane/pull/3162) by @kmendell)

### Documentation

- add development startup troubleshooting ([#3129](https://github.com/getarcaneapp/arcane/pull/3129) by @dashitongzhi)

### Dependencies

- bump github.com/pressly/goose/v3 from 3.27.1 to 3.27.2 in /backend ([#3153](https://github.com/getarcaneapp/arcane/pull/3153) by @dependabot[bot])
- bump github.com/klauspost/compress from 1.18.6 to 1.19.0 in /backend ([#3155](https://github.com/getarcaneapp/arcane/pull/3155) by @dependabot[bot])
- bump github.com/docker/compose/v5 from 5.2.0 to 5.3.0 in /backend ([#3154](https://github.com/getarcaneapp/arcane/pull/3154) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.2.0 to 2.3.0 in /cli ([#3150](https://github.com/getarcaneapp/arcane/pull/3150) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3151](https://github.com/getarcaneapp/arcane/pull/3151) by @dependabot[bot])
- bump google.golang.org/grpc from 1.81.1 to 1.82.0 in /backend ([#3152](https://github.com/getarcaneapp/arcane/pull/3152) by @dependabot[bot])
- bump charm.land/lipgloss/v2 from 2.0.4 to 2.0.5 in /cli ([#3149](https://github.com/getarcaneapp/arcane/pull/3149) by @dependabot[bot])
- bump go.getarcane.app/updater to v0.5.0([8b21564](https://github.com/getarcaneapp/arcane/commit/8b215643a42a13011ce214c67a9effc050971ab6) by @kmendell)

### Other

- cleanup duplicate frontend code ([#3138](https://github.com/getarcaneapp/arcane/pull/3138) by @kmendell)
- streamline project service with better reusable functions ([#3157](https://github.com/getarcaneapp/arcane/pull/3157) by @kmendell)
- move cgroup logic to go.getarcane.app/sys/cgroup ([#3159](https://github.com/getarcaneapp/arcane/pull/3159) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.3.1...v2.3.2

## v2.3.1

### Bug fixes

- discard env_file when loading projects to match compose CLI config-hash ([#3100](https://github.com/getarcaneapp/arcane/pull/3100) by @pkoutsovasilis)
- set explicit gorm LRU cache TTL to avoid constantly rising heap memory ([#3102](https://github.com/getarcaneapp/arcane/pull/3102) by @kmendell)
- only display memory usage thats non-reclaimable ([#3105](https://github.com/getarcaneapp/arcane/pull/3105) by @kmendell)

### Dependencies

- bump prettier from 3.9.0 to 3.9.3 ([#3116](https://github.com/getarcaneapp/arcane/pull/3116) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.35 to 6.1.36 ([#3115](https://github.com/getarcaneapp/arcane/pull/3115) by @dependabot[bot])
- bump golangci/golangci-lint-action from 9.2.1 to 9.3.0 ([#3106](https://github.com/getarcaneapp/arcane/pull/3106) by @dependabot[bot])
- bump the tanstack-table group across 1 directory with 2 updates ([#3126](https://github.com/getarcaneapp/arcane/pull/3126) by @dependabot[bot])
- bump github.com/compose-spec/compose-go/v2 from 2.12.1 to 2.13.0 in /backend ([#3124](https://github.com/getarcaneapp/arcane/pull/3124) by @dependabot[bot])
- bump github.com/compose-spec/compose-go/v2 from 2.12.1 to 2.13.0 in /types ([#3107](https://github.com/getarcaneapp/arcane/pull/3107) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.26.5 to 4.26.6 in /backend ([#3123](https://github.com/getarcaneapp/arcane/pull/3123) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.1.0 to 2.2.0 in /cli ([#3108](https://github.com/getarcaneapp/arcane/pull/3108) by @dependabot[bot])
- bump the aws-sdk-go-v2 group in /backend with 3 updates ([#3130](https://github.com/getarcaneapp/arcane/pull/3130) by @dependabot[bot])
- bump pnpm to v11.9.0([2a976b6](https://github.com/getarcaneapp/arcane/commit/2a976b6c74b9ab81e299fa5751aa0a5876cc2a27) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.3.0...v2.3.1

## v2.3.0

### New features

- add appearance toggles for blur and interface animations ([#3091](https://github.com/getarcaneapp/arcane/pull/3091) by @othyn)

### Bug fixes

- edge tunnel go routine leak ([#3073](https://github.com/getarcaneapp/arcane/pull/3073) by @kmendell)
- users with env only scopes unable to access the UI ([#3081](https://github.com/getarcaneapp/arcane/pull/3081) by @kmendell)
- use correct disabletlsverification parameter for ntfy ([#3084](https://github.com/getarcaneapp/arcane/pull/3084) by @kmendell)
- dont create trivy cache in server/client mode ([#3087](https://github.com/getarcaneapp/arcane/pull/3087) by @kmendell)
- stop phantom and duplicate projects from broken syncs ([#3088](https://github.com/getarcaneapp/arcane/pull/3088) by @kmendell)
- image polling notifications context being canceled early or not registered at all ([#3089](https://github.com/getarcaneapp/arcane/pull/3089) by @kmendell)

### Dependencies

- bump svelte from 5.56.3 to 5.56.4 ([#3067](https://github.com/getarcaneapp/arcane/pull/3067) by @dependabot[bot])
- align some backend dependencies to avoid tranisent imports ([#3068](https://github.com/getarcaneapp/arcane/pull/3068) by @kmendell)
- bump github.com/google/go-containerregistry from 0.21.6 to 0.21.7 in /backend ([#3044](https://github.com/getarcaneapp/arcane/pull/3044) by @dependabot[bot])
- bump gorm.io/gorm from 1.31.1 to 1.31.2 in /backend ([#3046](https://github.com/getarcaneapp/arcane/pull/3046) by @dependabot[bot])
- bump prettier from 3.8.4 to 3.8.5 ([#3064](https://github.com/getarcaneapp/arcane/pull/3064) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.1 to 3.17.2 ([#3047](https://github.com/getarcaneapp/arcane/pull/3047) by @dependabot[bot])
- bump @xyflow/svelte from 1.6.0 to 1.6.1 ([#3066](https://github.com/getarcaneapp/arcane/pull/3066) by @dependabot[bot])
- bump react-email from 6.6.3 to 6.6.5 ([#3059](https://github.com/getarcaneapp/arcane/pull/3059) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.34 to 6.1.35 ([#3049](https://github.com/getarcaneapp/arcane/pull/3049) by @dependabot[bot])
- bump actions/cache from 5.0.5 to 6.1.0 ([#3071](https://github.com/getarcaneapp/arcane/pull/3071) by @dependabot[bot])
- bump go.yaml.in/yaml/v4 from 4.0.0-rc.4 to 4.0.0-rc.6 in /backend ([#3070](https://github.com/getarcaneapp/arcane/pull/3070) by @dependabot[bot])
- bump @tanstack/svelte-table from 9.0.0-beta.17 to 9.0.0-beta.21 in the tanstack-svelte group across 1 directory ([#3072](https://github.com/getarcaneapp/arcane/pull/3072) by @dependabot[bot])

### Other

- use atomic file writes and atomic bools for tunnel connections ([#3097](https://github.com/getarcaneapp/arcane/pull/3097) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.2.0...v2.3.0

## v2.2.0

### New features

- system mode for light/dark mode ([#2994](https://github.com/getarcaneapp/arcane/pull/2994) by @kmendell)
- allow use of remote trivy server, and only show fixable cves ([#2999](https://github.com/getarcaneapp/arcane/pull/2999) by @kmendell)
- preserve managed volumes on project rename ([#2919](https://github.com/getarcaneapp/arcane/pull/2919) by @NeurekaSoftware)
- show attestations panel for images when supported ([#3036](https://github.com/getarcaneapp/arcane/pull/3036) by @kmendell)
- add missing kill/pause container actions ([#3037](https://github.com/getarcaneapp/arcane/pull/3037) by @kmendell)
- add image history, tagging, registry search and local comitting ([#3039](https://github.com/getarcaneapp/arcane/pull/3039) by @kmendell)
- allow custom profile pictures ([#3023](https://github.com/getarcaneapp/arcane/pull/3023) by @OlziYT)
- add pre-deploy hook for GitOps project syncs ([#3022](https://github.com/getarcaneapp/arcane/pull/3022) by @peitschie)

### Bug fixes

- add missing decyrption fucntions for notification providers ([#2992](https://github.com/getarcaneapp/arcane/pull/2992) by @kmendell)
- dashboard prune counts may be inconsistient ([#2998](https://github.com/getarcaneapp/arcane/pull/2998) by @kmendell)
- prevent logout and skipped environments during update all ([#3000](https://github.com/getarcaneapp/arcane/pull/3000) by @kmendell)
- environment update context deadline, and out of bounds text in dialog ([#3005](https://github.com/getarcaneapp/arcane/pull/3005) by @kmendell)
- tolerate unreadable files when backing up project on save ([#3007](https://github.com/getarcaneapp/arcane/pull/3007) by @kmendell)
- grpc fallback to websocket ([#3008](https://github.com/getarcaneapp/arcane/pull/3008) by @kmendell)
- cleanup z-axis frontend overlap issues ([#3020](https://github.com/getarcaneapp/arcane/pull/3020) by @kmendell)
- scope environment access tokens to their environment ([#3030](https://github.com/getarcaneapp/arcane/pull/3030) by @kmendell)
- swarm node agents never move out of pending ([#2993](https://github.com/getarcaneapp/arcane/pull/2993) by @kmendell)
- fix broken git sync bindings to recover properly ([#3032](https://github.com/getarcaneapp/arcane/pull/3032) by @kmendell)
- immediately display initial snapshot on mount ([#3024](https://github.com/getarcaneapp/arcane/pull/3024) by @OlziYT)
- abnormal flicker when closing sheets or dialogs([25c2de7](https://github.com/getarcaneapp/arcane/commit/25c2de7d2ed5e3d0f4c6e7836ded96cb78194d63) by @kmendell)
- complete frontend i18n coverage ([#3029](https://github.com/getarcaneapp/arcane/pull/3029) by @OlziYT)
- repetitive database calls for envID ([#3042](https://github.com/getarcaneapp/arcane/pull/3042) by @kmendell)

### Dependencies

- bump dompurify to 3.4.11([f5885f9](https://github.com/getarcaneapp/arcane/commit/f5885f9e65064ab53f34c89f512fa13f51c15549) by @kmendell)
- bump ts-deepmerge to 8.0.0([f1c231c](https://github.com/getarcaneapp/arcane/commit/f1c231ca1260226ce62aef5e0f55b9a314aa024d) by @kmendell)
- bump joi to 17.13.4([7316e54](https://github.com/getarcaneapp/arcane/commit/7316e54c13df7f16247b32f2fc5e2c7679721dfe) by @kmendell)
- bump tanstack-table to 9.0.0-b17([7182791](https://github.com/getarcaneapp/arcane/commit/71827915be8075ab7f8f7ee69f038106d6c15224) by @kmendell)
- bump github.com/containerd/containerd/v2 from 2.3.1 to 2.3.2 in /backend in the go_modules group across 1 directory ([#3004](https://github.com/getarcaneapp/arcane/pull/3004) by @dependabot[bot])
- switch hashicorp/uuid to google/uuid([b99849c](https://github.com/getarcaneapp/arcane/commit/b99849ca4fc6e20bb3d309be727a4573a28ec2dc) by @kmendell)
- bump typescript to v7.0.1-rc ([#3006](https://github.com/getarcaneapp/arcane/pull/3006) by @kmendell)
- bump github.com/docker/cli from 29.5.3+incompatible to 29.6.0+incompatible in /backend ([#3016](https://github.com/getarcaneapp/arcane/pull/3016) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.0.3 to 2.1.0 in /cli ([#3015](https://github.com/getarcaneapp/arcane/pull/3015) by @dependabot[bot])
- compose 5.2.0, buildkit 0.31.0, moby/api 1.55.0, moby/client 0.5.0 ([#3019](https://github.com/getarcaneapp/arcane/pull/3019) by @kmendell)
- bump github.com/coreos/go-oidc/v3 from 3.18.0 to 3.19.0 in /backend ([#3017](https://github.com/getarcaneapp/arcane/pull/3017) by @dependabot[bot])
- bump actions/checkout from 6.0.3 to 7.0.0 ([#3028](https://github.com/getarcaneapp/arcane/pull/3028) by @dependabot[bot])
- bump actions/cache from 5 to 5.0.5 ([#3027](https://github.com/getarcaneapp/arcane/pull/3027) by @dependabot[bot])
- bump github.com/docker/cli to v29.6.1+incompatible([27d43c1](https://github.com/getarcaneapp/arcane/commit/27d43c19f1790667f20f4e81afde04ae3e0b23f0) by @kmendell)
- bump go.getarcane.app/updater to v0.4.0([4b2b44d](https://github.com/getarcaneapp/arcane/commit/4b2b44db803ead834eb7a7ceb8a828d4bfd205d0) by @kmendell)

### Other

- cleanup environments pages ([#3001](https://github.com/getarcaneapp/arcane/pull/3001) by @kmendell)
- extract build logic into go module go.getarcane.app/builds ([#3040](https://github.com/getarcaneapp/arcane/pull/3040) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.1.0...v2.2.0

## v2.1.0

### New features

- add project file tree management ([#2893](https://github.com/getarcaneapp/arcane/pull/2893) by @NeurekaSoftware)
- upgrade all environments button ([#2941](https://github.com/getarcaneapp/arcane/pull/2941) by @kmendell)
- add support for riscv64 ([#2949](https://github.com/getarcaneapp/arcane/pull/2949) by @kmendell)

### CLI - New features

- add registries create command ([#2874](https://github.com/getarcaneapp/arcane/pull/2874) by @manawenuz)

### Bug fixes

- fix tables rows not flex redering to use the full table width ([#2928](https://github.com/getarcaneapp/arcane/pull/2928) by @kmendell)
- add missing healthcheck cli command ([#2929](https://github.com/getarcaneapp/arcane/pull/2929) by @kmendell)
- allow setting the data directroy for non docker installs ([#2931](https://github.com/getarcaneapp/arcane/pull/2931) by @kmendell)
- fix dind path mappings for projects and swarm ([#2939](https://github.com/getarcaneapp/arcane/pull/2939) by @kmendell)
- projects disapearing after fs sync ([#2940](https://github.com/getarcaneapp/arcane/pull/2940) by @kmendell)
- compose edits lost when view is resized ([#2946](https://github.com/getarcaneapp/arcane/pull/2946) by @kmendell)
- activity status only showing on first browser tab ([#2951](https://github.com/getarcaneapp/arcane/pull/2951) by @kmendell)
- properly contstrain rbac endpoints ([#2950](https://github.com/getarcaneapp/arcane/pull/2950) by @kmendell)
- send notifications on a context detached from the completed activity ([#2980](https://github.com/getarcaneapp/arcane/pull/2980) by @kmendell)

### CLI - Bug fixes

- fix completion command from being duplicated([df721a1](https://github.com/getarcaneapp/arcane/commit/df721a1efab7d555ee8e64a6f750cdac0bedf69e) by @kmendell)

### Dependencies

- bump @codemirror/merge from 6.12.1 to 6.12.2 ([#2975](https://github.com/getarcaneapp/arcane/pull/2975) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types/v2 from 2.0.1 to 2.0.3 in /cli ([#2952](https://github.com/getarcaneapp/arcane/pull/2952) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.24 to 1.32.25 in /backend ([#2963](https://github.com/getarcaneapp/arcane/pull/2963) by @dependabot[bot])
- bump prettier from 3.8.3 to 3.8.4 ([#2971](https://github.com/getarcaneapp/arcane/pull/2971) by @dependabot[bot])
- bump golang.org/x/net from 0.55.0 to 0.56.0 in /backend ([#2959](https://github.com/getarcaneapp/arcane/pull/2959) by @dependabot[bot])
- bump prettier-plugin-svelte from 4.1.0 to 4.1.1 ([#2969](https://github.com/getarcaneapp/arcane/pull/2969) by @dependabot[bot])
- bump react-email from 6.5.0 to 6.6.0 ([#2960](https://github.com/getarcaneapp/arcane/pull/2960) by @dependabot[bot])
- bump charm.land/lipgloss/v2 from 2.0.3 to 2.0.4 in /cli ([#2954](https://github.com/getarcaneapp/arcane/pull/2954) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.16.0 to 0.16.1 in /backend ([#2965](https://github.com/getarcaneapp/arcane/pull/2965) by @dependabot[bot])
- bump github.com/labstack/echo/v4 from 4.15.2 to 4.15.4 in /backend ([#2966](https://github.com/getarcaneapp/arcane/pull/2966) by @dependabot[bot])
- bump @sveltejs/kit from 3.0.0-next.2 to 3.0.0-next.4 ([#2967](https://github.com/getarcaneapp/arcane/pull/2967) by @dependabot[bot])
- bump @tanstack/virtual-core from 3.17.0 to 3.17.1 ([#2972](https://github.com/getarcaneapp/arcane/pull/2972) by @dependabot[bot])
- bump tanstack/table to beta 12([37ac71f](https://github.com/getarcaneapp/arcane/commit/37ac71f25229754b6fffa1f52f10a1eafc3093ad) by @kmendell)
- bump react-email from 6.6.0 to 6.6.3 ([#2983](https://github.com/getarcaneapp/arcane/pull/2983) by @dependabot[bot])
- bump actions/checkout from 6 to 6.0.3 ([#2981](https://github.com/getarcaneapp/arcane/pull/2981) by @dependabot[bot])
- bump pnpm to v11.8.0([fdb7ec3](https://github.com/getarcaneapp/arcane/commit/fdb7ec3f083873ba39273d3a5d950e9b0399e0ad) by @kmendell)

### Other

- upload apk artfacts to alpine nexus repo([c31d9b9](https://github.com/getarcaneapp/arcane/commit/c31d9b9e8ef91748003fd4dc27fa114e487f31a8) by @kmendell)
- consolidate duplicated logic in project and notification services ([#2934](https://github.com/getarcaneapp/arcane/pull/2934) by @kmendell)
- redesign update all environments view ([#2943](https://github.com/getarcaneapp/arcane/pull/2943) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.0.3...v2.1.0

## v2.0.3

### Bug fixes

- self updater not restarting container properly ([#2897](https://github.com/getarcaneapp/arcane/pull/2897) by @kmendell)
- dashboard env counts not displaying in a timley manner ([#2901](https://github.com/getarcaneapp/arcane/pull/2901) by @kmendell)
- user based api keys are capped at users permissions check ([#2918](https://github.com/getarcaneapp/arcane/pull/2918) by @kmendell)
- serve webhooks from the manager and close edge command allowlist gaps ([#2922](https://github.com/getarcaneapp/arcane/pull/2922) by @kmendell)
- compose updater not correctly falling back to standalone container update ([#2923](https://github.com/getarcaneapp/arcane/pull/2923) by @kmendell)
- dont check image updates on locally built images ([#2924](https://github.com/getarcaneapp/arcane/pull/2924) by @kmendell)

### Dependencies

- bump github.com/nicholas-fedor/shoutrrr from 0.15.1 to 0.16.0 in /backend ([#2867](https://github.com/getarcaneapp/arcane/pull/2867) by @dependabot[bot])
- bump tanstack table to v9.b7([67e00af](https://github.com/getarcaneapp/arcane/commit/67e00af1cb49faaa9ba8c3fdf4501a291b125c32) by @kmendell)
- bump svelte from 5.56.2 to 5.56.3 ([#2913](https://github.com/getarcaneapp/arcane/pull/2913) by @dependabot[bot])
- bump golang.org/x/sync from 0.20.0 to 0.21.0 in /backend ([#2915](https://github.com/getarcaneapp/arcane/pull/2915) by @dependabot[bot])
- bump golang.org/x/mod from 0.36.0 to 0.37.0 in /backend ([#2907](https://github.com/getarcaneapp/arcane/pull/2907) by @dependabot[bot])
- bump golang.org/x/text from 0.37.0 to 0.38.0 in /backend ([#2905](https://github.com/getarcaneapp/arcane/pull/2905) by @dependabot[bot])
- bump golang.org/x/crypto from 0.52.0 to 0.53.0 in /backend ([#2906](https://github.com/getarcaneapp/arcane/pull/2906) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/credentials from 1.19.22 to 1.19.23 in /backend ([#2916](https://github.com/getarcaneapp/arcane/pull/2916) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.23 to 1.32.24 in /backend ([#2914](https://github.com/getarcaneapp/arcane/pull/2914) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.58.3 to 1.58.4 in /backend ([#2912](https://github.com/getarcaneapp/arcane/pull/2912) by @dependabot[bot])
- bump @sveltejs/kit from 3.0.0-next.1 to 3.0.0-next.2 ([#2909](https://github.com/getarcaneapp/arcane/pull/2909) by @dependabot[bot])
- bump pnpm to v11.6.0([3eec6c7](https://github.com/getarcaneapp/arcane/commit/3eec6c7cde83d3af455c55058bee60e426119a1b) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.0.2...v2.0.3

## v2.0.2

### Bug fixes

- update dockerfiles to use correct linker path for version details([725c003](https://github.com/getarcaneapp/arcane/commit/725c0034680aa366dbc8a5e02e827d1057f34ffb) by @kmendell)
- newly synced git content does not show without a refresh ([#2870](https://github.com/getarcaneapp/arcane/pull/2870) by @kmendell)
- incorrect height on dashboard cards on smaller screens ([#2878](https://github.com/getarcaneapp/arcane/pull/2878) by @kmendell)
- add missing swarm-identity endpoint in edge tunnel ([#2886](https://github.com/getarcaneapp/arcane/pull/2886) by @kmendell)
- activities stream using main context causing app to hang at certain places ([#2887](https://github.com/getarcaneapp/arcane/pull/2887) by @kmendell)
- x-arcane.icon-light/icon-dark overwriting service-level icons ([#2888](https://github.com/getarcaneapp/arcane/pull/2888) by @kmendell)
- bind mounts fail to update after git syncs ([#2891](https://github.com/getarcaneapp/arcane/pull/2891) by @kmendell)
- normalize git repo url, and allow changing of repo url ([#2892](https://github.com/getarcaneapp/arcane/pull/2892) by @kmendell)

### Performance improvements

- group-aware container pagination and table layout fixes ([#2890](https://github.com/getarcaneapp/arcane/pull/2890) by @kmendell)

### Dependencies

- bump github.com/shirou/gopsutil/v4 from 4.26.4 to 4.26.5 in /backend ([#2866](https://github.com/getarcaneapp/arcane/pull/2866) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/credentials from 1.19.17 to 1.19.22 in /backend ([#2859](https://github.com/getarcaneapp/arcane/pull/2859) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.57.2 to 1.58.3 in /backend ([#2855](https://github.com/getarcaneapp/arcane/pull/2855) by @dependabot[bot])
- bump svelte from 5.56.1 to 5.56.2 ([#2862](https://github.com/getarcaneapp/arcane/pull/2862) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.18 to 1.32.23 in /backend ([#2864](https://github.com/getarcaneapp/arcane/pull/2864) by @dependabot[bot])
- bump github.com/docker/cli from 29.5.2+incompatible to 29.5.3+incompatible in /backend ([#2865](https://github.com/getarcaneapp/arcane/pull/2865) by @dependabot[bot])
- bump charm.land/bubbletea/v2 from 2.0.6 to 2.0.7 in /cli ([#2869](https://github.com/getarcaneapp/arcane/pull/2869) by @dependabot[bot])
- bump github.com/mattn/go-runewidth from 0.0.23 to 0.0.24 in /cli ([#2868](https://github.com/getarcaneapp/arcane/pull/2868) by @dependabot[bot])
- bump marked from 18.0.4 to 18.0.5 ([#2858](https://github.com/getarcaneapp/arcane/pull/2858) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.33 to 6.1.34 ([#2861](https://github.com/getarcaneapp/arcane/pull/2861) by @dependabot[bot])
- bump @codemirror/autocomplete from 6.20.2 to 6.20.3 ([#2852](https://github.com/getarcaneapp/arcane/pull/2852) by @dependabot[bot])

### Other

- reduce handler duplication and cleanup ([#2889](https://github.com/getarcaneapp/arcane/pull/2889) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.0.1...v2.0.2

## v2.0.1

### Bug fixes

- update gomodule imports to /v2([6cb4913](https://github.com/getarcaneapp/arcane/commit/6cb491328f928532213d8efb846e96714dfd4f23) by @kmendell)
- decrypting of notification tokens failing ([#2850](https://github.com/getarcaneapp/arcane/pull/2850) by @kmendell)

### Dependencies

- bump updater module to new module name([50c0847](https://github.com/getarcaneapp/arcane/commit/50c084717deeb78179857e52768994d87a3690ac) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v2.0.0...v2.0.1

## v2.0.0

### New features

- use DHI images for base docker image ([b73eb4c](https://github.com/getarcaneapp/arcane/commit/b73eb4c5877aa322352b7968b9ad81bf2234525b) by @wrycu)
- full rbac permissions ([1500646](https://github.com/getarcaneapp/arcane/commit/1500646aa91fd13fe9604f713335cb72d42b0487) by @kmendell)
- full background activity tasks ([3d2c9ef](https://github.com/getarcaneapp/arcane/commit/3d2c9efed76ccce0473a9da347080c5bd9b422d1) by @kmendell)
- new account page and small ui tweaks and fixes ([526e6d6](https://github.com/getarcaneapp/arcane/commit/526e6d6982a5826900f26ce4f9cd696532ceb65b) by @kmendell)
- better universal dashboard ui tweaks ([986333b](https://github.com/getarcaneapp/arcane/commit/986333b4f59b80906f787ef5daae625546660d3e) by @kmendell)
- support for federated credentials for workflow automation ([818d306](https://github.com/getarcaneapp/arcane/commit/818d30682388abf13c786ed11028f7738e37f2aa) by @kmendell)
- icon catalog and passthrough ([72c6f23](https://github.com/getarcaneapp/arcane/commit/72c6f23e143c7d4bc80214e4d5f151bca9953f94) by @kmendell)
- customizable font size per user ([#2848](https://github.com/getarcaneapp/arcane/pull/2848) by @kmendell)

### Bug fixes

- decouple context for activities ([2afd24a](https://github.com/getarcaneapp/arcane/commit/2afd24a787e7c543b48e0b2d74b6d2cd55e8fce4) by @kmendell)
- add the ability to cancel ongoing activities ([fb11a53](https://github.com/getarcaneapp/arcane/commit/fb11a53fd24a67af179fcd985f6a125574b573b3) by @kmendell)
- show all environment activities ([0a6be65](https://github.com/getarcaneapp/arcane/commit/0a6be65d72c4d77dab1cb1f8d9faddaf3f52b5bf) by @kmendell)
- trivy scans not using arcane registries credentials ([5d29ce3](https://github.com/getarcaneapp/arcane/commit/5d29ce30ffc1ce2e36a83f3eee13da3ffcb2b68a) by @kmendell)
- make updater service skip swarm containers and make checks more robust ([ef0cec6](https://github.com/getarcaneapp/arcane/commit/ef0cec6a12aa4b170276991b479bd716a7a08a19) by @kmendell)
- incorrect paths for activity syncing([9d06074](https://github.com/getarcaneapp/arcane/commit/9d0607443271566381efaf461dbb02273310a2b4) by @kmendell)
- add global csrf middleware ([c922327](https://github.com/getarcaneapp/arcane/commit/c922327c21f8faf1c794d5d94bbc05e7448be8b8) by @kmendell)
- better rbac frontend UX for selecting permissions ([23e24b6](https://github.com/getarcaneapp/arcane/commit/23e24b6829c35110b199ed718fa172171d1066b5) by @kmendell)
- project auto update not updating container properly ([a6a106a](https://github.com/getarcaneapp/arcane/commit/a6a106a6ff97c663a2a414c0258749dbc39ffe13) by @kmendell)
- diagnostic logs not formatted correctly([eed265c](https://github.com/getarcaneapp/arcane/commit/eed265c4a290c86f0b19ec39da782fc073f8f5f8) by @kmendell)
- image update checks timeout for no reason ([45e229c](https://github.com/getarcaneapp/arcane/commit/45e229c94f051b1ef0ebd1d600dbea9921f840e8) by @kmendell)
- fix project update order and authentication ([793ae89](https://github.com/getarcaneapp/arcane/commit/793ae890216e54822f4df0ea43512b99186ff193) by @kmendell)
- events create rbac role removed cause its pointless ([864a581](https://github.com/getarcaneapp/arcane/commit/864a58103b30b5957d77f68b452ced67da400932) by @kmendell)
- validate claim value and role ID in OIDC mapping functions ([fa0c147](https://github.com/getarcaneapp/arcane/commit/fa0c147eba4b193a68688aa9e5d5329e0727e4d0) by @kmendell)
- annotate jwt placeholder secret([bfec449](https://github.com/getarcaneapp/arcane/commit/bfec449baf0189c2eb1486bb18651bef46b0b09e) by @kmendell)
- prune long running stuck jobs ([9dbf241](https://github.com/getarcaneapp/arcane/commit/9dbf241466e437536d59f29b1c14aa2aa17b27ce) by @kmendell)
- project sync depth not respected during FS sync ([09737ce](https://github.com/getarcaneapp/arcane/commit/09737ceaf5a56b693480f2cb9a7a6d05b637bd7b) by @kmendell)
- skip checking for updates on pinned digests ([760a88d](https://github.com/getarcaneapp/arcane/commit/760a88de68139cfc6368a3a4f4fab7a4b7e9b683) by @kmendell)

### Dependencies

- use node version 26.x.x([7b0c9c0](https://github.com/getarcaneapp/arcane/commit/7b0c9c06f52e0ba19529eaae982170eef0ce0e83) by @kmendell)
- bump pnpm to v11.5.2([d236ee9](https://github.com/getarcaneapp/arcane/commit/d236ee9e394420de76ce59e540fe2632511bab28) by @kmendell)
- upgrade to sveltekit v3 ([2709b6b](https://github.com/getarcaneapp/arcane/commit/2709b6b999f29b633bf615bb09f4fe11573a6194) by @kmendell)
- upgrade to tanstack-table v9 ([d81c19e](https://github.com/getarcaneapp/arcane/commit/d81c19e67df1f67844f7466d0a4bfd5be5a01466) by @kmendell)

### Other

- remove deprecated services and logic ([576865d](https://github.com/getarcaneapp/arcane/commit/576865d1472e02a40eeb5ef900237ecf0eef3ed0) by @kmendell)
- consolidate frontend types and utils([0d579fa](https://github.com/getarcaneapp/arcane/commit/0d579faebcf26415fd92813c2338289e6d7489f0) by @kmendell)
- use distroless images over DHI to support all platforms([86b7f60](https://github.com/getarcaneapp/arcane/commit/86b7f60f63ae7b986c0c2201110901626eb0cefd) by @kmendell)
- updated tab bar design([f621fe4](https://github.com/getarcaneapp/arcane/commit/f621fe4fd3a0e3832e6bb2a9a190e6a68f2d2f36) by @kmendell)
- consolidate frontend logic / components ([538465a](https://github.com/getarcaneapp/arcane/commit/538465a2ce5162e9421cf92026d88a367a925bc2) by @kmendell)
- modernize and refactor deduped logic ([22e7336](https://github.com/getarcaneapp/arcane/commit/22e733617aaeb40bc9cd968fa8c66b3e7df13037) by @kmendell)
- modernize backend code ([6e89cff](https://github.com/getarcaneapp/arcane/commit/6e89cffce4d5517eb20a4545770c9d5346681d08) by @kmendell)
- add new go linters and refactor functions ([93eefa2](https://github.com/getarcaneapp/arcane/commit/93eefa233fc5eec35020e3d4fbba2bcd21f50592) by @kmendell)
- generate services and jobs from google/wire ([aa5f767](https://github.com/getarcaneapp/arcane/commit/aa5f76744633840cb2e20e78a46bd3c830e9110d) by @kmendell)
- better RBAC layout filters and catalog ([da70b3f](https://github.com/getarcaneapp/arcane/commit/da70b3f140c0da048a9e1f680e46823c96f1defd) by @kmendell)
- use getarcaneapp/updater module ([35a0f2b](https://github.com/getarcaneapp/arcane/commit/35a0f2bf7d4c4799a11bf6decce1dc38a939e830) by @kmendell)
- register each gitsync job individually ([f1e9f44](https://github.com/getarcaneapp/arcane/commit/f1e9f44fe79a284ffbc20a782433f2f81e0037fc) by @kmendell)
- enhance updater functionality with restart status and options handling ([c8dd0ce](https://github.com/getarcaneapp/arcane/commit/c8dd0ceaf65773f94db646d626f454e662b4abdd) by @kmendell)
- migrate from golang-migrate to goose for database ([3cdc8a4](https://github.com/getarcaneapp/arcane/commit/3cdc8a4181ab98370735252b5ad872fe7a9a214c) by @kmendell)
- cleanup duplicated frontend code ([2b68577](https://github.com/getarcaneapp/arcane/commit/2b6857757ec4f57ee6fccec702b5488a0e4d9537) by @kmendell)
- update email template design([#2841](https://github.com/getarcaneapp/arcane/pull/2841) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.20.0...v2.0.0

## v1.20.0

### New features

- add removeOrphans option to project deploy/redeploy ([#2785](https://github.com/getarcaneapp/arcane/pull/2785) by @khanhx)
- prune idle volume browser helper containers ([#2767](https://github.com/getarcaneapp/arcane/pull/2767) by @Zgrill2)

### Bug fixes

- slog-go nil pointer dereference ([#2781](https://github.com/getarcaneapp/arcane/pull/2781) by @lohrbini)
- dashboard card buttons paddings overlaps([c1a0bda](https://github.com/getarcaneapp/arcane/commit/c1a0bda6735a6c50ae989f7e4643ffb09b2edb75) by @kmendell)
- disable schema display on text selection([058f062](https://github.com/getarcaneapp/arcane/commit/058f062c17329eb43f1968717eff73e715459b79) by @kmendell)
- clear / check for default jwt secret([ae914bd](https://github.com/getarcaneapp/arcane/commit/ae914bdced852b4c5446a15c1dfbcbd5d6dd50e8) by @kmendell)

### Dependencies

- bump date-fns from 4.2.1 to 4.3.0 ([#2745](https://github.com/getarcaneapp/arcane/pull/2745) by @dependabot[bot])
- bump @sveltejs/kit from 2.60.1 to 2.61.1 ([#2748](https://github.com/getarcaneapp/arcane/pull/2748) by @dependabot[bot])
- bump docker/login-action from 4.1.0 to 4.2.0 ([#2739](https://github.com/getarcaneapp/arcane/pull/2739) by @dependabot[bot])
- bump eps1lon/actions-label-merge-conflict from 3 to 3.0.3 ([#2743](https://github.com/getarcaneapp/arcane/pull/2743) by @dependabot[bot])
- bump depot/build-push-action from 1.17.0 to 1.18.0 ([#2738](https://github.com/getarcaneapp/arcane/pull/2738) by @dependabot[bot])
- bump golangci/golangci-lint-action from 9.2.0 to 9.2.1 ([#2740](https://github.com/getarcaneapp/arcane/pull/2740) by @dependabot[bot])
- bump github/codeql-action from 4.35.5 to 4.36.0 ([#2741](https://github.com/getarcaneapp/arcane/pull/2741) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.15.0 to 0.15.1 ([#2747](https://github.com/getarcaneapp/arcane/pull/2747) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.30 to 6.1.33 ([#2744](https://github.com/getarcaneapp/arcane/pull/2744) by @dependabot[bot])
- bump react-email from 6.2.0 to 6.3.3 ([#2749](https://github.com/getarcaneapp/arcane/pull/2749) by @dependabot[bot])
- bump react and @types/react ([#2821](https://github.com/getarcaneapp/arcane/pull/2821) by @dependabot[bot])
- bump svelte from 5.55.9 to 5.56.1 ([#2798](https://github.com/getarcaneapp/arcane/pull/2798) by @dependabot[bot])
- bump react-email from 6.3.3 to 6.5.0 ([#2806](https://github.com/getarcaneapp/arcane/pull/2806) by @dependabot[bot])
- bump prettier-plugin-svelte from 4.0.1 to 4.1.0 ([#2811](https://github.com/getarcaneapp/arcane/pull/2811) by @dependabot[bot])
- bump react-dom from 19.2.6 to 19.2.7 ([#2799](https://github.com/getarcaneapp/arcane/pull/2799) by @dependabot[bot])
- bump @xyflow/svelte from 1.5.2 to 1.6.0 ([#2809](https://github.com/getarcaneapp/arcane/pull/2809) by @dependabot[bot])
- bump eps1lon/actions-label-merge-conflict from 3.0.3 to 3.1.0 ([#2801](https://github.com/getarcaneapp/arcane/pull/2801) by @dependabot[bot])
- bump date-fns from 4.3.0 to 4.4.0 ([#2810](https://github.com/getarcaneapp/arcane/pull/2810) by @dependabot[bot])
- bump github/codeql-action from 4.36.0 to 4.36.1 ([#2800](https://github.com/getarcaneapp/arcane/pull/2800) by @dependabot[bot])
- bump to go 1.26.4([31efe1a](https://github.com/getarcaneapp/arcane/commit/31efe1a6e707b526af966faf5d60f2a4e72cf75a) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.19.5...v1.20.0

## v1.19.5

### Bug fixes

- improve environment proxy error handling ([#2649](https://github.com/getarcaneapp/arcane/pull/2649) by @kmendell)
- align local BuildKit load/push exporter ([#2650](https://github.com/getarcaneapp/arcane/pull/2650) by @kmendell)
- PUID and PGID being set on project subfolder on every startup ([#2656](https://github.com/getarcaneapp/arcane/pull/2656) by @kmendell)
- system upgrade doesnt support non unix socket docker hosts ([#2651](https://github.com/getarcaneapp/arcane/pull/2651) by @kmendell)
- resizing window discards edits in compose editors ([#2719](https://github.com/getarcaneapp/arcane/pull/2719) by @kmendell)
- only validate project name if it has changed ([#2720](https://github.com/getarcaneapp/arcane/pull/2720) by @kmendell)
- make Arcane reverse-proxy aware to resolve connection issues ([#2717](https://github.com/getarcaneapp/arcane/pull/2717) by @kmendell)
- tolerate undefined typed env vars in GitOps sync ([#2721](https://github.com/getarcaneapp/arcane/pull/2721) by @kmendell)
- show all container ip's in list view ([#2726](https://github.com/getarcaneapp/arcane/pull/2726) by @kmendell)

### Dependencies

- bump pnpm to v11.1.3([fb8f2f5](https://github.com/getarcaneapp/arcane/commit/fb8f2f5319109a8ded6ca96cd28a00d405b91325) by @kmendell)
- bump devalue to 5.8.1([2ed772d](https://github.com/getarcaneapp/arcane/commit/2ed772d9b6d86aafaace373a4f8026c81c3a20ce) by @kmendell)
- bump ws to 8.20.1([47c4f81](https://github.com/getarcaneapp/arcane/commit/47c4f81468866e655fb4aafbf6453c4c8bd1b532) by @kmendell)
- bump github.com/go-git/go-git/v5 from 5.19.0 to 5.19.1 in /backend in the go_modules group across 1 directory ([#2654](https://github.com/getarcaneapp/arcane/pull/2654) by @dependabot[bot])
- bump @sveltejs/kit from 2.58.0 to 2.60.1 in the npm_and_yarn group across 1 directory ([#2662](https://github.com/getarcaneapp/arcane/pull/2662) by @dependabot[bot])
- bump github.com/containerd/containerd/v2 from 2.3.0 to 2.3.1 in /backend in the go_modules group across 1 directory ([#2663](https://github.com/getarcaneapp/arcane/pull/2663) by @dependabot[bot])
- bump golang.org/x/crypto from 0.51.0 to 0.52.0 in /backend ([#2664](https://github.com/getarcaneapp/arcane/pull/2664) by @dependabot[bot])
- bump github.com/docker/cli from 29.5.0+incompatible to 29.5.2+incompatible in /backend ([#2666](https://github.com/getarcaneapp/arcane/pull/2666) by @dependabot[bot])
- bump github.com/compose-spec/compose-go/v2 from 2.10.2 to 2.11.0 in /backend ([#2665](https://github.com/getarcaneapp/arcane/pull/2665) by @dependabot[bot])
- bump date-fns from 4.1.0 to 4.2.1 ([#2675](https://github.com/getarcaneapp/arcane/pull/2675) by @dependabot[bot])
- bump github.com/docker/compose/v5 from 5.1.3 to 5.1.4 in /backend ([#2670](https://github.com/getarcaneapp/arcane/pull/2670) by @dependabot[bot])
- bump go.podman.io/image/v5 from 5.39.2 to 5.40.0 in /backend ([#2667](https://github.com/getarcaneapp/arcane/pull/2667) by @dependabot[bot])
- bump github.com/compose-spec/compose-go/v2 from 2.10.2 to 2.11.0 in /types ([#2668](https://github.com/getarcaneapp/arcane/pull/2668) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.19.1 to 1.19.4 in /cli ([#2669](https://github.com/getarcaneapp/arcane/pull/2669) by @dependabot[bot])
- bump marked from 18.0.3 to 18.0.4 ([#2679](https://github.com/getarcaneapp/arcane/pull/2679) by @dependabot[bot])
- bump svelte from 5.55.7 to 5.55.9 ([#2672](https://github.com/getarcaneapp/arcane/pull/2672) by @dependabot[bot])
- bump @codemirror/autocomplete from 6.20.1 to 6.20.2 ([#2673](https://github.com/getarcaneapp/arcane/pull/2673) by @dependabot[bot])
- bump @codemirror/legacy-modes from 6.5.2 to 6.5.3 ([#2671](https://github.com/getarcaneapp/arcane/pull/2671) by @dependabot[bot])
- bump pnpm to v11.2.2([74f7ec4](https://github.com/getarcaneapp/arcane/commit/74f7ec42b52c66c3cd49233717c6951f48f6f21f) by @kmendell)
- bump react and @types/react ([#2682](https://github.com/getarcaneapp/arcane/pull/2682) by @dependabot[bot])
- bump frontend deps([7fe4f34](https://github.com/getarcaneapp/arcane/commit/7fe4f349eff1bf06f7a112db1b31216df1c5b99e) by @kmendell)
- bump prettier-plugin-svelte from 3.5.2 to 4.0.1([a2fbf3e](https://github.com/getarcaneapp/arcane/commit/a2fbf3ef9497276f73b4b3c18989d8b2843beb2f) by @kmendell)
- bump github.com/aws/aws-sdk-go-v2/credentials from 1.19.16 to 1.19.17 in /backend ([#2705](https://github.com/getarcaneapp/arcane/pull/2705) by @dependabot[bot])
- bump golang.org/x/net from 0.54.0 to 0.55.0 in /backend ([#2696](https://github.com/getarcaneapp/arcane/pull/2696) by @dependabot[bot])
- bump golang from 1.26-trixie to 1.26.3-trixie in /docker ([#2708](https://github.com/getarcaneapp/arcane/pull/2708) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.17 to 1.32.18 in /backend ([#2700](https://github.com/getarcaneapp/arcane/pull/2700) by @dependabot[bot])
- bump golangci/golangci-lint-action from 9 to 9.2.0 ([#2714](https://github.com/getarcaneapp/arcane/pull/2714) by @dependabot[bot])
- bump github/codeql-action from 4 to 4.35.5 ([#2713](https://github.com/getarcaneapp/arcane/pull/2713) by @dependabot[bot])
- bump @uiw/codemirror-themes from 4.25.9 to 4.25.10 ([#2712](https://github.com/getarcaneapp/arcane/pull/2712) by @dependabot[bot])
- bump depot/build-push-action from 1 to 1.17.0 ([#2716](https://github.com/getarcaneapp/arcane/pull/2716) by @dependabot[bot])
- bump docker/login-action from 4 to 4.1.0 ([#2715](https://github.com/getarcaneapp/arcane/pull/2715) by @dependabot[bot])
- bump react-email from 6.1.1 to 6.2.0 ([#2711](https://github.com/getarcaneapp/arcane/pull/2711) by @dependabot[bot])

### Other

- run workflows on breaking branches([993d27f](https://github.com/getarcaneapp/arcane/commit/993d27f4a2228ed50fb8c3f749abd39a1ac0986d) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.19.4...v1.19.5

## v1.19.4

### Bug fixes

- block unsafe compose include file reads ([#2630](https://github.com/getarcaneapp/arcane/pull/2630) by @kmendell)
- add missing gRPC/ws tunnel commands ([#2636](https://github.com/getarcaneapp/arcane/pull/2636) by @kmendell)
- unable to use templates due to 'not found' error ([#2634](https://github.com/getarcaneapp/arcane/pull/2634) by @kmendell)
- retry rate limited update checks ([#2639](https://github.com/getarcaneapp/arcane/pull/2639) by @kmendell)
- prevent projects from disappearing when projects folder is unreadable ([#2641](https://github.com/getarcaneapp/arcane/pull/2641) by @kmendell)
- release notes not populated for manager instance ([#2643](https://github.com/getarcaneapp/arcane/pull/2643) by @kmendell)

### Other

- publish manager and agent image tags ([#2645](https://github.com/getarcaneapp/arcane/pull/2645) by @kmendell)
- use trivy-db mirrors from arcane-tools ([#2646](https://github.com/getarcaneapp/arcane/pull/2646) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.19.3...v1.19.4

## v1.19.3

### Bug fixes

- remove gzip middleware from agent endpoints ([#2627](https://github.com/getarcaneapp/arcane/pull/2627) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.19.2...v1.19.3

## v1.19.2

### Bug fixes

- remove intel-gpu-tools from docker images since its has no effect currently([fea78a5](https://github.com/getarcaneapp/arcane/commit/fea78a5bba23e81a836d17c51b2e155c903a23d2) by @kmendell)
- allow hiding default networks on typology view ([#2594](https://github.com/getarcaneapp/arcane/pull/2594) by @kmendell)
- refresh project detail runtime status ([#2602](https://github.com/getarcaneapp/arcane/pull/2602) by @kmendell)
- allow LOGIN email authentication type ([#2603](https://github.com/getarcaneapp/arcane/pull/2603) by @kmendell)
- keep session across backend version bumps ([#2607](https://github.com/getarcaneapp/arcane/pull/2607) by @kmendell)
- missing store prefix on test connection form([5f1645f](https://github.com/getarcaneapp/arcane/commit/5f1645f9c35dac0d457b31c15b72b7bf343e02a5) by @kmendell)
- swarm engine not respecting cpu limits ([#2617](https://github.com/getarcaneapp/arcane/pull/2617) by @kmendell)
- only perform auto pairing on edge edgent not direct ([#2622](https://github.com/getarcaneapp/arcane/pull/2622) by @kmendell)
- container cache leak from docker subscription ([#2624](https://github.com/getarcaneapp/arcane/pull/2624) by @kmendell)

### Performance improvements

- increase loading times of project list view ([#2596](https://github.com/getarcaneapp/arcane/pull/2596) by @kmendell)

### Dependencies

- bump to go 1.26.3([8e819fe](https://github.com/getarcaneapp/arcane/commit/8e819fef67f5c55fab057e1d8a1599c9d95f322c) by @kmendell)
- bump all go deps([6817e70](https://github.com/getarcaneapp/arcane/commit/6817e7094481bbde83ea696717c6ed268c82557d) by @kmendell)
- bump the npm_and_yarn group across 1 directory with 2 updates ([#2600](https://github.com/getarcaneapp/arcane/pull/2600) by @dependabot[bot])
- bump svelte from 5.55.5 to 5.55.7 in the npm_and_yarn group across 1 directory ([#2601](https://github.com/getarcaneapp/arcane/pull/2601) by @dependabot[bot])
- bump github.com/danielgtaylor/huma/v2 from 2.37.3 to 2.38.0 in /backend ([#2612](https://github.com/getarcaneapp/arcane/pull/2612) by @dependabot[bot])
- bump github.com/docker/cli from 29.4.3+incompatible to 29.5.0+incompatible in /backend ([#2613](https://github.com/getarcaneapp/arcane/pull/2613) by @dependabot[bot])
- bump google.golang.org/grpc from 1.81.0 to 1.81.1 in /backend ([#2610](https://github.com/getarcaneapp/arcane/pull/2610) by @dependabot[bot])
- bump prettier-plugin-svelte from 3.5.1 to 3.5.2 ([#2618](https://github.com/getarcaneapp/arcane/pull/2618) by @dependabot[bot])

### Other

- create admin role middleware for each endpoint ([#2593](https://github.com/getarcaneapp/arcane/pull/2593) by @kmendell)
- consolidate digest and image updater logic ([#2623](https://github.com/getarcaneapp/arcane/pull/2623) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.19.1...v1.19.2

## v1.19.1

### Bug fixes

- show archived switch overlapping projects search bar([d02a05c](https://github.com/getarcaneapp/arcane/commit/d02a05c6314d634302d4453c0378335d1599e578) by @kmendell)
- show correct environments types in filter ([#2578](https://github.com/getarcaneapp/arcane/pull/2578) by @kmendell)
- build history not being updated after builds are completed ([#2586](https://github.com/getarcaneapp/arcane/pull/2586) by @kmendell)
- incorrect backend arg used for trivy on 32bit hosts ([#2587](https://github.com/getarcaneapp/arcane/pull/2587) by @kmendell)
- updater api authorization checks ([#2588](https://github.com/getarcaneapp/arcane/pull/2588) by @kmendell)
- deny non hmac jwt requests([d568d03](https://github.com/getarcaneapp/arcane/commit/d568d03bd5683ba838a55d3b34f9d65564788609) by @kmendell)
- add rate limiting to webhooks and auth endpoints, and add caching to user session ([#2591](https://github.com/getarcaneapp/arcane/pull/2591) by @kmendell)

### Other

- add mobile device custom redirect url for oidc ([#2580](https://github.com/getarcaneapp/arcane/pull/2580) by @kmendell)
- migrate off gin to use echo for backend router ([#2582](https://github.com/getarcaneapp/arcane/pull/2582) by @kmendell)
- store user sessions in database with proper jti ([#2590](https://github.com/getarcaneapp/arcane/pull/2590) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.19.0...v1.19.1

## v1.19.0

### New features

- show pull usage and limits (if applicable) ([#2458](https://github.com/getarcaneapp/arcane/pull/2458) by @kmendell)
- automated docker api re-negotiation ([#2471](https://github.com/getarcaneapp/arcane/pull/2471) by @kmendell)
- implement node label management with system and user label separation ([#2479](https://github.com/getarcaneapp/arcane/pull/2479) by @SplinterHead)
- allow mTLS auth for edge agents ([#2116](https://github.com/getarcaneapp/arcane/pull/2116) by @kmendell)
- implement multi-file swarm git sync and host path mapping ([#2457](https://github.com/getarcaneapp/arcane/pull/2457) by @SplinterHead)
- ability to archive projects ([#2519](https://github.com/getarcaneapp/arcane/pull/2519) by @kmendell)
- redesigned updater center for arcane self updates ([#2558](https://github.com/getarcaneapp/arcane/pull/2558) by @kmendell)

### CLI - New features

- arcane-cli update channels and self-update ([#2517](https://github.com/getarcaneapp/arcane/pull/2517) by @kmendell)

### Bug fixes

- git sync file size limitations not being respected ([#2427](https://github.com/getarcaneapp/arcane/pull/2427) by @kmendell)
- default secret and config UID/GID to "0" to prevent parsing errors ([#2422](https://github.com/getarcaneapp/arcane/pull/2422) by @SplinterHead)
- resolve project status using effective compose project name ([#2198](https://github.com/getarcaneapp/arcane/pull/2198) by @GiulioSavini)
- block compose self-redeploy when arcane manages itself ([#2404](https://github.com/getarcaneapp/arcane/pull/2404) by @GiulioSavini)
- scope named volume sources to stack in service mounts ([#2430](https://github.com/getarcaneapp/arcane/pull/2430) by @GiulioSavini)
- card overview headers missaligned on layout([5fd35e4](https://github.com/getarcaneapp/arcane/commit/5fd35e410cada4c79b4d8c8824d29d110e6a7da5) by @kmendell)
- include files not created with new projects ([#2463](https://github.com/getarcaneapp/arcane/pull/2463) by @kmendell)
- tables are laggy when lots of rows are rendered ([#2468](https://github.com/getarcaneapp/arcane/pull/2468) by @kmendell)
- buildkit not using the image exporter ([#2469](https://github.com/getarcaneapp/arcane/pull/2469) by @kmendell)
- swarm scale mode and replicas fixes ([#2470](https://github.com/getarcaneapp/arcane/pull/2470) by @kmendell)
- prevent slog-gin panic on tunneled requests ([#2467](https://github.com/getarcaneapp/arcane/pull/2467) by @lohrbini)
- don't clear real image records when marking ref-aliases up to date ([#2474](https://github.com/getarcaneapp/arcane/pull/2474) by @GiulioSavini)
- restrict git repository management to admins and block credential reuse on URL changes ([#2504](https://github.com/getarcaneapp/arcane/pull/2504) by @kmendell)
- show loading state immediately on swarm service actions ([#2475](https://github.com/getarcaneapp/arcane/pull/2475) by @GiulioSavini)
- allow mtls when tls is not managed by arcane ([#2503](https://github.com/getarcaneapp/arcane/pull/2503) by @kmendell)
- skip excluded containers when collecting images for auto-update pull ([#2473](https://github.com/getarcaneapp/arcane/pull/2473) by @GiulioSavini)
- remove double verification of mTLS certificates ([#2505](https://github.com/getarcaneapp/arcane/pull/2505) by @kmendell)
- image update checks fail on mobile due to incorrect id ([#2506](https://github.com/getarcaneapp/arcane/pull/2506) by @kmendell)
- add registry.gitlab.com to trustedAuthDelegations ([#2507](https://github.com/getarcaneapp/arcane/pull/2507) by @kmendell)
- accent color allows non color values to be saved ([#2513](https://github.com/getarcaneapp/arcane/pull/2513) by @kmendell)
- handle directory-sync file paths that Docker previously created as directories ([#2508](https://github.com/getarcaneapp/arcane/pull/2508) by @kmendell)
- improve login form autofill compatibility ([#2514](https://github.com/getarcaneapp/arcane/pull/2514) by @MikeO7)
- use in-memory trivy DB backend on 32-bit architectures to prevent mmap allocation failure ([#2529](https://github.com/getarcaneapp/arcane/pull/2529) by @kmendell)
- allow force removing of images ([#2530](https://github.com/getarcaneapp/arcane/pull/2530) by @kmendell)
- set docker config directory to avoid errors around config.json ([#2557](https://github.com/getarcaneapp/arcane/pull/2557) by @kmendell)
- remove double loading of env overides and settings, use in memory cache instead ([#2562](https://github.com/getarcaneapp/arcane/pull/2562) by @kmendell)
- show compose-labeled image updates in project updates ([#2563](https://github.com/getarcaneapp/arcane/pull/2563) by @kmendell)
- gotify token decryption missing from auto heal and prune notifications([e28c4a4](https://github.com/getarcaneapp/arcane/commit/e28c4a4e70159aef89833799da9029dc3d8e51f3) by @kmendell)
- regenerate apikey dialog shows behind sheet([b7a8ec7](https://github.com/getarcaneapp/arcane/commit/b7a8ec75b61db10e5c368b8015fb9b664e29f1fb) by @kmendell)
- always use dockerhub credentials if available ([#2567](https://github.com/getarcaneapp/arcane/pull/2567) by @kmendell)
- agent api token fallbacks and guards ([#2568](https://github.com/getarcaneapp/arcane/pull/2568) by @kmendell)

### CLI - Bug fixes

- use correct checksum for updater([d645d4d](https://github.com/getarcaneapp/arcane/commit/d645d4df074d9eaca83b3087ebdf38d33ceab49c) by @kmendell)
- replace the arcane-cli located on PATH during update([a1e0c4a](https://github.com/getarcaneapp/arcane/commit/a1e0c4ae5c38031df7ac5868e172d6b5370747b8) by @kmendell)

### Dependencies

- bump github.com/moby/moby/client from 0.4.0 to 0.4.1 in /types ([#2441](https://github.com/getarcaneapp/arcane/pull/2441) by @dependabot[bot])
- bump github.com/docker/cli from 29.4.0+incompatible to 29.4.1+incompatible in /backend ([#2443](https://github.com/getarcaneapp/arcane/pull/2443) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.17.4 to 1.18.1 in /cli ([#2444](https://github.com/getarcaneapp/arcane/pull/2444) by @dependabot[bot])
- bump github.com/moby/moby/api from 1.54.1 to 1.54.2 in /backend ([#2445](https://github.com/getarcaneapp/arcane/pull/2445) by @dependabot[bot])
- bump prettier from 3.8.2 to 3.8.3 ([#2449](https://github.com/getarcaneapp/arcane/pull/2449) by @dependabot[bot])
- migrate to pnpm v11.0.0([4a94c5c](https://github.com/getarcaneapp/arcane/commit/4a94c5c74fac74ac3c71c701e3bfc375fd134c4b) by @kmendell)
- upgrade frontend dependencies ([#2461](https://github.com/getarcaneapp/arcane/pull/2461) by @kmendell)
- bump github.com/docker/cli from 29.4.1+incompatible to 29.4.2+incompatible in /backend ([#2490](https://github.com/getarcaneapp/arcane/pull/2490) by @dependabot[bot])
- bump github.com/samber/slog-gin from 1.21.0 to 1.21.1 in /backend ([#2481](https://github.com/getarcaneapp/arcane/pull/2481) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.57.1 to 1.57.2 in /backend ([#2489](https://github.com/getarcaneapp/arcane/pull/2489) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.24 to 6.1.26 ([#2485](https://github.com/getarcaneapp/arcane/pull/2485) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/credentials from 1.19.15 to 1.19.16 in /backend ([#2487](https://github.com/getarcaneapp/arcane/pull/2487) by @dependabot[bot])
- bump ghcr.io/devcontainers/features/node from 1.7.1 to 2.0.0 ([#2480](https://github.com/getarcaneapp/arcane/pull/2480) by @dependabot[bot])
- bump github.com/fsnotify/fsnotify from 1.9.0 to 1.10.1 in /backend ([#2482](https://github.com/getarcaneapp/arcane/pull/2482) by @dependabot[bot])
- bump pnpm to 11.0.6([0e47b40](https://github.com/getarcaneapp/arcane/commit/0e47b4018c5783f041d039a31555b2028c2dede4) by @kmendell)
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.16 to 1.32.17 in /backend ([#2536](https://github.com/getarcaneapp/arcane/pull/2536) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.26.3 to 4.26.4 in /backend ([#2542](https://github.com/getarcaneapp/arcane/pull/2542) by @dependabot[bot])
- bump golang.org/x/text from 0.36.0 to 0.37.0 in /backend ([#2540](https://github.com/getarcaneapp/arcane/pull/2540) by @dependabot[bot])
- bump github.com/charmbracelet/fang from 0.4.4 to 1.0.0 in /cli ([#2532](https://github.com/getarcaneapp/arcane/pull/2532) by @dependabot[bot])
- bump @codemirror/view from 6.41.1 to 6.42.1 ([#2535](https://github.com/getarcaneapp/arcane/pull/2535) by @dependabot[bot])
- bump golang.org/x/time from 0.14.0 to 0.15.0 in /backend ([#2538](https://github.com/getarcaneapp/arcane/pull/2538) by @dependabot[bot])
- bump react-dom from 19.2.5 to 19.2.6 ([#2541](https://github.com/getarcaneapp/arcane/pull/2541) by @dependabot[bot])
- bump github.com/in-toto/in-toto-golang from 0.10.0 to 0.11.0 in /backend in the go_modules group across 1 directory ([#2544](https://github.com/getarcaneapp/arcane/pull/2544) by @dependabot[bot])
- bump sigstore/cosign-installer from 4.1.1 to 4.1.2 ([#2533](https://github.com/getarcaneapp/arcane/pull/2533) by @dependabot[bot])
- bump react-email from 6.0.1 to 6.1.1 ([#2537](https://github.com/getarcaneapp/arcane/pull/2537) by @dependabot[bot])
- bump golang.org/x/net from 0.53.0 to 0.54.0 in /backend ([#2539](https://github.com/getarcaneapp/arcane/pull/2539) by @dependabot[bot])
- bump pnpm to v11.0.9([5f43b7e](https://github.com/getarcaneapp/arcane/commit/5f43b7e0c77f41d0d0bc110bf1fd5b6f1ff986b0) by @kmendell)
- remove react-email/preview-server([685f9c3](https://github.com/getarcaneapp/arcane/commit/685f9c3fb31f2e75afccd37161cd08cef5cb65aa) by @kmendell)
- bump github.com/nicholas-fedor/shoutrrr from 0.14.3 to 0.15.0 in /backend ([#2547](https://github.com/getarcaneapp/arcane/pull/2547) by @dependabot[bot])
- bump github.com/docker/cli from 29.4.2+incompatible to 29.4.3+incompatible in /backend ([#2548](https://github.com/getarcaneapp/arcane/pull/2548) by @dependabot[bot])
- bump golang.org/x/mod from 0.35.0 to 0.36.0 in /backend ([#2550](https://github.com/getarcaneapp/arcane/pull/2550) by @dependabot[bot])
- bump google.golang.org/grpc from 1.80.0 to 1.81.0 in /backend ([#2551](https://github.com/getarcaneapp/arcane/pull/2551) by @dependabot[bot])
- bump github.com/go-git/go-git/v5 from 5.18.0 to 5.19.0 in /backend ([#2553](https://github.com/getarcaneapp/arcane/pull/2553) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.26 to 6.1.28 ([#2549](https://github.com/getarcaneapp/arcane/pull/2549) by @dependabot[bot])

### Other

- make login screen padding more centered ([#2429](https://github.com/getarcaneapp/arcane/pull/2429) by @kmendell)
- sidebar grouping and edge cases ([#2188](https://github.com/getarcaneapp/arcane/pull/2188) by @cabaucom376)
- consolidate helpers and dedupe boilerplate code ([#2437](https://github.com/getarcaneapp/arcane/pull/2437) by @kmendell)
- split ws_handler and skip pagination counts when not needed ([#2440](https://github.com/getarcaneapp/arcane/pull/2440) by @kmendell)
- cleanup frontend with more universal components ([#2459](https://github.com/getarcaneapp/arcane/pull/2459) by @kmendell)
- frontend ui cleanup and fixes ([#2515](https://github.com/getarcaneapp/arcane/pull/2515) by @kmendell)
- use charm logging instead of logrus for arcane-cli ([#2518](https://github.com/getarcaneapp/arcane/pull/2518) by @kmendell)
- move job bootstrap into job service ([#2523](https://github.com/getarcaneapp/arcane/pull/2523) by @kmendell)
- streamline remote environment logic ([#2524](https://github.com/getarcaneapp/arcane/pull/2524) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.18.1...v1.19.0

## v1.18.1

### Bug fixes

- validation failed when creating git sync([d7a8bc1](https://github.com/getarcaneapp/arcane/commit/d7a8bc19f9d4b351a0f89b55cda243f2a74b7c91) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.18.0...v1.18.1

## v1.18.0

### New features

- full control over prune options ([#2372](https://github.com/getarcaneapp/arcane/pull/2372) by @kmendell)
- add UI to create and edit custom templates ([#2351](https://github.com/getarcaneapp/arcane/pull/2351) by @mohamedhagag)
- add raw inspect tab to container detail view ([#2368](https://github.com/getarcaneapp/arcane/pull/2368) by @GiulioSavini)
- universal environment dashboard ([#2241](https://github.com/getarcaneapp/arcane/pull/2241) by @kmendell)
- add dedicated healthcheck tab for containers ([#2384](https://github.com/getarcaneapp/arcane/pull/2384) by @kmendell)
- resource updates overview page ([#2204](https://github.com/getarcaneapp/arcane/pull/2204) by @kmendell)
- add ability to deploy Docker Swarm stacks from Git repo with GitOps updates ([#2412](https://github.com/getarcaneapp/arcane/pull/2412) by @SplinterHead)

### Bug fixes

- handle deferred file close errors in docker build copy helper([3cdc1dd](https://github.com/getarcaneapp/arcane/commit/3cdc1ddaa0d7e93c83bb7ac268cd37fb558b9955) by @kmendell)
- datetime displays now respect the app's selected locale ([#2366](https://github.com/getarcaneapp/arcane/pull/2366) by @GiulioSavini)
- guard volume file browser against non-mountable driver types ([#2364](https://github.com/getarcaneapp/arcane/pull/2364) by @GiulioSavini)
- actually redeploy swarm stack when saving edits ([#2365](https://github.com/getarcaneapp/arcane/pull/2365) by @GiulioSavini)
- set all api endpoints to use auth by default and explicitly remove auth for public endpoints ([#2377](https://github.com/getarcaneapp/arcane/pull/2377) by @kmendell)
- add version label to environment cards ([#2379](https://github.com/getarcaneapp/arcane/pull/2379) by @kmendell)
- always show save button on template pages ([#2402](https://github.com/getarcaneapp/arcane/pull/2402) by @GiulioSavini)
- fall back to user cache dir when /tmp is not writable ([#2408](https://github.com/getarcaneapp/arcane/pull/2408) by @GiulioSavini)
- skip image update checks for services with build config ([#2403](https://github.com/getarcaneapp/arcane/pull/2403) by @GiulioSavini)
- tolerate undefined env vars in GitSync compose validation ([#2380](https://github.com/getarcaneapp/arcane/pull/2380) by @GiulioSavini)
- pin trivy digest to 0.70.0([686248c](https://github.com/getarcaneapp/arcane/commit/686248c0e0cb8eededea0cd93433e92bedd03b4d) by @kmendell)
- null user_id for env bootstrap keys + H2 support for registry fetches ([#2370](https://github.com/getarcaneapp/arcane/pull/2370) by @GiulioSavini)
- incorrect conversion of linux runtime identity types ([#2410](https://github.com/getarcaneapp/arcane/pull/2410) by @kmendell)
- pre-create volumes with driver_opts before stack deploy ([#2407](https://github.com/getarcaneapp/arcane/pull/2407) by @GiulioSavini)
- show host CPU/RAM in System Overview instead of Arcane container limits ([#2343](https://github.com/getarcaneapp/arcane/pull/2343) by @GiulioSavini)
- compose update indicator not refreshing when a new image is pulled([e367e1f](https://github.com/getarcaneapp/arcane/commit/e367e1f3bb4836c4705b8d4d3dcdb012a6f1b3e9) by @kmendell)

### Dependencies

- bump github.com/jackc/pgx/v5 from 5.7.6 to 5.9.0 in /backend in the go_modules group across 1 directory ([#2383](https://github.com/getarcaneapp/arcane/pull/2383) by @dependabot[bot])
- bump github.com/go-git/go-git/v5 from 5.17.2 to 5.18.0 in /backend in the go_modules group across 1 directory ([#2388](https://github.com/getarcaneapp/arcane/pull/2388) by @dependabot[bot])
- bump github.com/docker/compose/v5 from 5.1.2 to 5.1.3 in /backend ([#2398](https://github.com/getarcaneapp/arcane/pull/2398) by @dependabot[bot])
- bump charm.land/bubbletea/v2 from 2.0.2 to 2.0.6 in /cli ([#2391](https://github.com/getarcaneapp/arcane/pull/2391) by @dependabot[bot])
- bump charm.land/lipgloss/v2 from 2.0.2 to 2.0.3 in /cli ([#2390](https://github.com/getarcaneapp/arcane/pull/2390) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.17.3 to 1.17.4 in /cli ([#2392](https://github.com/getarcaneapp/arcane/pull/2392) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/credentials from 1.19.14 to 1.19.15 in /backend ([#2396](https://github.com/getarcaneapp/arcane/pull/2396) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.57.0 to 1.57.1 in /backend ([#2400](https://github.com/getarcaneapp/arcane/pull/2400) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.14 to 1.32.16 in /backend ([#2401](https://github.com/getarcaneapp/arcane/pull/2401) by @dependabot[bot])
- bump to go 1.26.2([f01ce6c](https://github.com/getarcaneapp/arcane/commit/f01ce6c163ce10ef02abb5e75cf34c5a211fc1b5) by @kmendell)
- bump github.com/jackc/pgx/v5 from 5.9.1 to 5.9.2 in /backend in the go_modules group across 1 directory ([#2417](https://github.com/getarcaneapp/arcane/pull/2417) by @dependabot[bot])

### Other

- remove useless assignment of bytes variables([7b610e3](https://github.com/getarcaneapp/arcane/commit/7b610e3d669a2c840ecf12d5967c5f5259f089f8) by @kmendell)
- use specific cosign id token([a5fd68a](https://github.com/getarcaneapp/arcane/commit/a5fd68a3f4c90d61dcb7bc35e74890a866015f54) by @kmendell)
- use specific cosign id token([369c7b8](https://github.com/getarcaneapp/arcane/commit/369c7b879ec9176d5f7d838a2576b7095f0a0ee8) by @kmendell)
- use non-interactive mode for cosign([53f286b](https://github.com/getarcaneapp/arcane/commit/53f286bf9cfd667d83ed457c5fd7c8b869cf660a) by @kmendell)
- use manual cosign key([0995de3](https://github.com/getarcaneapp/arcane/commit/0995de3642871e05a6612917ecb31a079a37ea25) by @kmendell)
- use cosign v3 syntax([1b5dd7b](https://github.com/getarcaneapp/arcane/commit/1b5dd7b36a56ac26a85c119412a25e23036990fa) by @kmendell)
- simplify version info dialog([dbad484](https://github.com/getarcaneapp/arcane/commit/dbad48459bce0d285dc0737f9fde200dba55e279) by @kmendell)
- redesigned login screen ([#2389](https://github.com/getarcaneapp/arcane/pull/2389) by @kmendell)
- use arcane/tools image for volume browser and trivy scans ([#2409](https://github.com/getarcaneapp/arcane/pull/2409) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.17.4...v1.18.0

## v1.17.4

### Bug fixes

- truncate long image refs in container table ([#2318](https://github.com/getarcaneapp/arcane/pull/2318) by @GiulioSavini)
- project icons not loading when used with yaml/env aliases ([#2324](https://github.com/getarcaneapp/arcane/pull/2324) by @kmendell)
- surface actual compose load error instead of generic 'no compose file found' ([#2326](https://github.com/getarcaneapp/arcane/pull/2326) by @mkaltner)
- project max depth not working for filesystem discovery ([#2325](https://github.com/getarcaneapp/arcane/pull/2325) by @kmendell)
- Locale selector background was inconsistent ([#2348](https://github.com/getarcaneapp/arcane/pull/2348) by @RJMurg)
- light mode contrast for container stats CPU/memory monitor ([#2344](https://github.com/getarcaneapp/arcane/pull/2344) by @GiulioSavini)
- keep project build context as container path so local builder can stat it ([#2346](https://github.com/getarcaneapp/arcane/pull/2346) by @GiulioSavini)
- preserve webhook URL query params in generic notification provider ([#2345](https://github.com/getarcaneapp/arcane/pull/2345) by @GiulioSavini)
- surface registry fetch errors in GET /templates/registries ([#2355](https://github.com/getarcaneapp/arcane/pull/2355) by @GiulioSavini)
- detect provider-level failures in generic webhook notifications ([#2356](https://github.com/getarcaneapp/arcane/pull/2356) by @GiulioSavini)
- skip gitops-managed projects in filesystem cleanup ([#2354](https://github.com/getarcaneapp/arcane/pull/2354) by @GiulioSavini)
- Update Projects button only updates project containers ([#2289](https://github.com/getarcaneapp/arcane/pull/2289) by @GiulioSavini)
- svelte reactivity issues in project editors ([#2329](https://github.com/getarcaneapp/arcane/pull/2329) by @kmendell)
- send notification on single container update ([#2357](https://github.com/getarcaneapp/arcane/pull/2357) by @GiulioSavini)

### Dependencies

- bump github.com/mattn/go-runewidth from 0.0.22 to 0.0.23 in /cli ([#2303](https://github.com/getarcaneapp/arcane/pull/2303) by @dependabot[bot])
- bump prettier from 3.8.1 to 3.8.2 ([#2313](https://github.com/getarcaneapp/arcane/pull/2313) by @dependabot[bot])
- bump @codemirror/view from 6.40.0 to 6.41.0 ([#2306](https://github.com/getarcaneapp/arcane/pull/2306) by @dependabot[bot])
- bump @sveltejs/kit from 2.55.0 to 2.57.1 in the npm_and_yarn group across 1 directory ([#2327](https://github.com/getarcaneapp/arcane/pull/2327) by @dependabot[bot])
- bump extractions/setup-just from 3 to 4 ([#2331](https://github.com/getarcaneapp/arcane/pull/2331) by @dependabot[bot])
- bump pnpm/action-setup from 5 to 6 ([#2333](https://github.com/getarcaneapp/arcane/pull/2333) by @dependabot[bot])
- bump actions/github-script from 8 to 9 ([#2330](https://github.com/getarcaneapp/arcane/pull/2330) by @dependabot[bot])
- bump github.com/coreos/go-oidc/v3 from 3.17.0 to 3.18.0 in /backend ([#2334](https://github.com/getarcaneapp/arcane/pull/2334) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.17.2 to 1.17.3 in /cli ([#2332](https://github.com/getarcaneapp/arcane/pull/2332) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.13 to 6.1.14 ([#2336](https://github.com/getarcaneapp/arcane/pull/2336) by @dependabot[bot])
- bump golang.org/x/mod from 0.34.0 to 0.35.0 in /backend ([#2335](https://github.com/getarcaneapp/arcane/pull/2335) by @dependabot[bot])
- bump svelte from 5.55.0 to 5.55.3 ([#2338](https://github.com/getarcaneapp/arcane/pull/2338) by @dependabot[bot])

### Other

- add missing permissions for attestations([8362f97](https://github.com/getarcaneapp/arcane/commit/8362f970765fefc263b29376f868fc2bfb9d28b4) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.17.3...v1.17.4

## v1.17.3

### Bug fixes

- show custom device path for type=none volumes ([#2290](https://github.com/getarcaneapp/arcane/pull/2290) by @GiulioSavini)
- pass enriched project to query cache after save to prevent editor revert ([#2295](https://github.com/getarcaneapp/arcane/pull/2295) by @mkaltner)
- lazy-fetch include file content for container compose tab ([#2291](https://github.com/getarcaneapp/arcane/pull/2291) by @mkaltner)
- validate and secure remote template registry fetching ([#2299](https://github.com/getarcaneapp/arcane/pull/2299) by @kmendell)
- route per-container Redeploy through compose-aware path ([#2269](https://github.com/getarcaneapp/arcane/pull/2269) by @mkaltner)

### CLI - Bug fixes

- pagination not working correctly via arcane-cli ([#2286](https://github.com/getarcaneapp/arcane/pull/2286) by @kmendell)

### Dependencies

- bump compose to 5.1.2 and docker/cli to 29.4.0([4687f81](https://github.com/getarcaneapp/arcane/commit/4687f81db4bec93b729a20ec8809a48fa273f5a2) by @kmendell)
- bump golang.org/x/net from 0.52.0 to 0.53.0 in /backend ([#2311](https://github.com/getarcaneapp/arcane/pull/2311) by @dependabot[bot])
- bump github.com/gin-contrib/cors from 1.7.6 to 1.7.7 in /backend ([#2312](https://github.com/getarcaneapp/arcane/pull/2312) by @dependabot[bot])
- bump go.podman.io/image/v5 from 5.39.1 to 5.39.2 in /backend ([#2305](https://github.com/getarcaneapp/arcane/pull/2305) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.26.2 to 4.26.3 in /backend ([#2304](https://github.com/getarcaneapp/arcane/pull/2304) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.56.2 to 1.57.0 in /backend ([#2310](https://github.com/getarcaneapp/arcane/pull/2310) by @dependabot[bot])

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.17.2...v1.17.3

## v1.17.2

### Bug fixes

- gitsync SyncDirectory toggle not being passed correctly ([#2265](https://github.com/getarcaneapp/arcane/pull/2265) by @kmendell)
- stop project discovery descent once a compose file is found ([#2255](https://github.com/getarcaneapp/arcane/pull/2255) by @mkaltner)
- preserve webhook URL query params for generic notifications ([#2276](https://github.com/getarcaneapp/arcane/pull/2276) by @GiulioSavini)
- prevent unnecessary container recreation when image is already up to date ([#2275](https://github.com/getarcaneapp/arcane/pull/2275) by @GiulioSavini)
- only sync on project file changes, not bare directory events ([#2271](https://github.com/getarcaneapp/arcane/pull/2271) by @mkaltner)
- include files incorrectly identified as its own compose file and labeled as such ([#2270](https://github.com/getarcaneapp/arcane/pull/2270) by @kmendell)
- lazy load project file contents on demand ([#2259](https://github.com/getarcaneapp/arcane/pull/2259) by @jt196)
- use global .ssh/known_hosts path ([#2279](https://github.com/getarcaneapp/arcane/pull/2279) by @kmendell)
- container mount inspection logic([0bbf8dc](https://github.com/getarcaneapp/arcane/commit/0bbf8dc992102c8ad3ec8469a20890d24ead47f2) by @kmendell)
- support custom canonical compose filenames ([#2285](https://github.com/getarcaneapp/arcane/pull/2285) by @kmendell)

### Performance improvements

- add depth limit and skip list to project directory scanning ([#2254](https://github.com/getarcaneapp/arcane/pull/2254) by @mkaltner)
- remove expensive compose parsing from project list view ([#2253](https://github.com/getarcaneapp/arcane/pull/2253) by @mkaltner)

### Dependencies

- vendor docker buildkit clientopts function([8387d57](https://github.com/getarcaneapp/arcane/commit/8387d57defe69bdc5f223ff08bd35309e43ae7bf) by @kmendell)
- bump go.opentelemetry.io/otel/sdk from 1.40.0 to 1.43.0 in /types in the go_modules group across 1 directory ([#2282](https://github.com/getarcaneapp/arcane/pull/2282) by @dependabot[bot])
- bump go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp from 1.38.0 to 1.43.0 in /backend in the go_modules group across 1 directory ([#2281](https://github.com/getarcaneapp/arcane/pull/2281) by @dependabot[bot])
- bump go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp from 1.38.0 to 1.43.0 in /backend in the go_modules group across 1 directory ([#2283](https://github.com/getarcaneapp/arcane/pull/2283) by @dependabot[bot])
- upgrade pnpm to 10.33.0([af06c6a](https://github.com/getarcaneapp/arcane/commit/af06c6ad0c1a2cde3ed2836e229cec2af88b0f9c) by @kmendell)

### Other

- update pointer usages with new() ([#2251](https://github.com/getarcaneapp/arcane/pull/2251) by @kmendell)
- update errors to use errors.AsType([4d24767](https://github.com/getarcaneapp/arcane/commit/4d24767f30da5cc9bb0360da1478e906a7a066d8) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.17.1...v1.17.2

## v1.17.1

### Bug fixes

- umable to initialize new swarm cluster([073b9d3](https://github.com/getarcaneapp/arcane/commit/073b9d385363c7f8d3b4ed17a2c5fe9b10c95dde) by @kmendell)
- swarm source directory override([6ce55cf](https://github.com/getarcaneapp/arcane/commit/6ce55cf013d1b3fca02b5edb6a6d04ce1a210d36) by @kmendell)
- swarm stack unable to be edited([b2c4e27](https://github.com/getarcaneapp/arcane/commit/b2c4e27b62d17a336b4d99f64a3d66970b129340) by @kmendell)
- frontend timeout config for api actions ([#2235](https://github.com/getarcaneapp/arcane/pull/2235) by @kmendell)
- git sync is not pulling full folders, no longer deploy on creation of sync ([#2239](https://github.com/getarcaneapp/arcane/pull/2239) by @kmendell)
- git builds not ending in .git fail ([#2248](https://github.com/getarcaneapp/arcane/pull/2248) by @kmendell)

### Dependencies

- bump github.com/go-jose/go-jose/v4 from 4.1.3 to 4.1.4 in /backend in the go_modules group across 1 directory ([#2232](https://github.com/getarcaneapp/arcane/pull/2232) by @dependabot[bot])

### Other

- simplify remove stack logic([6996abf](https://github.com/getarcaneapp/arcane/commit/6996abfd796e8fae048f362fabfb9dbd90bcdf7b) by @kmendell)
- add dynamic env config schema generation ([#2237](https://github.com/getarcaneapp/arcane/pull/2237) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.17.0...v1.17.1

## v1.17.0

### New features

- ecr registry support ([#2078](https://github.com/getarcaneapp/arcane/pull/2078) by @paulonnn)
- Add per-container redeploy button ([#2034](https://github.com/getarcaneapp/arcane/pull/2034) by @mkaltner)
- support for symlink (stow) project directories ([#2084](https://github.com/getarcaneapp/arcane/pull/2084) by @kmendell)
- static admin api key support ([#2088](https://github.com/getarcaneapp/arcane/pull/2088) by @kmendell)
- show document title for Project detail pages ([#2091](https://github.com/getarcaneapp/arcane/pull/2091) by @blfpd)
- add additional theme variants ([#2096](https://github.com/getarcaneapp/arcane/pull/2096) by @newhinton)
- collapse containers ports ([#2094](https://github.com/getarcaneapp/arcane/pull/2094) by @paulonnn)
- compose editor + compose tab improvements ([#2052](https://github.com/getarcaneapp/arcane/pull/2052) by @mkaltner)
- implement docker compose aware update logic ([#1875](https://github.com/getarcaneapp/arcane/pull/1875) by @spupuz)
- Git Sync Folder Implementation ([#1629](https://github.com/getarcaneapp/arcane/pull/1629) by @sasha-id)
- updated log viewer inspired by dozzle ([#2146](https://github.com/getarcaneapp/arcane/pull/2146) by @kmendell)
- support for docker swarm ([#1493](https://github.com/getarcaneapp/arcane/pull/1493) by @kmendell)
- allow projects in nested directories ([#2175](https://github.com/getarcaneapp/arcane/pull/2175) by @kmendell)
- network ports and typology views ([#2180](https://github.com/getarcaneapp/arcane/pull/2180) by @kmendell)
- per-container auto-update toggle in detail view ([#2178](https://github.com/getarcaneapp/arcane/pull/2178) by @GiulioSavini)
- add toggle to hide unexposed ports in container table ([#2184](https://github.com/getarcaneapp/arcane/pull/2184) by @GiulioSavini)
- add inbound webhook support ([#2182](https://github.com/getarcaneapp/arcane/pull/2182) by @bvdwalt)
- add '100' pagination option ([#2208](https://github.com/getarcaneapp/arcane/pull/2208) by @kmendell)

### Bug fixes

- save button inconsistent state upon saving ([#2085](https://github.com/getarcaneapp/arcane/pull/2085) by @kmendell)
- registries fields validations ([#2087](https://github.com/getarcaneapp/arcane/pull/2087) by @paulonnn)
- remove analysis on project editors([011a9ca](https://github.com/getarcaneapp/arcane/commit/011a9ca2a0ade284cb5093e1a78d92f2575290b5) by @kmendell)
- newline indentations are incorrect in project editor([fc2f233](https://github.com/getarcaneapp/arcane/commit/fc2f2330662ee8f2456bacd3416aa3372ecd594f) by @kmendell)
- global env not be resolved on project edits ([#2097](https://github.com/getarcaneapp/arcane/pull/2097) by @kmendell)
- email parameters being parsed incorrectly ([#2101](https://github.com/getarcaneapp/arcane/pull/2101) by @kmendell)
- ipv6 parsing failing on cert docker api versions ([#2100](https://github.com/getarcaneapp/arcane/pull/2100) by @kmendell)
- certain tty:true containers logs never stream correctly ([#2119](https://github.com/getarcaneapp/arcane/pull/2119) by @kmendell)
- dont schedule disabled jobs ([#2122](https://github.com/getarcaneapp/arcane/pull/2122) by @kmendell)
- improve concurrency handling in watcher and filesystem job([6487405](https://github.com/getarcaneapp/arcane/commit/6487405b55d9adb4d7f4c3079097a7c7b1e82fe7) by @kmendell)
- pin and enforce trivy scanner digest([713c73c](https://github.com/getarcaneapp/arcane/commit/713c73c7924b0d4443ba5397e869c4c81096c6fa) by @kmendell)
- validate token auth realm host for registry fallback ([#2128](https://github.com/getarcaneapp/arcane/pull/2128) by @kmendell)
- proper back button logic for gitops syncs ([#2129](https://github.com/getarcaneapp/arcane/pull/2129) by @kmendell)
- consolidate dashboard into one api call, add missing indexes to database ([#2138](https://github.com/getarcaneapp/arcane/pull/2138) by @kmendell)
- add apple-touch-icon for iOS homescreen install ([#2140](https://github.com/getarcaneapp/arcane/pull/2140) by @NeurekaSoftware)
- add proxyconnect and lscr.io auth delegation to registry fallback ([#2141](https://github.com/getarcaneapp/arcane/pull/2141) by @jt196)
- respect light/dark theme in code editor ([#2145](https://github.com/getarcaneapp/arcane/pull/2145) by @GiulioSavini)
- mobile layout issues on the dashboard ([#2149](https://github.com/getarcaneapp/arcane/pull/2149) by @kmendell)
- cleanup log controls on mobile([c86fbe0](https://github.com/getarcaneapp/arcane/commit/c86fbe0148889fcbab06c4fb094336bbf81c8b93) by @kmendell)
- override browser autofill background color in dark mode ([#2152](https://github.com/getarcaneapp/arcane/pull/2152) by @GiulioSavini)
- PUID and PGID runtime identity for file ownership ([#2151](https://github.com/getarcaneapp/arcane/pull/2151) by @GiulioSavini)
- project save button not showing in tree view ([#2163](https://github.com/getarcaneapp/arcane/pull/2163) by @kmendell)
- show swarm cluster management if when swarm is disabled([b4b17ae](https://github.com/getarcaneapp/arcane/commit/b4b17aeb471e3c748a182755e7ed6cb21a585ad2) by @kmendell)
- skip Docker socket proxy container during auto-update ([#2176](https://github.com/getarcaneapp/arcane/pull/2176) by @GiulioSavini)
- decouple compose operations from HTTP request context ([#2177](https://github.com/getarcaneapp/arcane/pull/2177) by @GiulioSavini)
- prevent false WebSocket upgrade detection behind reverse proxies ([#2179](https://github.com/getarcaneapp/arcane/pull/2179) by @GiulioSavini)
- update com.docker.compose.image label when recreating container ([#2183](https://github.com/getarcaneapp/arcane/pull/2183) by @GiulioSavini)
- resolve image ref from containers when local image was pruned ([#2186](https://github.com/getarcaneapp/arcane/pull/2186) by @GiulioSavini)
- port view crashes on launch for missing index([bdbc2ff](https://github.com/getarcaneapp/arcane/commit/bdbc2ffee462ddccb42a32e6c64bbe9fedf945c2) by @kmendell)
- scrolling zoom and dragging not working on typology view([a89a163](https://github.com/getarcaneapp/arcane/commit/a89a16303693527005094192af0dc45ed043b7a1) by @kmendell)
- global env variables sync to remote environments ([#2191](https://github.com/getarcaneapp/arcane/pull/2191) by @GiulioSavini)
- project overview shows stale service count after compose edit ([#2193](https://github.com/getarcaneapp/arcane/pull/2193) by @GiulioSavini)
- expand env variables in compose include paths ([#2194](https://github.com/getarcaneapp/arcane/pull/2194) by @GiulioSavini)
- use actual container count for project status calculation ([#2196](https://github.com/getarcaneapp/arcane/pull/2196) by @GiulioSavini)
- exclude ignored vulnerabilities from dashboard action items count ([#2197](https://github.com/getarcaneapp/arcane/pull/2197) by @GiulioSavini)
- simplify YAML editor indentation to prevent excessive indent ([#2206](https://github.com/getarcaneapp/arcane/pull/2206) by @GiulioSavini)
- use opaque background for sheet content in light mode ([#2205](https://github.com/getarcaneapp/arcane/pull/2205) by @GiulioSavini)

### Performance improvements

- share websocket streams, cache settings reads, and parallelize auto-heal inspections ([#1957](https://github.com/getarcaneapp/arcane/pull/1957) by @kmendell)

### Dependencies

- bump google.golang.org/grpc from 1.79.2 to 1.79.3 in /backend in the go_modules group across 1 directory ([#2098](https://github.com/getarcaneapp/arcane/pull/2098) by @dependabot[bot])
- bump pnpm/action-setup from 4 to 5 ([#2104](https://github.com/getarcaneapp/arcane/pull/2104) by @dependabot[bot])
- bump svelte from 5.53.12 to 5.54.0 ([#2108](https://github.com/getarcaneapp/arcane/pull/2108) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.16.2 to 1.16.3 in /cli ([#2105](https://github.com/getarcaneapp/arcane/pull/2105) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.0 to 6.1.3 ([#2113](https://github.com/getarcaneapp/arcane/pull/2113) by @dependabot[bot])
- bump github.com/fatih/color from 1.18.0 to 1.19.0 in /cli ([#2107](https://github.com/getarcaneapp/arcane/pull/2107) by @dependabot[bot])
- bump github.com/docker/compose/v5 from 5.1.0 to 5.1.1 in /backend ([#2106](https://github.com/getarcaneapp/arcane/pull/2106) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.7 to 1.32.12 in /backend ([#2115](https://github.com/getarcaneapp/arcane/pull/2115) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.43.0 to 1.56.1 in /backend ([#2111](https://github.com/getarcaneapp/arcane/pull/2111) by @dependabot[bot])
- bump yaml from 2.8.2 to 2.8.3 in the npm_and_yarn group across 1 directory ([#2137](https://github.com/getarcaneapp/arcane/pull/2137) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr to v0.14.1([3dcb3b9](https://github.com/getarcaneapp/arcane/commit/3dcb3b991a5c0f85d7d92b0712c44fc9a1d25187) by @kmendell)
- bump github.com/docker/cli from 29.2.1+incompatible to 29.3.1+incompatible in /backend ([#2081](https://github.com/getarcaneapp/arcane/pull/2081) by @dependabot[bot])
- patch frontend dependencies([05f6a7d](https://github.com/getarcaneapp/arcane/commit/05f6a7dc12793060e92459a81b7d582fedead06e) by @kmendell)
- bump github.com/moby/buildkit to v0.28.1([df7b358](https://github.com/getarcaneapp/arcane/commit/df7b358c623e6ba7441300f5b60cb1e0106b9efb) by @kmendell)
- bump @tanstack/svelte-query from 6.1.7 to 6.1.10 ([#2159](https://github.com/getarcaneapp/arcane/pull/2159) by @dependabot[bot])
- bump @codemirror/lang-yaml from 6.1.2 to 6.1.3 ([#2156](https://github.com/getarcaneapp/arcane/pull/2156) by @dependabot[bot])
- bump svelte from 5.54.1 to 5.55.0 ([#2155](https://github.com/getarcaneapp/arcane/pull/2155) by @dependabot[bot])
- bump github.com/danielgtaylor/huma/v2 from 2.37.2 to 2.37.3 in /backend ([#2158](https://github.com/getarcaneapp/arcane/pull/2158) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/credentials from 1.19.12 to 1.19.13 in /backend ([#2162](https://github.com/getarcaneapp/arcane/pull/2162) by @dependabot[bot])
- bump @react-email/components from 1.0.9 to 1.0.10 ([#2160](https://github.com/getarcaneapp/arcane/pull/2160) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.12 to 1.32.13 in /backend ([#2161](https://github.com/getarcaneapp/arcane/pull/2161) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/service/ecr from 1.56.1 to 1.56.2 in /backend ([#2157](https://github.com/getarcaneapp/arcane/pull/2157) by @dependabot[bot])
- bump hadolint/hadolint-action from 2.1.0 to 3.3.0 ([#2169](https://github.com/getarcaneapp/arcane/pull/2169) by @dependabot[bot])
- bump github/codeql-action from 3 to 4 ([#2167](https://github.com/getarcaneapp/arcane/pull/2167) by @dependabot[bot])
- bump charm.land/bubbles/v2 from 2.0.0 to 2.1.0 in /cli ([#2166](https://github.com/getarcaneapp/arcane/pull/2166) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.16.3 to 1.16.4 in /cli ([#2168](https://github.com/getarcaneapp/arcane/pull/2168) by @dependabot[bot])
- bump axios from 1.13.6 to 1.14.0 ([#2172](https://github.com/getarcaneapp/arcane/pull/2172) by @dependabot[bot])
- bump github.com/go-git/go-git/v5 from 5.17.0 to 5.17.1 in /backend in the go_modules group across 1 directory ([#2195](https://github.com/getarcaneapp/arcane/pull/2195) by @dependabot[bot])
- bump github.com/compose-spec/compose-go/v2 from 2.10.1 to 2.10.2 in /backend ([#2213](https://github.com/getarcaneapp/arcane/pull/2213) by @dependabot[bot])
- bump @tanstack/svelte-query from 6.1.10 to 6.1.13 ([#2222](https://github.com/getarcaneapp/arcane/pull/2222) by @dependabot[bot])
- bump compose-go to 2.10.2 in types and cli([8950549](https://github.com/getarcaneapp/arcane/commit/895054915a43db8b457ae797aacf518daf9f2f6f) by @kmendell)
- bump github.com/moby/moby/api from 1.54.0 to 1.54.1 in /backend ([#2217](https://github.com/getarcaneapp/arcane/pull/2217) by @dependabot[bot])
- bump github.com/moby/moby/client from 0.3.0 to 0.4.0 in /types ([#2210](https://github.com/getarcaneapp/arcane/pull/2210) by @dependabot[bot])
- bump github.com/mattn/go-runewidth from 0.0.21 to 0.0.22 in /cli ([#2209](https://github.com/getarcaneapp/arcane/pull/2209) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.14.1 to 0.14.3 in /backend ([#2215](https://github.com/getarcaneapp/arcane/pull/2215) by @dependabot[bot])
- bump github.com/go-git/go-git/v5 from 5.17.1 to 5.17.2 in /backend ([#2214](https://github.com/getarcaneapp/arcane/pull/2214) by @dependabot[bot])
- bump github.com/aws/aws-sdk-go-v2/config from 1.32.13 to 1.32.14 in /backend ([#2221](https://github.com/getarcaneapp/arcane/pull/2221) by @dependabot[bot])
- bump @uiw/codemirror-themes from 4.25.8 to 4.25.9 ([#2218](https://github.com/getarcaneapp/arcane/pull/2218) by @dependabot[bot])

### Other

- update next image build with depot token([8ab367f](https://github.com/getarcaneapp/arcane/commit/8ab367f815fc5a2cd46928d1d963cde0ce2c34c6) by @kmendell)
- move internal utils to public pkg directory ([#2083](https://github.com/getarcaneapp/arcane/pull/2083) by @kmendell)
- update some pages for better svelte reactivity ([#2121](https://github.com/getarcaneapp/arcane/pull/2121) by @kmendell)
- pin go-releaser action([928dc18](https://github.com/getarcaneapp/arcane/commit/928dc18b67adeb32876ca5755e77d671e262c7d3) by @kmendell)
- run next workflow on depot ci([f89a46b](https://github.com/getarcaneapp/arcane/commit/f89a46bb4653e62241b9e220dc73182e7c584a3f) by @kmendell)
- only next workflow on github non-org branches([3dd19c6](https://github.com/getarcaneapp/arcane/commit/3dd19c64538f6e41bad35cbec729e48e97828f80) by @kmendell)
- run goreleaser in verbose mode([93c5985](https://github.com/getarcaneapp/arcane/commit/93c598517797c79a6a2f59b95b01616671d7fa46) by @kmendell)
- debug PATH in ci([b8c4280](https://github.com/getarcaneapp/arcane/commit/b8c42808b057f958b4dd3f1cebb811d4cc810a06) by @kmendell)
- use different install of just([f6ab2dc](https://github.com/getarcaneapp/arcane/commit/f6ab2dc6e057cdcce895ad9d6e9b1755c545745a) by @kmendell)
- move pwa images to be embeded in the backend ([#2147](https://github.com/getarcaneapp/arcane/pull/2147) by @kmendell)
- use go-digest library for better digest management ([#2164](https://github.com/getarcaneapp/arcane/pull/2164) by @kmendell)
- replace axios with ky.js ([#2199](https://github.com/getarcaneapp/arcane/pull/2199) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.16.4...v1.17.0

## v1.16.4

### Bug fixes

- pin and enforce trivy scanner digest([7975270](https://github.com/getarcaneapp/arcane/commit/7975270059a36e40eb6a2a7fc1d7203f90198bf4) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.16.3...v1.16.4

## v1.16.3

### Bug fixes

- docker container creation on api 1.44 attach primary network then remaining networks ([#2053](https://github.com/getarcaneapp/arcane/pull/2053) by @kmendell)
- add configurable security options for trivy scans ([#2072](https://github.com/getarcaneapp/arcane/pull/2072) by @kmendell)
- allow configuring whether to prune trivy cache or not ([#2075](https://github.com/getarcaneapp/arcane/pull/2075) by @kmendell)
- use configured DOCKER_HOST for trivy containers ([#2076](https://github.com/getarcaneapp/arcane/pull/2076) by @kmendell)
- add missing arcane labels for auto updater ([#2079](https://github.com/getarcaneapp/arcane/pull/2079) by @kmendell)
- unable to edit env when synced from git ([#2069](https://github.com/getarcaneapp/arcane/pull/2069) by @kmendell)
- image update inspection fallback to manual vs using mobys distribution inspect ([#2080](https://github.com/getarcaneapp/arcane/pull/2080) by @kmendell)

### Dependencies

- bump charm.land/lipgloss/v2 from 2.0.0 to 2.0.2 in /cli ([#2056](https://github.com/getarcaneapp/arcane/pull/2056) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.13.2 to 0.14.0 in /backend ([#2057](https://github.com/getarcaneapp/arcane/pull/2057) by @dependabot[bot])
- bump golang.org/x/text from 0.34.0 to 0.35.0 in /backend ([#2058](https://github.com/getarcaneapp/arcane/pull/2058) by @dependabot[bot])
- bump golang.org/x/mod from 0.33.0 to 0.34.0 in /backend ([#2063](https://github.com/getarcaneapp/arcane/pull/2063) by @dependabot[bot])
- bump charm.land/bubbletea/v2 from 2.0.1 to 2.0.2 in /cli ([#2059](https://github.com/getarcaneapp/arcane/pull/2059) by @dependabot[bot])
- bump golang.org/x/crypto from 0.48.0 to 0.49.0 in /backend ([#2061](https://github.com/getarcaneapp/arcane/pull/2061) by @dependabot[bot])
- bump golang.org/x/net from 0.51.0 to 0.52.0 in /backend ([#2060](https://github.com/getarcaneapp/arcane/pull/2060) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.16.0 to 1.16.2 in /cli ([#2054](https://github.com/getarcaneapp/arcane/pull/2054) by @dependabot[bot])
- bump marocchino/sticky-pull-request-comment from 2 to 3 ([#2055](https://github.com/getarcaneapp/arcane/pull/2055) by @dependabot[bot])
- upgrade frontend deps([d83fb41](https://github.com/getarcaneapp/arcane/commit/d83fb41b7cde7675913693e6c77f63b6752485dd) by @kmendell)
- bump pnpm to v10.32.1([3b71e1b](https://github.com/getarcaneapp/arcane/commit/3b71e1b18e3e30760aba917e2e2f9f6af8a65bee) by @kmendell)
- bump @react-email/components from 1.0.8 to 1.0.9 ([#2064](https://github.com/getarcaneapp/arcane/pull/2064) by @dependabot[bot])

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.16.2...v1.16.3

## v1.16.2

### Bug fixes

- forward and validate origin header in websocket tunnel ([#2003](https://github.com/getarcaneapp/arcane/pull/2003) by @kmendell)
- containers on user created networks not restarted when updated ([#2006](https://github.com/getarcaneapp/arcane/pull/2006) by @kmendell)
- avoid restoring offline environment on app init ([#2011](https://github.com/getarcaneapp/arcane/pull/2011) by @timwedde)
- incorrect volume mount in agent snippets ([#2027](https://github.com/getarcaneapp/arcane/pull/2027) by @kmendell)
- strip `TE: trailers` header to prevent false grpc requests ([#2026](https://github.com/getarcaneapp/arcane/pull/2026) by @kmendell)
- allow yaml merge syntax ([#2033](https://github.com/getarcaneapp/arcane/pull/2033) by @kmendell)
- dialogs in light mode showing too dark([8a29abc](https://github.com/getarcaneapp/arcane/commit/8a29abc4364565e286b43e98c8e49bd079f8315e) by @kmendell)
- build workspace panels using incorrect colors([e46f445](https://github.com/getarcaneapp/arcane/commit/e46f445f5a80b106978ef9b0bbeddbd65094c56c) by @kmendell)
- analytics job managed interally without a fixed cron schedule ([#2028](https://github.com/getarcaneapp/arcane/pull/2028) by @kmendell)
- volume size usage not showing on docker api >1.52 ([#2037](https://github.com/getarcaneapp/arcane/pull/2037) by @kmendell)
- containers fail to start due to cgroup oci error ([#2039](https://github.com/getarcaneapp/arcane/pull/2039) by @kmendell)
- unable to create users with rfc compliant emails ([#2038](https://github.com/getarcaneapp/arcane/pull/2038) by @kmendell)
- incorrect ipv6 parsing on api responses ([#2040](https://github.com/getarcaneapp/arcane/pull/2040) by @kmendell)
- only allow deleting admins if more than one exists ([#2041](https://github.com/getarcaneapp/arcane/pull/2041) by @kmendell)
- use docker daemon backed trust store for registry operations ([#2042](https://github.com/getarcaneapp/arcane/pull/2042) by @kmendell)
- send all notifications from the manager, add environment info to notifications ([#2046](https://github.com/getarcaneapp/arcane/pull/2046) by @kmendell)
- containers grouped by projects split between pages ([#2049](https://github.com/getarcaneapp/arcane/pull/2049) by @kmendell)
- memory_unit json unmarshaling format error ([#2051](https://github.com/getarcaneapp/arcane/pull/2051) by @kmendell)

### Documentation

- Update SECURITY.md to include AI submission guidelines ([#2023](https://github.com/getarcaneapp/arcane/pull/2023) by @ben-kuhn)

### Dependencies

- bump github.com/mattn/go-runewidth from 0.0.20 to 0.0.21 in /cli ([#1997](https://github.com/getarcaneapp/arcane/pull/1997) by @dependabot[bot])
- bump golang.org/x/sync from 0.19.0 to 0.20.0 in /backend ([#2013](https://github.com/getarcaneapp/arcane/pull/2013) by @dependabot[bot])
- bump golang.org/x/oauth2 from 0.35.0 to 0.36.0 in /backend ([#2012](https://github.com/getarcaneapp/arcane/pull/2012) by @dependabot[bot])
- bump github.com/moby/buildkit from 0.27.1 to 0.28.0 in /backend ([#2014](https://github.com/getarcaneapp/arcane/pull/2014) by @dependabot[bot])
- bump svelte from 5.53.7 to 5.53.8 ([#2019](https://github.com/getarcaneapp/arcane/pull/2019) by @dependabot[bot])
- bump @uiw/codemirror-themes from 4.25.7 to 4.25.8 ([#2017](https://github.com/getarcaneapp/arcane/pull/2017) by @dependabot[bot])
- bump devalue to 5.6.4([2d97071](https://github.com/getarcaneapp/arcane/commit/2d9707173edd7b18f2b1a6c79698a339d5e8e8d3) by @kmendell)

### Other

- add 'poll' edge agent type and more reliable edge agent data ([#2008](https://github.com/getarcaneapp/arcane/pull/2008) by @kmendell)
- add pr quality action([d3de73a](https://github.com/getarcaneapp/arcane/commit/d3de73aed91afccc6e68c66d1365a29631141510) by @kmendell)
- add depot ci shadow workflows([52b6e94](https://github.com/getarcaneapp/arcane/commit/52b6e94a7bac7717b9c0cba12e828ed4f40f03b9) by @kmendell)
- depot ci update just install([6562ba5](https://github.com/getarcaneapp/arcane/commit/6562ba504aa8946076722150803f8c4ffd24ce2c) by @kmendell)
- update depot ci workflows([3ad8ae3](https://github.com/getarcaneapp/arcane/commit/3ad8ae3682ebcbf45c27816fb373ebe9b7895728) by @kmendell)
- remove depot shadow workflows([a5ef6e8](https://github.com/getarcaneapp/arcane/commit/a5ef6e822bad3eea7ba633544c3da53201ff900f) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.16.1...v1.16.2

## v1.16.1

### Bug fixes

- explicitly set docker api version based on daemon api version ([#1964](https://github.com/getarcaneapp/arcane/pull/1964) by @kmendell)
- dockerfile_inline builds not working from projects ([#1965](https://github.com/getarcaneapp/arcane/pull/1965) by @kmendell)
- allow rolling back migrations via ALLOW_DOWNGRADE env ([#1966](https://github.com/getarcaneapp/arcane/pull/1966) by @kmendell)
- allow remote git build contexts ([#1968](https://github.com/getarcaneapp/arcane/pull/1968) by @kmendell)
- env variables not resolving in volumes and labels ([#1970](https://github.com/getarcaneapp/arcane/pull/1970) by @nargotik)
- last used date not being updated for environment api keys([b1f3287](https://github.com/getarcaneapp/arcane/commit/b1f3287efb985f08f4e8dc3e131591486db713b3) by @kmendell)

### Dependencies

- bump github.com/go-git/go-git/v5 from 5.16.5 to 5.17.0 in /backend ([#1917](https://github.com/getarcaneapp/arcane/pull/1917) by @dependabot[bot])
- update frontend dependencies([a261df8](https://github.com/getarcaneapp/arcane/commit/a261df810ba33306b4c3fd6827047466a0a9462b) by @kmendell)
- bump docker/login-action from 3 to 4 ([#1972](https://github.com/getarcaneapp/arcane/pull/1972) by @dependabot[bot])
- bump docker/metadata-action from 5 to 6 ([#1973](https://github.com/getarcaneapp/arcane/pull/1973) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.26.1 to 4.26.2 in /backend ([#1976](https://github.com/getarcaneapp/arcane/pull/1976) by @dependabot[bot])
- bump github.com/gin-gonic/gin from 1.11.0 to 1.12.0 in /backend ([#1977](https://github.com/getarcaneapp/arcane/pull/1977) by @dependabot[bot])
- bump google.golang.org/grpc from 1.79.1 to 1.79.2 in /backend ([#1974](https://github.com/getarcaneapp/arcane/pull/1974) by @dependabot[bot])
- bump charm.land/bubbletea/v2 from 2.0.0 to 2.0.1 in /cli ([#1998](https://github.com/getarcaneapp/arcane/pull/1998) by @dependabot[bot])

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.16.0...v1.16.1

## v1.16.0

### New features

- add grpc support to edge agent tunnel ([#1730](https://github.com/getarcaneapp/arcane/pull/1730) by @kmendell)
- add auto-heal job to restart unhealthy containers ([#1780](https://github.com/getarcaneapp/arcane/pull/1780) by @garrett-edwards)
- editor enhancements, switch back to code mirror editor ([#1861](https://github.com/getarcaneapp/arcane/pull/1861) by @kmendell)
- updated dashboard layout with action items ([#1761](https://github.com/getarcaneapp/arcane/pull/1761) by @kmendell)
- support direct https setup via environment variables ([#1877](https://github.com/getarcaneapp/arcane/pull/1877) by @kmendell)
- selectable trivy container network ([#1896](https://github.com/getarcaneapp/arcane/pull/1896) by @kmendell)
- image build support ([#1687](https://github.com/getarcaneapp/arcane/pull/1687) by @kmendell)
- show template icons based on x-arcane labels ([#1933](https://github.com/getarcaneapp/arcane/pull/1933) by @kmendell)
- oled dark theme ([#1937](https://github.com/getarcaneapp/arcane/pull/1937) by @kmendell)
- configurable compose up button ([#1940](https://github.com/getarcaneapp/arcane/pull/1940) by @kmendell)
- persistent volume backup mount ([#1942](https://github.com/getarcaneapp/arcane/pull/1942) by @kmendell)
- add jwt refresh interval variable ([#1952](https://github.com/getarcaneapp/arcane/pull/1952) by @kmendell)

### CLI - New features

- implement missing cli commands (projects, jobs, containers, gitops) ([#1946](https://github.com/getarcaneapp/arcane/pull/1946) by @james-crowley)

### Bug fixes

- image pulls failing for certain public images ([#1855](https://github.com/getarcaneapp/arcane/pull/1855) by @kmendell)
- unable to update existing users usernames([5ab4294](https://github.com/getarcaneapp/arcane/commit/5ab4294895e7b2c6cb78c521150493f08c5e259a) by @kmendell)
- project folder not renamed when project name is updated ([#1858](https://github.com/getarcaneapp/arcane/pull/1858) by @kmendell)
- update compose schema detection to remove false positive secret detections ([#1876](https://github.com/getarcaneapp/arcane/pull/1876) by @kmendell)
- downloading files from volumes causes panic ([#1907](https://github.com/getarcaneapp/arcane/pull/1907) by @kmendell)
- vulnerability image filter only shows images on current page ([#1908](https://github.com/getarcaneapp/arcane/pull/1908) by @kmendell)
- edge agent status being incorrectly reported ([#1929](https://github.com/getarcaneapp/arcane/pull/1929) by @kmendell)
- disable cors on edge agent requests ([#1930](https://github.com/getarcaneapp/arcane/pull/1930) by @kmendell)
- Automatically Place API Key In New Env Run Command ([#1932](https://github.com/getarcaneapp/arcane/pull/1932) by @jasonlaguidice)
- project logs not streaming ([#1909](https://github.com/getarcaneapp/arcane/pull/1909) by @kmendell)
- tighten sidebar padding/margin values([44a56cf](https://github.com/getarcaneapp/arcane/commit/44a56cf64156a6369c8841573da7579171a865ad) by @kmendell)
- handle frontend errors better to reduce 500 error codes ([#1936](https://github.com/getarcaneapp/arcane/pull/1936) by @kmendell)
- unable to save project due to name normalization([3e31a19](https://github.com/getarcaneapp/arcane/commit/3e31a199a67be71763f0bc90afdcb1ac5b7ae621) by @kmendell)
- unable to save project due to env miss-validation([35e4366](https://github.com/getarcaneapp/arcane/commit/35e4366300451622b29694dd46518184149d35f9) by @kmendell)
- panic on image detail view([b455919](https://github.com/getarcaneapp/arcane/commit/b45591945527783287b310c53084af12f56c427b) by @kmendell)
- build workspace file upload mime type([4acc604](https://github.com/getarcaneapp/arcane/commit/4acc60448c11c94a7c1e8949909056c892fe5b4c) by @kmendell)
- incorrect containers showing on auto updater exlcude settings([5078e31](https://github.com/getarcaneapp/arcane/commit/5078e31daaa4c1e72a47c0ba3ffb6de333c2849a) by @kmendell)
- inconsistient behavior with pull and redeploy button via project table ([#1953](https://github.com/getarcaneapp/arcane/pull/1953) by @kmendell)
- add missing title to ntfy provider ([#1955](https://github.com/getarcaneapp/arcane/pull/1955) by @kmendell)

### Dependencies

- bump @sveltejs/kit from 2.49.5 to 2.53.0 ([#1841](https://github.com/getarcaneapp/arcane/pull/1841) by @dependabot[bot])
- bump prettier-plugin-svelte from 3.4.1 to 3.5.0 ([#1840](https://github.com/getarcaneapp/arcane/pull/1840) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.15.2 to 1.15.3 in /cli ([#1834](https://github.com/getarcaneapp/arcane/pull/1834) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.15.2 to 1.15.3 in /backend ([#1839](https://github.com/getarcaneapp/arcane/pull/1839) by @dependabot[bot])
- bump github.com/danielgtaylor/huma/v2 from 2.37.0 to 2.37.2 in /backend ([#1837](https://github.com/getarcaneapp/arcane/pull/1837) by @dependabot[bot])
- bump goreleaser/goreleaser-action from 6 to 7 ([#1867](https://github.com/getarcaneapp/arcane/pull/1867) by @dependabot[bot])
- bump google.golang.org/grpc from 1.78.0 to 1.79.1 in /backend ([#1868](https://github.com/getarcaneapp/arcane/pull/1868) by @dependabot[bot])
- bump svelte from 5.51.5 to 5.53.3 ([#1870](https://github.com/getarcaneapp/arcane/pull/1870) by @dependabot[bot])
- bump @react-email/components from 1.0.6 to 1.0.8 ([#1873](https://github.com/getarcaneapp/arcane/pull/1873) by @dependabot[bot])
- bump github.com/sigstore/sigstore from 1.10.0 to 1.10.4 in /backend in the go_modules group across 1 directory ([#1882](https://github.com/getarcaneapp/arcane/pull/1882) by @dependabot[bot])
- bump dependencies([59499ae](https://github.com/getarcaneapp/arcane/commit/59499aeccabf2e476ff727130dcd413afad93ee5) by @kmendell)
- bump pnpm to v10.30.2([495e519](https://github.com/getarcaneapp/arcane/commit/495e519fbf41f0041031c89e888d5e7815175f36) by @kmendell)
- bump actions/github-script from 7 to 8 ([#1883](https://github.com/getarcaneapp/arcane/pull/1883) by @dependabot[bot])
- bump @uiw/codemirror-themes from 4.25.4 to 4.25.5 ([#1919](https://github.com/getarcaneapp/arcane/pull/1919) by @dependabot[bot])
- bump svelte from 5.53.3 to 5.53.6 ([#1922](https://github.com/getarcaneapp/arcane/pull/1922) by @dependabot[bot])
- bump the go_modules group across 2 directories with 2 updates ([#1911](https://github.com/getarcaneapp/arcane/pull/1911) by @dependabot[bot])
- bump golang.org/x/net from 0.50.0 to 0.51.0 in /backend ([#1916](https://github.com/getarcaneapp/arcane/pull/1916) by @dependabot[bot])
- bump actions/upload-artifact from 6 to 7 ([#1915](https://github.com/getarcaneapp/arcane/pull/1915) by @dependabot[bot])
- bump actions/attest-build-provenance from 3 to 4 ([#1914](https://github.com/getarcaneapp/arcane/pull/1914) by @dependabot[bot])

### Other

- release next versions of the cli on homebrew([c752dce](https://github.com/getarcaneapp/arcane/commit/c752dce296d2923c30947b0b88b18d2b3a204db6) by @kmendell)
- revert next cli builds([b89fe2a](https://github.com/getarcaneapp/arcane/commit/b89fe2aaa625deba2da08b5d209bc5d8e5d796f9) by @kmendell)
- cli config rework and pagination tweaks ([#1854](https://github.com/getarcaneapp/arcane/pull/1854) by @kmendell)
- add armv7 platform to docker builds ([#1865](https://github.com/getarcaneapp/arcane/pull/1865) by @dampflok2000)
- migrate to moby dependencies ([#1878](https://github.com/getarcaneapp/arcane/pull/1878) by @kmendell)
- update cli layouts for help commands ([#1910](https://github.com/getarcaneapp/arcane/pull/1910) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.15.3...v1.16.0

## v1.15.3

### Bug fixes

- use cpuset instead of cpusnano on synology devices ([#1782](https://github.com/getarcaneapp/arcane/pull/1782) by @kmendell)
- clear image update records by image ID not just repo/tag ([#1809](https://github.com/getarcaneapp/arcane/pull/1809) by @kmendell)
- clear update records by image ID and fail closed on used-image discovery errors ([#1810](https://github.com/getarcaneapp/arcane/pull/1810) by @kmendell)
- bound environment health sync concurrency and prevent overlapping runs ([#1813](https://github.com/getarcaneapp/arcane/pull/1813) by @kmendell)
- track active updates in status maps and bound error-event logging path ([#1817](https://github.com/getarcaneapp/arcane/pull/1817) by @kmendell)
- dont force pull images on project start and respect pull policy ([#1820](https://github.com/getarcaneapp/arcane/pull/1820) by @kmendell)
- registry syncing to environments not running on initially pairing ([#1822](https://github.com/getarcaneapp/arcane/pull/1822) by @kmendell)
- limit container create options based on docker api ([#1823](https://github.com/getarcaneapp/arcane/pull/1823) by @kmendell)

### Performance improvements

- improve performance of image update, prune, and vuln actions ([#1808](https://github.com/getarcaneapp/arcane/pull/1808) by @kmendell)
- remove N+1 project service calls in used-image collection ([#1811](https://github.com/getarcaneapp/arcane/pull/1811) by @kmendell)
- reduce restart planning API calls by deferring container inspect ([#1812](https://github.com/getarcaneapp/arcane/pull/1812) by @kmendell)
- fetch vulnerability summaries only for paginated image results ([#1814](https://github.com/getarcaneapp/arcane/pull/1814) by @kmendell)
- replace nested usage enrichment loop with map lookup ([#1815](https://github.com/getarcaneapp/arcane/pull/1815) by @kmendell)
- prefilter list-all scans and inline ignored vuln filtering ([#1816](https://github.com/getarcaneapp/arcane/pull/1816) by @kmendell)

### Dependencies

- bump github.com/getarcaneapp/arcane/types from 0.0.0-20260209233421-0952125a149f to 1.15.2 in /backend ([#1800](https://github.com/getarcaneapp/arcane/pull/1800) by @dependabot[bot])
- bump github.com/getarcaneapp/arcane/types from 1.15.0 to 1.15.2 in /cli ([#1796](https://github.com/getarcaneapp/arcane/pull/1796) by @dependabot[bot])
- bump golang.org/x/net from 0.49.0 to 0.50.0 in /backend ([#1797](https://github.com/getarcaneapp/arcane/pull/1797) by @dependabot[bot])
- bump github.com/lmittmann/tint from 1.1.2 to 1.1.3 in /backend ([#1801](https://github.com/getarcaneapp/arcane/pull/1801) by @dependabot[bot])
- bump github.com/mattn/go-runewidth from 0.0.19 to 0.0.20 in /cli ([#1798](https://github.com/getarcaneapp/arcane/pull/1798) by @dependabot[bot])
- bump github.com/danielgtaylor/huma/v2 from 2.35.0 to 2.36.0 in /backend ([#1799](https://github.com/getarcaneapp/arcane/pull/1799) by @dependabot[bot])
- bump svelte from 5.51.0 to 5.51.5 in the npm_and_yarn group across 1 directory ([#1805](https://github.com/getarcaneapp/arcane/pull/1805) by @dependabot[bot])

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.15.2...v1.15.3

## v1.15.2

### Bug fixes

- git test connection not using default branch ([#1766](https://github.com/getarcaneapp/arcane/pull/1766) by @kmendell)
- missing settings making env settings not able to be saved ([#1775](https://github.com/getarcaneapp/arcane/pull/1775) by @kmendell)
- change notification logs to TEXT instead of VARCHAR(255) ([#1779](https://github.com/getarcaneapp/arcane/pull/1779) by @kmendell)
- allow trivy container limits to be configured ([#1778](https://github.com/getarcaneapp/arcane/pull/1778) by @kmendell)
- convert cron expressions from utc into TZ var timezone ([#1781](https://github.com/getarcaneapp/arcane/pull/1781) by @kmendell)
- image size mismatch on details page ([#1790](https://github.com/getarcaneapp/arcane/pull/1790) by @kmendell)
- use non-http context for jobs ([#1770](https://github.com/getarcaneapp/arcane/pull/1770) by @kmendell)
- silently refresh token on version mismatch instead of forcing logout ([#1791](https://github.com/getarcaneapp/arcane/pull/1791) by @kmendell)
- image counts are incorrectly calculated ([#1760](https://github.com/getarcaneapp/arcane/pull/1760) by @kmendell)

### Dependencies

- bump pnpm to v10.30([e24173a](https://github.com/getarcaneapp/arcane/commit/e24173a9ba901177b2ab1b49df48db62dc6be347) by @kmendell)
- require ajv 8.18.0 or higher([27b3cdb](https://github.com/getarcaneapp/arcane/commit/27b3cdbb98e3ffbba959faf2e92c149efdb1704f) by @kmendell)

### Other

- add logging for docker api versions([83c15a1](https://github.com/getarcaneapp/arcane/commit/83c15a1064e5a3348bb72fdd024483c9adaf4ae7) by @kmendell)
- update pointer calls to use new() ([#1722](https://github.com/getarcaneapp/arcane/pull/1722) by @kmendell)
- modernize backend code ([#1793](https://github.com/getarcaneapp/arcane/pull/1793) by @kmendell)
- modernize cli and types code([bb2ae34](https://github.com/getarcaneapp/arcane/commit/bb2ae3483d2152053b1168a0f9370bbef5c5d38f) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.15.1...v1.15.2

## v1.15.1

### Bug fixes

- unable to upload files to volume browser([a13dd4b](https://github.com/getarcaneapp/arcane/commit/a13dd4b1e52f171e9c7e556b84802fa7b53c15b2) by @kmendell)
- environment settings not saving([87d6af2](https://github.com/getarcaneapp/arcane/commit/87d6af2de3440c02681405a030f1393de8a648a0) by @kmendell)
- add podman-compose file support ([#1728](https://github.com/getarcaneapp/arcane/pull/1728) by @bastiengrignon)
- add language and theme selector to appearance settings([9697323](https://github.com/getarcaneapp/arcane/commit/9697323034915d48181f7664f0e5d232d5483f4d) by @kmendell)
- add option for trivy scan timeout ([#1749](https://github.com/getarcaneapp/arcane/pull/1749) by @kmendell)
- use temp file for trivy output ([#1751](https://github.com/getarcaneapp/arcane/pull/1751) by @kmendell)
- incorrect markdown format for telegram([d56c2b7](https://github.com/getarcaneapp/arcane/commit/d56c2b7e8044a448b190eb5f3157f07a2abc898d) by @kmendell)
- hide internal volumes for backups and volume browser ([#1755](https://github.com/getarcaneapp/arcane/pull/1755) by @kmendell)
- git sync counts only showing paginated values([be8b99b](https://github.com/getarcaneapp/arcane/commit/be8b99b220130f9078583927f1645a8053e04dce) by @kmendell)

### Dependencies

- bump github.com/getarcaneapp/arcane/types from 0.0.0-20260110011808-8759100aa57c to 1.15.0 in /cli ([#1740](https://github.com/getarcaneapp/arcane/pull/1740) by @dependabot[bot])
- bump svelte from 5.50.0 to 5.51.0 ([#1745](https://github.com/getarcaneapp/arcane/pull/1745) by @dependabot[bot])
- bump golang.org/x/oauth2 from 0.34.0 to 0.35.0 in /backend ([#1734](https://github.com/getarcaneapp/arcane/pull/1734) by @dependabot[bot])
- bump golang.org/x/text from 0.33.0 to 0.34.0 in /backend ([#1738](https://github.com/getarcaneapp/arcane/pull/1738) by @dependabot[bot])
- bump golang.org/x/crypto from 0.47.0 to 0.48.0 in /backend ([#1735](https://github.com/getarcaneapp/arcane/pull/1735) by @dependabot[bot])
- bump golang.org/x/mod from 0.32.0 to 0.33.0 in /backend ([#1736](https://github.com/getarcaneapp/arcane/pull/1736) by @dependabot[bot])
- bump github.com/samber/slog-gin from 1.20.1 to 1.21.0 in /backend ([#1733](https://github.com/getarcaneapp/arcane/pull/1733) by @dependabot[bot])
- bump github.com/charmbracelet/bubbletea from 1.3.4 to 1.3.10 in /cli ([#1737](https://github.com/getarcaneapp/arcane/pull/1737) by @dependabot[bot])
- bump github.com/charmbracelet/bubbles from 0.21.0 to 1.0.0 in /cli ([#1741](https://github.com/getarcaneapp/arcane/pull/1741) by @dependabot[bot])

### Other

- remove bytes package for manual util ([#1752](https://github.com/getarcaneapp/arcane/pull/1752) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.15.0...v1.15.1

## v1.15.0

### New features

- sync .env files from git repositories ([#1632](https://github.com/getarcaneapp/arcane/pull/1632) by @Icehunter)
- updated table UX, additional 'all' rows option ([#1547](https://github.com/getarcaneapp/arcane/pull/1547) by @cabaucom376)
- container image vulnerability scanning ([#1657](https://github.com/getarcaneapp/arcane/pull/1657) by @kmendell)
- implement container exclusion and prune notifications([#1635](https://github.com/getarcaneapp/arcane/pull/1635) by @spupuz)
- allow configurable LISTEN address ([#1685](https://github.com/getarcaneapp/arcane/pull/1685) by @kmendell)
- add support for Matrix notifications ([#1679](https://github.com/getarcaneapp/arcane/pull/1679) by @singularity0821)
- inline container exclusion list ([#1693](https://github.com/getarcaneapp/arcane/pull/1693) by @spupuz)
- auto-login for specific use-cases (via buildables) ([#1556](https://github.com/getarcaneapp/arcane/pull/1556) by @Nightbr)
- show projects and containers used by images column ([#1715](https://github.com/getarcaneapp/arcane/pull/1715) by @kmendell)
- move port mappings to networks tab for container details ([#1723](https://github.com/getarcaneapp/arcane/pull/1723) by @kmendell)

### CLI - New features

- switch username and password login to OIDC device code ([#1682](https://github.com/getarcaneapp/arcane/pull/1682) by @kmendell)
- allow resource actions by name instead of just id ([#1683](https://github.com/getarcaneapp/arcane/pull/1683) by @kmendell)
- consolidate cli commands ([#1688](https://github.com/getarcaneapp/arcane/pull/1688) by @kmendell)

### Bug fixes

- ssh git repos commit hash links incorrect ([#1643](https://github.com/getarcaneapp/arcane/pull/1643) by @kmendell)
- x-arcane metadata not allowing variable interpolation ([#1654](https://github.com/getarcaneapp/arcane/pull/1654) by @kmendell)
- inject agent token headers in edge tunnel proxy path ([#1680](https://github.com/getarcaneapp/arcane/pull/1680) by @dathtd119)
- abnormal cpu load climbing over time ([#1652](https://github.com/getarcaneapp/arcane/pull/1652) by @kmendell)
- adjust database connection pool settings ([#1690](https://github.com/getarcaneapp/arcane/pull/1690) by @user00265)
- scan all vulnerabilities causing lag/freezing ([#1694](https://github.com/getarcaneapp/arcane/pull/1694) by @kmendell)
- only send prune summary when resources are pruned ([#1703](https://github.com/getarcaneapp/arcane/pull/1703) by @kmendell)
- incorrect events api being used in frontend([e727a83](https://github.com/getarcaneapp/arcane/commit/e727a8332cd61483b659da7285b16828b28edc00) by @kmendell)
- OIDC_ENABLED=false not disabling frontend switch ([#1719](https://github.com/getarcaneapp/arcane/pull/1719) by @kmendell)
- table sorting not persisting across reloads ([#1721](https://github.com/getarcaneapp/arcane/pull/1721) by @kmendell)
- mobile project layout cramped([c03ed96](https://github.com/getarcaneapp/arcane/commit/c03ed96c7bf9f9b46f1c652654048b4691d36cb3) by @kmendell)

### Dependencies

- bump svelte from 5.46.4 to 5.50.0 ([#1673](https://github.com/getarcaneapp/arcane/pull/1673) by @dependabot[bot])
- bump github.com/shirou/gopsutil/v4 from 4.25.12 to 4.26.1 in /backend ([#1672](https://github.com/getarcaneapp/arcane/pull/1672) by @dependabot[bot])
- bump go.podman.io/image/v5 from 5.38.0 to 5.39.1 in /backend ([#1668](https://github.com/getarcaneapp/arcane/pull/1668) by @dependabot[bot])
- bump shiki from 3.21.0 to 3.22.0 ([#1676](https://github.com/getarcaneapp/arcane/pull/1676) by @dependabot[bot])
- bump github.com/samber/slog-gin from 1.19.1 to 1.20.1 in /backend ([#1670](https://github.com/getarcaneapp/arcane/pull/1670) by @dependabot[bot])
- bump github.com/nicholas-fedor/shoutrrr from 0.13.1 to 0.13.2 in /backend ([#1669](https://github.com/getarcaneapp/arcane/pull/1669) by @dependabot[bot])
- bump pnpm to 10.29.1([ba6eca5](https://github.com/getarcaneapp/arcane/commit/ba6eca5dd3ccc225a73ecf2d45c66a34fecb85f7) by @kmendell)
- bump github.com/go-git/go-git/v5 from 5.16.4 to 5.16.5 in /backend in the go_modules group across 1 directory ([#1701](https://github.com/getarcaneapp/arcane/pull/1701) by @dependabot[bot])
- bump axios from 1.13.4 to 1.13.5 in the npm_and_yarn group across 1 directory ([#1702](https://github.com/getarcaneapp/arcane/pull/1702) by @dependabot[bot])
- update go to v1.26.0([c7d6ff3](https://github.com/getarcaneapp/arcane/commit/c7d6ff381a1c724379300eb07910f3e64e0d5daf) by @kmendell)
- update dockerfiles go version to v1.26.0([d96810e](https://github.com/getarcaneapp/arcane/commit/d96810ef479388272d36d43782cfba669ce78145) by @kmendell)
- bump pnpm to 10.29.3([8201c31](https://github.com/getarcaneapp/arcane/commit/8201c3196dd34be0357fa10133fab17b01c36f82) by @kmendell)

### Other

- move all repo scripts to `just` over pnpm ([#1630](https://github.com/getarcaneapp/arcane/pull/1630) by @kmendell)
- send vulnerability summary instead of individual([0355dc0](https://github.com/getarcaneapp/arcane/commit/0355dc0cc00158ed59bddd80afd501650483d55c) by @kmendell)
- consolidate notification provider forms ([#1704](https://github.com/getarcaneapp/arcane/pull/1704) by @kmendell)
- move frontend api calls to use tanstack query ([#1710](https://github.com/getarcaneapp/arcane/pull/1710) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.14.1...v1.15.0

## v1.14.1

### Bug fixes

- incorrect backgrounds on lightmode ui elements([635e5d0](https://github.com/getarcaneapp/arcane/commit/635e5d0e5f98b0b7001ee2bac51dac155ac3a9dd) by @kmendell)
- align view options dropdown to right side([adac953](https://github.com/getarcaneapp/arcane/commit/adac953ec3853482f8e6ec0ad128792ff6a9e68f) by @kmendell)
- duplicated project/container logs when refreshing log viewer ([#1620](https://github.com/getarcaneapp/arcane/pull/1620) by @kmendell)
- unable to save oidc auto redirect setting([889fb65](https://github.com/getarcaneapp/arcane/commit/889fb65b79a61c3b101e5ea02bd7c089b16b4b00) by @kmendell)
- allow enabling and disabling keyboard shortcuts ([#1623](https://github.com/getarcaneapp/arcane/pull/1623) by @kmendell)
- keyboard shortcuts dont work for non qwerty layouts ([#1624](https://github.com/getarcaneapp/arcane/pull/1624) by @kmendell)
- sync timeout settings to all environments ([#1628](https://github.com/getarcaneapp/arcane/pull/1628) by @kmendell)

### Dependencies

- bump react-dom from 19.2.3 to 19.2.4 ([#1605](https://github.com/getarcaneapp/arcane/pull/1605) by @dependabot[bot])

### Other

- shortcuts into tooltips ([#1621](https://github.com/getarcaneapp/arcane/pull/1621) by @cabaucom376)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.14.0...v1.14.1

## v1.14.0

### New features

- make glass ui the default theme and ui ([#1518](https://github.com/getarcaneapp/arcane/pull/1518) by @kmendell)
- arcane-cli device code authentication ([#1521](https://github.com/getarcaneapp/arcane/pull/1521) by @kmendell)
- add OIDC auto redirect to provider setting ([#1522](https://github.com/getarcaneapp/arcane/pull/1522) by @Dimariqe)
- add pushover notifcation provider ([#1516](https://github.com/getarcaneapp/arcane/pull/1516) by @kmendell)
- self update button in mobile sheet ([#1543](https://github.com/getarcaneapp/arcane/pull/1543) by @cabaucom376)
- edge based agent with connection to manager ([#1538](https://github.com/getarcaneapp/arcane/pull/1538) by @kmendell)
- refactored job schedules page ([#1545](https://github.com/getarcaneapp/arcane/pull/1545) by @kmendell)
- arcane specific labels for icons and custom urls ([#1561](https://github.com/getarcaneapp/arcane/pull/1561) by @kmendell)
- allow defining oidc provider name and logo ([#1579](https://github.com/getarcaneapp/arcane/pull/1579) by @kmendell)
- sidebar keyboard shortcuts for easier and quicker navigation ([#1587](https://github.com/getarcaneapp/arcane/pull/1587) by @kmendell)
- gotfy notifcation provider ([#1588](https://github.com/getarcaneapp/arcane/pull/1588) by @kmendell)
- AMD GPU Monitoring support ([#1593](https://github.com/getarcaneapp/arcane/pull/1593) by @mrtimothyduong)
- volume browsing and backups ([#1591](https://github.com/getarcaneapp/arcane/pull/1591) by @kmendell)

### Bug fixes

- font antialiasing causing blurriness([2bcb2e2](https://github.com/getarcaneapp/arcane/commit/2bcb2e2475fbf9b101b4e7adbb62303bf914fd39) by @kmendell)
- allow job schedules to be changed per environment ([#1577](https://github.com/getarcaneapp/arcane/pull/1577) by @kmendell)
- pre-mature pull completed message in popover ([#1580](https://github.com/getarcaneapp/arcane/pull/1580) by @kmendell)
- spinner not centered on oidc callback page ([#1585](https://github.com/getarcaneapp/arcane/pull/1585) by @kmendell)
- oidc validation missing fields making it unable to save ([#1586](https://github.com/getarcaneapp/arcane/pull/1586) by @kmendell)
- resource overview icons mismatching colors([76ccce2](https://github.com/getarcaneapp/arcane/commit/76ccce2301b47f99b97115c24eb2abf35a19aa08) by @kmendell)
- notification provider tab-bar unable to scroll on mobile([68f59c9](https://github.com/getarcaneapp/arcane/commit/68f59c9d986972e877be2b9c9b44225443a5788c) by @kmendell)
- certain jobs not being adding to job scheduler ([#1612](https://github.com/getarcaneapp/arcane/pull/1612) by @kmendell)
- projects retain gitManagedBy after the git sync is removed ([#1613](https://github.com/getarcaneapp/arcane/pull/1613) by @kmendell)
- container exec sessions not being cleaned up after websockets close ([#1614](https://github.com/getarcaneapp/arcane/pull/1614) by @kmendell)
- mismatched memory counts based on cached memory ([#1615](https://github.com/getarcaneapp/arcane/pull/1615) by @kmendell)
- show more detailed error message for analytics heartbeat([fe00264](https://github.com/getarcaneapp/arcane/commit/fe00264d7891679bd17925cf9dbdedc142d8576d) by @kmendell)

### Dependencies

- update github.com/docker/compose/v5 to v5.0.2([e4f3a16](https://github.com/getarcaneapp/arcane/commit/e4f3a16cb1da637bf97eae0f4b2c8655a6f072b7) by @kmendell)
- bump github.com/danielgtaylor/huma/v2 from 2.34.2 to 2.35.0 in /backend ([#1568](https://github.com/getarcaneapp/arcane/pull/1568) by @dependabot[bot])
- bump @react-email/components from 1.0.4 to 1.0.6 ([#1569](https://github.com/getarcaneapp/arcane/pull/1569) by @dependabot[bot])
- bump axios from 1.13.2 to 1.13.4 ([#1607](https://github.com/getarcaneapp/arcane/pull/1607) by @dependabot[bot])
- bump github.com/golang-jwt/jwt/v5 from 5.3.0 to 5.3.1 in /backend ([#1606](https://github.com/getarcaneapp/arcane/pull/1606) by @dependabot[bot])

### Other

- upload test results to codecov([ab43775](https://github.com/getarcaneapp/arcane/commit/ab437757030821e0e4b4ca77b775ac2226adb2f5) by @kmendell)
- cron based job scheduler ([#1501](https://github.com/getarcaneapp/arcane/pull/1501) by @kmendell)
- use correct go version([a6f738a](https://github.com/getarcaneapp/arcane/commit/a6f738a734198c6a1b7affbd58cef1b364ed23cc) by @kmendell)
- use correct go version path([fd4ac5f](https://github.com/getarcaneapp/arcane/commit/fd4ac5fa2aabf3b33567e759d9fa6a45fb92e847) by @kmendell)
- next builds produce 3 tags next, next-static, and next-distroless([849700f](https://github.com/getarcaneapp/arcane/commit/849700f2a42669b7665fe0c1ea5a92b754b5234b) by @kmendell)
- cleanup release workflows([7ee1c44](https://github.com/getarcaneapp/arcane/commit/7ee1c44d102626c99780bd562dbededb5243ae12) by @kmendell)
- update analytics job to send manager or agent server type([f2cfe0f](https://github.com/getarcaneapp/arcane/commit/f2cfe0fa7939ab34e62b6b57c4cf017104891488) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.13.2...v1.14.0

## v1.13.2

### Backend - Bug fixes

- apply auth check before proxying request to environments ([#1532](https://github.com/getarcaneapp/arcane/pull/1532) by @kmendell)
- allow HTTP_PROXY and HTTPS_PROXY environment variables ([#1534](https://github.com/getarcaneapp/arcane/pull/1534) by @kmendell)
- use image pull timeout for project pull ([#1533](https://github.com/getarcaneapp/arcane/pull/1533) by @kmendell)
- update color of port badge to be more distinguishable([b0e8b54](https://github.com/getarcaneapp/arcane/commit/b0e8b54ec7c416ef089476106f23c365a74724cd) by @kmendell)

### Dependencies

- bump go version to 1.25.6([501baaf](https://github.com/getarcaneapp/arcane/commit/501baaf7708e8fc83b030650abd04919880da2e4) by @kmendell)
- bump pnpm to 10.28.1([c5ef93e](https://github.com/getarcaneapp/arcane/commit/c5ef93e54db76e44b932953af9f8303868fb52c0) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.13.1...v1.13.2

## v1.13.1

### Backend - Bug fixes

- ability to resize editor panels horizontally ([#1500](https://github.com/getarcaneapp/arcane/pull/1500) by @kmendell)
- allow oidc endpoints to be defined manually ([#1510](https://github.com/getarcaneapp/arcane/pull/1510) by @kmendell)
- remove file line from db debug logs([fbe204c](https://github.com/getarcaneapp/arcane/commit/fbe204c5ce919282a65313cfc0c889b763eebd64) by @kmendell)
- self update binary path for remote envrionments([974c675](https://github.com/getarcaneapp/arcane/commit/974c675550a0d5408f662d13fe3f8b07edb2267e) by @kmendell)
- generic webhooks do not allow ports ([#1517](https://github.com/getarcaneapp/arcane/pull/1517) by @kmendell)
- logo color not applying on refreshes([fe53985](https://github.com/getarcaneapp/arcane/commit/fe539851d621a35c1ebaa08217151e65bbaae64c) by @kmendell)

### Dependencies

- bump @sveltejs/kit from 2.49.4 to 2.49.5 in the npm_and_yarn group across 1 directory ([#1492](https://github.com/getarcaneapp/arcane/pull/1492) by @dependabot[bot])
- bump svelte from 5.46.3 to 5.46.4 in the npm_and_yarn group across 1 directory ([#1494](https://github.com/getarcaneapp/arcane/pull/1494) by @dependabot[bot])
- bump devalue to 5.6.2([315b459](https://github.com/getarcaneapp/arcane/commit/315b4595c5239bd14e66d0e5ed394cb2a54aa3f4) by @kmendell)
- bump prettier from 3.7.4 to 3.8.0 ([#1507](https://github.com/getarcaneapp/arcane/pull/1507) by @dependabot[bot])
- bump github.com/danielgtaylor/huma/v2 from 2.34.1 to 2.34.2 in /backend ([#1504](https://github.com/getarcaneapp/arcane/pull/1504) by @dependabot[bot])
- bump github.com/sirupsen/logrus from 1.9.3 to 1.9.4 in /cli ([#1503](https://github.com/getarcaneapp/arcane/pull/1503) by @dependabot[bot])

### Other

- fix context patterns through codebase ([#1450](https://github.com/getarcaneapp/arcane/pull/1450) by @kmendell)
- cleanup unused setting key/values on startup ([#1519](https://github.com/getarcaneapp/arcane/pull/1519) by @kmendell)
- run workflows on release/\*\* branches([4ac7e3e](https://github.com/getarcaneapp/arcane/commit/4ac7e3ea614966747064d0610434039a30056bbc) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.13.0...v1.13.1

## v1.13.0

### Backend - New features

- allow sensitive env variables to be read from \_FILE ([#1423](https://github.com/getarcaneapp/arcane/pull/1423) by @kmendell)
- add JSON parsing and structured log display functionality ([#1463](https://github.com/getarcaneapp/arcane/pull/1463) by @FusionStreak)
- use shoutrrr for notifications (apprise deprecated) ([#1424](https://github.com/getarcaneapp/arcane/pull/1424) by @kmendell)
- bulk actions for containers and projects ([#1466](https://github.com/getarcaneapp/arcane/pull/1466) by @kmendell)
- auto-prune/prune scheduler job ([#1467](https://github.com/getarcaneapp/arcane/pull/1467) by @kmendell)
- project status filter selector ([#1484](https://github.com/getarcaneapp/arcane/pull/1484) by @kmendell)

### Backend - Bug fixes

- add option for ssh host key verification and known hosts ([#1443](https://github.com/getarcaneapp/arcane/pull/1443) by @kmendell)
- network overview not reload with new data([c6bbbc7](https://github.com/getarcaneapp/arcane/commit/c6bbbc781e297bdb0711d2042263f1c59ec18526) by @kmendell)
- git sync interval incorrect ([#1446](https://github.com/getarcaneapp/arcane/pull/1446) by @kmendell)
- oidc insecure tls not working for self signed CA ([#1448](https://github.com/getarcaneapp/arcane/pull/1448) by @kmendell)
- remove updater lifecycle hooks ([#1468](https://github.com/getarcaneapp/arcane/pull/1468) by @kmendell)
- margin not being applied on resource pages([dc10a3c](https://github.com/getarcaneapp/arcane/commit/dc10a3c3fd9d7fbfd5e317025afd3c18d50a48de) by @kmendell)
- unable to save env in git synced project ([#1471](https://github.com/getarcaneapp/arcane/pull/1471) by @kmendell)
- invalid api input for container creation ([#1483](https://github.com/getarcaneapp/arcane/pull/1483) by @kmendell)

### Dependencies

- bump @shikijs/monaco from 3.20.0 to 3.21.0 ([#1432](https://github.com/getarcaneapp/arcane/pull/1432) by @dependabot[bot])
- bump @react-email/components from 1.0.3 to 1.0.4 ([#1431](https://github.com/getarcaneapp/arcane/pull/1431) by @dependabot[bot])
- bump golang.org/x/term from 0.38.0 to 0.39.0 in /cli ([#1425](https://github.com/getarcaneapp/arcane/pull/1425) by @dependabot[bot])
- bump golang.org/x/text from 0.32.0 to 0.33.0 in /backend ([#1426](https://github.com/getarcaneapp/arcane/pull/1426) by @dependabot[bot])
- bump golang.org/x/mod from 0.31.0 to 0.32.0 in /backend ([#1429](https://github.com/getarcaneapp/arcane/pull/1429) by @dependabot[bot])
- bump github.com/goccy/go-yaml from 1.19.1 to 1.19.2 in /backend ([#1428](https://github.com/getarcaneapp/arcane/pull/1428) by @dependabot[bot])
- bump @sveltejs/kit from 2.49.3 to 2.49.4 ([#1479](https://github.com/getarcaneapp/arcane/pull/1479) by @dependabot[bot])
- bump golang.org/x/net from 0.48.0 to 0.49.0 in /backend ([#1475](https://github.com/getarcaneapp/arcane/pull/1475) by @dependabot[bot])
- bump svelte from 5.46.1 to 5.46.3 ([#1478](https://github.com/getarcaneapp/arcane/pull/1478) by @dependabot[bot])
- upgrade pnpm to 10.28.0([9804c5c](https://github.com/getarcaneapp/arcane/commit/9804c5c8fad49c25ba732b9bda0cc6a9495ad342) by @kmendell)

### Other

- consolidate and cleanup backend utils ([#1419](https://github.com/getarcaneapp/arcane/pull/1419) by @kmendell)
- remove enabled field from git syncs ([#1457](https://github.com/getarcaneapp/arcane/pull/1457) by @kmendell)
- only run deadcode wf on org branches([aac9ba3](https://github.com/getarcaneapp/arcane/commit/aac9ba3f90823f97f36d1db217f74426a0f88549) by @kmendell)
- update environment page to use settings form util ([#1469](https://github.com/getarcaneapp/arcane/pull/1469) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.12.2...v1.13.0

## v1.12.2

### Backend - Bug fixes

- template editor heights being cutoff([7057deb](https://github.com/getarcaneapp/arcane/commit/7057deb42174cef218c623b1c431546c4a771396) by @kmendell)
- double label text on template buttons([6316833](https://github.com/getarcaneapp/arcane/commit/6316833c79f5b3e17c194c701ddc1446cab0b038) by @kmendell)
- use full absolute path for projects directory ([#1409](https://github.com/getarcaneapp/arcane/pull/1409) by @kmendell)
- editor cursor misalignment ([#1412](https://github.com/getarcaneapp/arcane/pull/1412) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.12.1...v1.12.2

## v1.12.1

### Backend - Bug fixes

- include file editors not scrolling([52a004e](https://github.com/getarcaneapp/arcane/commit/52a004ea4869489091dca1efba0be0e1dccdd7b0) by @kmendell)
- resources not respecting multiple filters ([#1391](https://github.com/getarcaneapp/arcane/pull/1391) by @kmendell)
- dont remove .env content from git sync([95b7ac2](https://github.com/getarcaneapp/arcane/commit/95b7ac2982c19ec2d31b6843256a14c198101c93) by @kmendell)
- use unique icon for redeploy([84210cc](https://github.com/getarcaneapp/arcane/commit/84210cc3acf6864566153a8cc77f6397b38b44a3) by @kmendell)
- predefined networks being incorrectly sorted ([#1395](https://github.com/getarcaneapp/arcane/pull/1395) by @kmendell)
- volume size and created not sorting correctly([dc7f88c](https://github.com/getarcaneapp/arcane/commit/dc7f88c0ea1b33632f2a3dc49d9001c524ffc35a) by @kmendell)
- git repository sheet layout being cutoff([9052c4b](https://github.com/getarcaneapp/arcane/commit/9052c4b0ff6dd8c0de8a3ad325c5a9b10af04566) by @kmendell)
- disable font ligatures([f4c07a1](https://github.com/getarcaneapp/arcane/commit/f4c07a11bb16db51725bc943df83c77fff454f28) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.12.0...v1.12.1

## v1.12.0

### Backend - New features

- show current environment in page title ([#1336](https://github.com/getarcaneapp/arcane/pull/1336) by @cabaucom376)
- show container stats inline in table ([#1359](https://github.com/getarcaneapp/arcane/pull/1359) by @kmendell)
- git repo sync for compose projects ([#1089](https://github.com/getarcaneapp/arcane/pull/1089) by @kmendell)

### Backend - Bug fixes

- networks unable to be searched or filtered([9c1be90](https://github.com/getarcaneapp/arcane/commit/9c1be901f1e5bac175c9f93314deaae48a14e256) by @kmendell)
- use full compose dependency tree for compose projects ([#1242](https://github.com/getarcaneapp/arcane/pull/1242) by @kmendell)
- add width constraint on mobile floating nav ([#1329](https://github.com/getarcaneapp/arcane/pull/1329) by @lucolvin)
- autocomplete inconsistencies in compose editor([2b82e7f](https://github.com/getarcaneapp/arcane/commit/2b82e7fb6e7d326cd763676515bb368f3d8395b5) by @kmendell)
- select all missing from context menu on editors([2cd8012](https://github.com/getarcaneapp/arcane/commit/2cd8012c3a20a9b8da9560e26751b7cfd8ca5ed5) by @kmendell)
- volumes unable to be sorted by size([07f8bae](https://github.com/getarcaneapp/arcane/commit/07f8baef275c7a79e0a7dc843aca243f0f9865cc) by @kmendell)
- mark remote environment online after successful agent handshake ([#1335](https://github.com/getarcaneapp/arcane/pull/1335) by @agent0x21)
- add FILE_PERM and DIR_PERM env variables ([#1334](https://github.com/getarcaneapp/arcane/pull/1334) by @kmendell)
- standard users able to perform admin only actions ([#1344](https://github.com/getarcaneapp/arcane/pull/1344) by @kmendell)
- projects directory not loaded from env or refreshed ([#1345](https://github.com/getarcaneapp/arcane/pull/1345) by @kmendell)
- refactor updater to have safer and more consistent upgrades ([#1315](https://github.com/getarcaneapp/arcane/pull/1315) by @kmendell)
- use built in cli to upgrade arcane ([#1358](https://github.com/getarcaneapp/arcane/pull/1358) by @kmendell)
- pull and redeploy button not working([1d8bdeb](https://github.com/getarcaneapp/arcane/commit/1d8bdeb5b52f586c9f603f85fa850a1591aeda4c) by @kmendell)
- truncate long headers on event dialog([9cedb5a](https://github.com/getarcaneapp/arcane/commit/9cedb5a6d4537cf5df725f6aed8c179c1428159b) by @kmendell)
- only send populated fields on container creation([c2371d7](https://github.com/getarcaneapp/arcane/commit/c2371d72bb7401507750fa4121db21c5ec61b32b) by @kmendell)
- duplicated save text on defautl templates page([a83f87b](https://github.com/getarcaneapp/arcane/commit/a83f87bc5cbc94384456a4708b715de13024fe85) by @kmendell)
- path mapping fix for projects directory on windows ([#1360](https://github.com/getarcaneapp/arcane/pull/1360) by @kmendell)
- api reference link showing incorrectly([e947e17](https://github.com/getarcaneapp/arcane/commit/e947e1776c6f4b605353e2e0a021defd46476e45) by @kmendell)
- auto update job not running([41d8a65](https://github.com/getarcaneapp/arcane/commit/41d8a6596c83508ef92ee464561cfbb1674d1e53) by @kmendell)

### Dependencies

- bump github.com/shirou/gopsutil/v4 from 4.25.11 to 4.25.12 in /backend ([#1322](https://github.com/getarcaneapp/arcane/pull/1322) by @dependabot[bot])
- bump golang.org/x/net from 0.47.0 to 0.48.0 in /backend ([#1323](https://github.com/getarcaneapp/arcane/pull/1323) by @dependabot[bot])
- bump @react-email/components from 1.0.2 to 1.0.3 ([#1317](https://github.com/getarcaneapp/arcane/pull/1317) by @dependabot[bot])
- bump github.com/samber/slog-gin from 1.18.0 to 1.19.1 in /backend ([#1371](https://github.com/getarcaneapp/arcane/pull/1371) by @dependabot[bot])
- bump @sveltejs/kit from 2.49.2 to 2.49.3 ([#1373](https://github.com/getarcaneapp/arcane/pull/1373) by @dependabot[bot])
- bump shiki from 3.20.0 to 3.21.0 ([#1374](https://github.com/getarcaneapp/arcane/pull/1374) by @dependabot[bot])
- upgrade go modules to version 1.25.5([87cf2c5](https://github.com/getarcaneapp/arcane/commit/87cf2c5ca0bfbdf9bdd437d0da4ffeb807de6e14) by @kmendell)

### Other

- ui tweaks and consistent styling across pages ([#1210](https://github.com/getarcaneapp/arcane/pull/1210) by @cabaucom376)
- move general settings to job scheduler category ([#1310](https://github.com/getarcaneapp/arcane/pull/1310) by @kmendell)
- set glassUiEnabled to true by default([172a2fb](https://github.com/getarcaneapp/arcane/commit/172a2fb342c613890a680cd03834a1f7f63cd423) by @kmendell)
- set projectsDirectory to /app/data/projects by default([3c63bd0](https://github.com/getarcaneapp/arcane/commit/3c63bd0525f67506b70216dde94b86cdc6318eb1) by @kmendell)
- set diskUsagePath to /app/data/projects by default([607920e](https://github.com/getarcaneapp/arcane/commit/607920e2f08e26747aa8aa795a7931205356aad9) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.11.3...v1.12.0

## v1.11.3

### Backend - Bug fixes

- checkbox mismatch between glass and non glass ui mode([a5a1d98](https://github.com/getarcaneapp/arcane/commit/a5a1d982acd49bb9c5f2cdac79dc2d458b436b69) by @kmendell)
- inconsistent sorting on db resources, casuing sorting issue in the frontend([3aa60e8](https://github.com/getarcaneapp/arcane/commit/3aa60e82fb6fc8e1aac7034d59205e48771b4291) by @kmendell)
- security agents false postive for malicious execution([baca054](https://github.com/getarcaneapp/arcane/commit/baca0540b342a3fdfee3a5fdc4a93f791d747b39) by @kmendell)
- show confirmation dialog when removing volumes([037bcf6](https://github.com/getarcaneapp/arcane/commit/037bcf69ec10414be9a45d914e6f9e8861907926) by @kmendell)
- add environment selector on error page to avoid a 'stuck state' ([#1298](https://github.com/getarcaneapp/arcane/pull/1298) by @kmendell)
- allow skipping tls verification for oidc endpoints ([#1300](https://github.com/getarcaneapp/arcane/pull/1300) by @kmendell)
- disable copy button on non-ssl instances ([#1309](https://github.com/getarcaneapp/arcane/pull/1309) by @kmendell)
- notifications on remote environments used incorrect urls ([#1302](https://github.com/getarcaneapp/arcane/pull/1302) by @kmendell)

### CLI - Bug fixes

- update table library and fix column header alignment([a83d610](https://github.com/getarcaneapp/arcane/commit/a83d6108e0ddfe9ceb449b30901dc51ec8bb031b) by @kmendell)

### Dependencies

- bump @xterm/xterm from 5.5.0 to 6.0.0 ([#1255](https://github.com/getarcaneapp/arcane/pull/1255) by @dependabot[bot])
- bump github.com/schollz/progressbar/v3 from 3.18.0 to 3.19.0 in /cli ([#1258](https://github.com/getarcaneapp/arcane/pull/1258) by @dependabot[bot])
- upgrade pnpm to 10.27.0([e2efb3a](https://github.com/getarcaneapp/arcane/commit/e2efb3ad88b001563be31feb62798e7a19aea938) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.11.2...v1.11.3

## v1.11.2

### Backend - Bug fixes

- use both legacy and new api key headers for agent authentication ([#1271](https://github.com/getarcaneapp/arcane/pull/1271) by @kmendell)
- button flex 'bouncy' layout issue([51977fc](https://github.com/getarcaneapp/arcane/commit/51977fc0a8cbb58f30afa2ce5e62d00895424bd1) by @kmendell)
- add generate command back to built in cli([875a96a](https://github.com/getarcaneapp/arcane/commit/875a96a5ec7519cc4e9e9060ec53bc1399c4c257) by @kmendell)
- correctly fetch dynamic image/container items on dashboard([7965948](https://github.com/getarcaneapp/arcane/commit/7965948fc3d726fcd40144d7a9feb568ceb26913) by @kmendell)
- allow litteral quotes in oidc env values ([#1272](https://github.com/getarcaneapp/arcane/pull/1272) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.11.1...v1.11.2

## v1.11.1

### Backend - Bug fixes

- api key validator not checking for user correctly for admin endpoints([dad577a](https://github.com/getarcaneapp/arcane/commit/dad577a4c07ec0d4e1b2a84ebd3de63ac37f02a4) by @kmendell)
- oidc form incorrectly parsing numbers preventing saving ([#1234](https://github.com/getarcaneapp/arcane/pull/1234) by @kmendell)
- use png logo for emails instead of svg([c2948d5](https://github.com/getarcaneapp/arcane/commit/c2948d5524b04a120b593c6fd3377aa27d47b1f2) by @kmendell)
- make inline start/stop icons colored for better readability([18de25c](https://github.com/getarcaneapp/arcane/commit/18de25cb3b24c2ef7f822735d79a9b737500c8d6) by @kmendell)
- dark/light mode not being respected on certain elements([b877daa](https://github.com/getarcaneapp/arcane/commit/b877daaad65ae7541e7e12ee56c80d26050ab1d3) by @kmendell)
- editing a user fails to save due to validation error([4203424](https://github.com/getarcaneapp/arcane/commit/4203424d0ec9b7afda37a1e282b03dc737d3f564) by @kmendell)
- change email encoding to quoted-printable ([#1238](https://github.com/getarcaneapp/arcane/pull/1238) by @kmendell)
- use correct data path and port in deployment snippets([cb4163d](https://github.com/getarcaneapp/arcane/commit/cb4163d9638543dbeed96867b978101e7536f01e) by @kmendell)
- incorrect api-key validation([cfaf05f](https://github.com/getarcaneapp/arcane/commit/cfaf05f6b62020f2a444877b33208c69618b0d36) by @kmendell)
- dashboard not pulling correct data on env switch([db53bb5](https://github.com/getarcaneapp/arcane/commit/db53bb59d1bfaadf08b91b14ebe727839343a6cf) by @kmendell)
- route matching for resource detail pages when switching environments([db552f5](https://github.com/getarcaneapp/arcane/commit/db552f546a680541e4167d571936e79d58ea32b2) by @kmendell)
- env values being injected into all containers by default ([#1250](https://github.com/getarcaneapp/arcane/pull/1250) by @kmendell)

### CLI - Bug fixes

- use proper timeouts for specific commands([267dd09](https://github.com/getarcaneapp/arcane/commit/267dd091a6311cab3a26ea35e07f116c01afd195) by @kmendell)
- incorrect return type for settings reponse([e3c323b](https://github.com/getarcaneapp/arcane/commit/e3c323b2c59b28e34096231300dd9dba32b29a6c) by @kmendell)

### Dependencies

- bump svelte from 5.46.0 to 5.46.1 ([#1229](https://github.com/getarcaneapp/arcane/pull/1229) by @dependabot[bot])
- bump @xterm/addon-fit from 0.10.0 to 0.11.0 ([#1232](https://github.com/getarcaneapp/arcane/pull/1232) by @dependabot[bot])

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.11.0...v1.11.1

## v1.11.0

### Backend - New features

- gpu monitoring environment flags ([#1034](https://github.com/getarcaneapp/arcane/pull/1034) by @mrtimothyduong)
- new arcane info dialog([61ee1b8](https://github.com/getarcaneapp/arcane/commit/61ee1b80a6534f81d9246ce7c801e8374c9dc526) by @kmendell)
- add api key authentication ([#1046](https://github.com/getarcaneapp/arcane/pull/1046) by @kmendell)
- container update indicator directly in the table ([#1077](https://github.com/getarcaneapp/arcane/pull/1077) by @kmendell)
- inline start and stop functions for containers ([#1079](https://github.com/getarcaneapp/arcane/pull/1079) by @kmendell)
- show ports in project service overview panel([72298c4](https://github.com/getarcaneapp/arcane/commit/72298c431c23c4f3713f0fcce10c79b6c0ca12f8) by @kmendell)
- dynamic oidc redirect url based on url origin ([#1094](https://github.com/getarcaneapp/arcane/pull/1094) by @kmendell)
- sort containers connected to a network ([#1095](https://github.com/getarcaneapp/arcane/pull/1095) by @kmendell)
- ability to toggle between the classic project and tree view ui ([#1120](https://github.com/getarcaneapp/arcane/pull/1120) by @kmendell)
- auto pairing and new agent creation flow ([#1114](https://github.com/getarcaneapp/arcane/pull/1114) by @kmendell)
- new environment switcher dialog ([#1126](https://github.com/getarcaneapp/arcane/pull/1126) by @cabaucom376)
- add ip address column and cell to container table ([#1143](https://github.com/getarcaneapp/arcane/pull/1143) by @NeoCortex3)
- only send notifications when new updates arrive ([#1157](https://github.com/getarcaneapp/arcane/pull/1157) by @kmendell)
- unified tooltip/popover component ([#1125](https://github.com/getarcaneapp/arcane/pull/1125) by @cabaucom376)
- show agent version in details overview([8377fac](https://github.com/getarcaneapp/arcane/commit/8377fac80e179210bd53bb6b819911194ecde165) by @kmendell)
- environment settings now are edited on the agent details page ([#1206](https://github.com/getarcaneapp/arcane/pull/1206) by @kmendell)

### CLI - New features

- initial arcane-cli release ([#1150](https://github.com/getarcaneapp/arcane/pull/1150) by @kmendell)

### Backend - Bug fixes

- do not run environment health job on agent([123a621](https://github.com/getarcaneapp/arcane/commit/123a621a64d2ae22db76ec2fb0d08871e61a449b) by @kmendell)
- settings not allowing saving, and not updating immediately([86731e6](https://github.com/getarcaneapp/arcane/commit/86731e673bccec29442f875ff635594dc0b911eb) by @kmendell)
- add redirect from /auth/oidc/callback to /oidc/callback([ef621bf](https://github.com/getarcaneapp/arcane/commit/ef621bf2b95916f0ddde1f107643835cbe88ab0b) by @kmendell)
- missing tooltip providers causing lockups on mobile([8240e45](https://github.com/getarcaneapp/arcane/commit/8240e45bb35b7f835c885cf011f4535aa2192d5d) by @kmendell)
- pagination controls missing when containers grouped by project([74c0be1](https://github.com/getarcaneapp/arcane/commit/74c0be1cd3f295c6bc242296e1af2460cdd16727) by @kmendell)
- projects not being deleted on remote agents ([#1047](https://github.com/getarcaneapp/arcane/pull/1047) by @kmendell)
- update api url to APP_URL for local environment on each startup([96494c9](https://github.com/getarcaneapp/arcane/commit/96494c916135c54d89c1aa5d1cfbddc8b38e4a81) by @kmendell)
- geist font not being applied([43fc48b](https://github.com/getarcaneapp/arcane/commit/43fc48bb183d4cafdc67542ff3b8511b3ae5f977) by @kmendell)
- data race on initial loading of settings/users([80a9bef](https://github.com/getarcaneapp/arcane/commit/80a9bef0da4c1cc7c10ff178f5676fe35c3f268b) by @kmendell)
- bump github.com/quic-go/quic-go to 0.57.0 ([#1117](https://github.com/getarcaneapp/arcane/pull/1117) by @dependabot[bot])
- text selection color not able to be seen for terminal in light mode([a7bc358](https://github.com/getarcaneapp/arcane/commit/a7bc358c381d8f7e7ffe8c8f220209ff2e0a0633) by @kmendell)
- unsafe state mutation for notification test button([4461315](https://github.com/getarcaneapp/arcane/commit/44613150bf6479c231659c3eb05613ac2fdcccb5) by @kmendell)
- locale picker not selecting language ([#1148](https://github.com/getarcaneapp/arcane/pull/1148) by @cabaucom376)
- status badge text overflow([b598d7d](https://github.com/getarcaneapp/arcane/commit/b598d7da34979f1cc7d7f266b423fc9f83ed40c1) by @kmendell)
- oidc merge accounts failing to lookup emails ([#1154](https://github.com/getarcaneapp/arcane/pull/1154) by @kmendell)
- only save apprise settings if they changed([aba7525](https://github.com/getarcaneapp/arcane/commit/aba7525d2681aac3eebdb3c957020a1195e6786e) by @kmendell)
- show all network attributes from docker api ([#1171](https://github.com/getarcaneapp/arcane/pull/1171) by @kmendell)
- glass not being applying on actions popover([9d64fd7](https://github.com/getarcaneapp/arcane/commit/9d64fd75af63936bddc6f78cd2ed3eb7f80fbf06) by @kmendell)
- image pull progress not streaming from remote environments ([#1175](https://github.com/getarcaneapp/arcane/pull/1175) by @kmendell)
- improve Monaco IntelliSense based on compose spec ([#1190](https://github.com/getarcaneapp/arcane/pull/1190) by @kmendell)
- padding on bottom of other resource layouts([8a9960a](https://github.com/getarcaneapp/arcane/commit/8a9960a2bf0409429154fdcd0a54708739242a33) by @kmendell)
- settings state only allows one setting to be updated([56ad326](https://github.com/getarcaneapp/arcane/commit/56ad326a3c7c1914a2b3dd551dafab6f7a41cf85) by @kmendell)
- auto updater issues with certain network modes ([#1205](https://github.com/getarcaneapp/arcane/pull/1205) by @kmendell)
- mobile layout and performence issues([9816512](https://github.com/getarcaneapp/arcane/commit/981651263da009d8a2d6556448d107aa66367dbe) by @kmendell)
- image update available notifications now being sent([9500c9d](https://github.com/getarcaneapp/arcane/commit/9500c9d5ffa2cbd5d529133bad2792fb1c60187a) by @kmendell)

### CLI - Bug fixes

- move main.go to module root([024048b](https://github.com/getarcaneapp/arcane/commit/024048bda8de461a258032065da3da680c897cb6) by @kmendell)

### Backend - Performance improvements

- add missing database indexes to improve slow sql queries ([#1169](https://github.com/getarcaneapp/arcane/pull/1169) by @kmendell)

### Dependencies

- update dependabot configuration to weekly schedule and remove groups([a7f053a](https://github.com/getarcaneapp/arcane/commit/a7f053acaaa601f4b714237f1c0484471d6a912f) by @kmendell)
- bump react from 19.2.0 to 19.2.1 ([#1056](https://github.com/getarcaneapp/arcane/pull/1056) by @dependabot[bot])
- bump react-dom from 19.2.0 to 19.2.1 ([#1055](https://github.com/getarcaneapp/arcane/pull/1055) by @dependabot[bot])
- bump prettier from 3.7.3 to 3.7.4 ([#1057](https://github.com/getarcaneapp/arcane/pull/1057) by @dependabot[bot])
- bump peter-evans/find-comment from 3 to 4 ([#1084](https://github.com/getarcaneapp/arcane/pull/1084) by @dependabot[bot])
- bump peter-evans/create-or-update-comment from 4 to 5 ([#1083](https://github.com/getarcaneapp/arcane/pull/1083) by @dependabot[bot])
- bump github.com/spf13/cobra from 1.10.1 to 1.10.2 in /backend ([#1085](https://github.com/getarcaneapp/arcane/pull/1085) by @dependabot[bot])
- bump runed to 0.37.0 ([#1091](https://github.com/getarcaneapp/arcane/pull/1091) by @kmendell)
- bump github.com/go-co-op/gocron/v2 from 2.18.2 to 2.19.0 in /backend ([#1129](https://github.com/getarcaneapp/arcane/pull/1129) by @dependabot[bot])
- bump golang.org/x/text from 0.31.0 to 0.32.0 in /backend ([#1132](https://github.com/getarcaneapp/arcane/pull/1132) by @dependabot[bot])
- bump golang.org/x/oauth2 from 0.33.0 to 0.34.0 in /backend ([#1133](https://github.com/getarcaneapp/arcane/pull/1133) by @dependabot[bot])
- bump actions/cache from 4 to 5 ([#1127](https://github.com/getarcaneapp/arcane/pull/1127) by @dependabot[bot])
- bump golang.org/x/crypto from 0.45.0 to 0.46.0 in /backend ([#1130](https://github.com/getarcaneapp/arcane/pull/1130) by @dependabot[bot])
- bump stefanzweifel/git-auto-commit-action from 5 to 7 ([#1145](https://github.com/getarcaneapp/arcane/pull/1145) by @dependabot[bot])
- bump actions/download-artifact from 6 to 7 ([#1146](https://github.com/getarcaneapp/arcane/pull/1146) by @dependabot[bot])
- bump actions/upload-artifact from 5 to 6 ([#1144](https://github.com/getarcaneapp/arcane/pull/1144) by @dependabot[bot])
- bump react-dom from 19.2.1 to 19.2.3 ([#1137](https://github.com/getarcaneapp/arcane/pull/1137) by @dependabot[bot])
- bump pnpm to version 10.26.0([872f23a](https://github.com/getarcaneapp/arcane/commit/872f23af4037f4e0e2e2cc4cfb9513c75cf32a51) by @kmendell)
- bump github.com/goccy/go-yaml from 1.19.0 to 1.19.1 in /backend ([#1188](https://github.com/getarcaneapp/arcane/pull/1188) by @dependabot[bot])
- bump prettier-plugin-svelte from 3.4.0 to 3.4.1 ([#1186](https://github.com/getarcaneapp/arcane/pull/1186) by @dependabot[bot])
- bump github.com/docker/compose/v5 from 5.0.0 to 5.0.1 in /backend ([#1189](https://github.com/getarcaneapp/arcane/pull/1189) by @dependabot[bot])
- bump next in email templates, remove lezer/common override([d20cb3e](https://github.com/getarcaneapp/arcane/commit/d20cb3e3d8fdb76bf9e44a2ff77bda48c9facf14) by @kmendell)
- bump @react-email/components from 1.0.1 to 1.0.2 ([#1197](https://github.com/getarcaneapp/arcane/pull/1197) by @dependabot[bot])

### Other

- use go workspaces and svelte layout groups ([#1049](https://github.com/getarcaneapp/arcane/pull/1049) by @kmendell)
- use crowdin github action([0a85fef](https://github.com/getarcaneapp/arcane/commit/0a85fef5fdf53bc1bea935ba2e95bcf47b34e313) by @kmendell)
- revert crowdin github action([f71af94](https://github.com/getarcaneapp/arcane/commit/f71af94300b1bc7f7522fa37769bcf0e741da3b8) by @kmendell)
- use huma to generate open api spec on top of gin ([#1068](https://github.com/getarcaneapp/arcane/pull/1068) by @kmendell)
- serve application fonts from the backend embedded fs ([#1106](https://github.com/getarcaneapp/arcane/pull/1106) by @kmendell)
- ui layout improvements and polish ([#1102](https://github.com/getarcaneapp/arcane/pull/1102) by @kmendell)
- fix settings sidebar styling in non-glass mode([21e2adb](https://github.com/getarcaneapp/arcane/commit/21e2adb99620a0dde4eaa4ae60e2d8b4343ca0a9) by @kmendell)
- add cli binaries to release([851d08c](https://github.com/getarcaneapp/arcane/commit/851d08cb99bca45787bfcb817204072514469103) by @kmendell)
- remove deprecated onboarding types and logic ([#1176](https://github.com/getarcaneapp/arcane/pull/1176) by @kmendell)
- switch from code-mirror to monaco editor ([#1123](https://github.com/getarcaneapp/arcane/pull/1123) by @kmendell)
- ui layout and input tweaks and cleanup ([#1194](https://github.com/getarcaneapp/arcane/pull/1194) by @kmendell)
- split arcane table into multiple files ([#1201](https://github.com/getarcaneapp/arcane/pull/1201) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.10.1...v1.11.0

## v1.10.1

### Bug fixes

- Pass project object to StartOptions ([#1010](https://github.com/getarcaneapp/arcane/pull/1010) by @chadweimer)
- dashboard memory stats not restrained to container limits([80ccc9b](https://github.com/getarcaneapp/arcane/commit/80ccc9b689afa7fa1e2ac87862970652772153cd) by @kmendell)
- exposed ports woroding rework will show published/exposed or a mix of the two([ebee116](https://github.com/getarcaneapp/arcane/commit/ebee116acc9dce85e772308228f2bbd8f11d4a63) by @kmendell)
- Tooltip.Provider not found causing env page to hang([3b3ff91](https://github.com/getarcaneapp/arcane/commit/3b3ff91744ed53ca7a9a6def2a1a030b3d9a1be2) by @kmendell)
- dashboard tables footer overlapping cells([305f46b](https://github.com/getarcaneapp/arcane/commit/305f46b46eea152c311f09ce2836ed4445993280) by @kmendell)
- bump validator to 13.15.22([9420308](https://github.com/getarcaneapp/arcane/commit/94203087e3f17887132076bd466ce2dad3bf6527) by @kmendell)
- arcane-table generic types([200f7ea](https://github.com/getarcaneapp/arcane/commit/200f7ea3fa88270b1e7bc480892f7a472b079af1) by @kmendell)
- use proper svelte reactivity logic to fix svelte-check warnings ([#1042](https://github.com/getarcaneapp/arcane/pull/1042) by @kmendell)
- set --primary-foreground as black in light mode([ff67565](https://github.com/getarcaneapp/arcane/commit/ff67565b1def18da4bb937d633911264ddbcce98) by @kmendell)

### Dependencies

- bump pnpm from 10.22.0 to 10.24.0([f840fb4](https://github.com/getarcaneapp/arcane/commit/f840fb435a48f540a092816e1c90087fc4664696) by @kmendell)
- bump node engine version requirement from >=24 to >=25([15a69ce](https://github.com/getarcaneapp/arcane/commit/15a69ced0ee4ec53e7cdadafac07cb5ae568c47d) by @kmendell)
- bump the dev-dependencies group across 1 directory with 3 updates ([#1028](https://github.com/getarcaneapp/arcane/pull/1028) by @dependabot[bot])
- upgrade to compose v5 and compose-go v2.10.0([33b6704](https://github.com/getarcaneapp/arcane/commit/33b670462df27adbfd177f434bc62e5e569df06a) by @kmendell)
- bump the backend-dependencies group across 1 directory with 3 updates ([#1037](https://github.com/getarcaneapp/arcane/pull/1037) by @dependabot[bot])
- remove unused frontend dependencies([316df73](https://github.com/getarcaneapp/arcane/commit/316df73f138743b7a18c94d4f7fd280a353da8d4) by @kmendell)

### Other

- update depot runner size([b2b3972](https://github.com/getarcaneapp/arcane/commit/b2b39724d382cd1bffa92cd197d1878f5fe190a3) by @kmendell)
- build next images sequentially([cde4d8b](https://github.com/getarcaneapp/arcane/commit/cde4d8bcfeb9da776e90ff659fd5389705cd7401) by @kmendell)
- build frontend for next images([af53ba7](https://github.com/getarcaneapp/arcane/commit/af53ba7229ceaf52df0507688eacd0d072578fb4) by @kmendell)
- build all binaries for next images([bc69eed](https://github.com/getarcaneapp/arcane/commit/bc69eeddd392d28b78c2946070796e189a507230) by @kmendell)
- build armv7 containers for next image([5d1f0d6](https://github.com/getarcaneapp/arcane/commit/5d1f0d6fef390e48821655cb7facdc9fcf664c20) by @kmendell)
- use sequential workflow and single binary command([826ecd3](https://github.com/getarcaneapp/arcane/commit/826ecd36624cbaba23b3c94daaa5d9c507f9b747) by @kmendell)
- simplify release workflow to single sequential job([f1e942a](https://github.com/getarcaneapp/arcane/commit/f1e942abc27c181c023df534d796d912c7bb6c12) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.10.0...v1.10.1

## v1.10.0

### New features

- support for `include` compose directive ([eced698](https://github.com/getarcaneapp/arcane/commit/eced6980dc338966be2cb8aa413ef66897b1aebb) by @user00265)
- add version label to the login page([6d16da2](https://github.com/getarcaneapp/arcane/commit/6d16da243128ba293c6754606439fa91d2c1261a) by @kmendell)
- expand system info dialog to show more information ([#965](https://github.com/getarcaneapp/arcane/pull/965) by @kmendell)
- add support for auto-starting of logs ([#983](https://github.com/getarcaneapp/arcane/pull/983) by @Juoper)
- improved pull ui including layer progress ([#1002](https://github.com/getarcaneapp/arcane/pull/1002) by @kmendell)
- self update digest tracking and fixes ([#919](https://github.com/getarcaneapp/arcane/pull/919) by @cabaucom376)

### Bug fixes

- dashboard tables height cutting off rows([10f0d85](https://github.com/getarcaneapp/arcane/commit/10f0d85f6cbce6573188e205d1fd138d2ab9aa53) by @kmendell)
- pass registry credentials to environment ([d7a112a](https://github.com/getarcaneapp/arcane/commit/d7a112a08ae1b8cf39e8fbef68a96f6a117168e5) by @cabaucom376)
- use dynamic limit for dashboard tables on page refreshes([f0be4d2](https://github.com/getarcaneapp/arcane/commit/f0be4d2ccabdc71c8550db0d119421fcaf57be0a) by @kmendell)
- image name container table overflow([3675cca](https://github.com/getarcaneapp/arcane/commit/3675cca816da1b6af9bca36d9a5ad9aeb4c07ee4) by @kmendell)
- use correct PWD env variable ([#941](https://github.com/getarcaneapp/arcane/pull/941) by @kmendell)
- dashboard showing incorrect memory value([d49be99](https://github.com/getarcaneapp/arcane/commit/d49be99cd3fde6540a456bc5f51d101956598332) by @kmendell)
- redirect to root resource page when switching environments([223d5b4](https://github.com/getarcaneapp/arcane/commit/223d5b4625e9fb72e021dbac2c786e7810af9351) by @kmendell)
- notification settings not able to be saved due to incorrect key([4cd7ff5](https://github.com/getarcaneapp/arcane/commit/4cd7ff51c4b1dfbc298aca400c3c9d7895baf085) by @kmendell)
- dont sort global env alphabetically([cbca27b](https://github.com/getarcaneapp/arcane/commit/cbca27b51fb3be8f391d53d32df4538f81906ad2) by @kmendell)
- conflicting options: hostname and the network mode for auto update runs([f267dce](https://github.com/getarcaneapp/arcane/commit/f267dced92b438992b1be30d2e0e4f514a25057e) by @kmendell)
- oidc settings not saving after changing other security settings ([#1003](https://github.com/getarcaneapp/arcane/pull/1003) by @kmendell)

### Performance Improvements

- overall performance improvements and db transactions ([#951](https://github.com/getarcaneapp/arcane/pull/951) by @kmendell)

### Dependencies

- bump the prod-dependencies group with 4 updates ([0e3896c](https://github.com/getarcaneapp/arcane/commit/0e3896c56a7958cb3d4b172a95a62bbd34ddfdca) by @dependabot[bot])
- upgrade to node 25 for frontend builds ([85beddf](https://github.com/getarcaneapp/arcane/commit/85beddf0b07b52bb1672d902425ee936408e8153) by @kmendell)
- bump pnpm to version 10.22.0([394fd2e](https://github.com/getarcaneapp/arcane/commit/394fd2ee27c52c73d45ef49455b162a4ff910842) by @kmendell)
- bump golang.org/x/crypto from 0.44.0 to 0.45.0 in /backend in the backend-dependencies group ([#954](https://github.com/getarcaneapp/arcane/pull/954) by @dependabot[bot])
- bump actions/checkout from 5 to 6 ([#957](https://github.com/getarcaneapp/arcane/pull/957) by @dependabot[bot])
- bump github.com/coreos/go-oidc/v3 from 3.16.0 to 3.17.0 in /backend in the backend-dependencies group ([#973](https://github.com/getarcaneapp/arcane/pull/973) by @dependabot[bot])
- bump github.com/go-co-op/gocron/v2 from 2.18.0 to 2.18.1 in /backend in the backend-dependencies group ([#978](https://github.com/getarcaneapp/arcane/pull/978) by @dependabot[bot])
- bump github.com/go-co-op/gocron/v2 from 2.18.1 to 2.18.2 in /backend in the backend-dependencies group ([#992](https://github.com/getarcaneapp/arcane/pull/992) by @dependabot[bot])
- bump valibot to 1.2.0([040e741](https://github.com/getarcaneapp/arcane/commit/040e741222117daada34bfe5a8c7dd6f828c2950) by @kmendell)
- bump prettier from 3.6.2 to 3.7.1 in the dev-dependencies group ([#996](https://github.com/getarcaneapp/arcane/pull/996) by @dependabot[bot])

### Other

- update depot runners([7f5461e](https://github.com/getarcaneapp/arcane/commit/7f5461eaf7910de486b1d095da24a5bf058e8de7) by @kmendell)
- use constant type for config values([e13c3c7](https://github.com/getarcaneapp/arcane/commit/e13c3c7172a71ca116f97cc265135274d76bcc7a) by @kmendell)
- use constant for index.html([ba69bfd](https://github.com/getarcaneapp/arcane/commit/ba69bfd0e94c5182dfaf47ebc73f89a8882b3d81) by @kmendell)
- use constant errors to reduce duplication ([#964](https://github.com/getarcaneapp/arcane/pull/964) by @kmendell)
- use Debian Trixie for container builds/runtime ([#975](https://github.com/getarcaneapp/arcane/pull/975) by @kmendell)
- add sonarqube analysis([9cd9c49](https://github.com/getarcaneapp/arcane/commit/9cd9c49c00e6711c4888f27d9d356d0e1d7cf67d) by @kmendell)
- add coverage report to sonarqube([219cd8c](https://github.com/getarcaneapp/arcane/commit/219cd8cc3b698ffe082123696816e0a20011cba5) by @kmendell)
- rewrite go coverage report([08f5fee](https://github.com/getarcaneapp/arcane/commit/08f5fee7cb7a8f498917092653c679c24a4ea678) by @kmendell)
- update analytics job to use new domain([7e8c02f](https://github.com/getarcaneapp/arcane/commit/7e8c02f9f42459df8e9d5f8371d393390bd55b15) by @kmendell)
- remove sonarqube workflows([69eb206](https://github.com/getarcaneapp/arcane/commit/69eb20674c11d68936b34db3ebb91632473d3fc7) by @kmendell)
- update library used for image referencing ([#1007](https://github.com/getarcaneapp/arcane/pull/1007) by @kmendell)
- fix next release logic([d14a051](https://github.com/getarcaneapp/arcane/commit/d14a051be0904d79c7559570b4f4443ac28e6af0) by @kmendell)
- fix next release logic([88711f3](https://github.com/getarcaneapp/arcane/commit/88711f39013ce37c291a72b18794973c3b2fb074) by @kmendell)
- fix next release logic([ae40aec](https://github.com/getarcaneapp/arcane/commit/ae40aec44cbafefd0e50c4f17c5a84e59c32557c) by @kmendell)
- use field group components for specific pages([a01787b](https://github.com/getarcaneapp/arcane/commit/a01787b0f227585a1ba0b9161f17b66010c4dc59) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.9.0...v1.10.0

## v1.9.0

### New features

- apprise notifications support ([#899](https://github.com/getarcaneapp/arcane/pull/899) by @kmendell)
- add gpu monitoring ([#799](https://github.com/getarcaneapp/arcane/pull/799) by @mrtimothyduong)
- support uploading local docker images ([#902](https://github.com/getarcaneapp/arcane/pull/902) by @kmendell)
- edit environments and show/edit local environment ([#915](https://github.com/getarcaneapp/arcane/pull/915) by @cabaucom376)
- add refresh button to project action buttons([4e5dcf4](https://github.com/getarcaneapp/arcane/commit/4e5dcf43f2b8cdbb3cdb7197d45b3d654730a441) by @kmendell)

### Bug fixes

- check for image locally before pulling when deploying project([7269ece](https://github.com/getarcaneapp/arcane/commit/7269ece30728cacf4fa61d29461121ab687de62a) by @kmendell)
- show popover when project name is missing for better user UX([f77044e](https://github.com/getarcaneapp/arcane/commit/f77044e60a71655f28330667150e7fcf8695ebab) by @kmendell)
- seperate prefefined networks from the rest in usage count([313bbbd](https://github.com/getarcaneapp/arcane/commit/313bbbd46a1d7501246769da921e6693ad8bfc8a) by @kmendell)
- environment switcher not showing added or removed items without refresh([34c1ddc](https://github.com/getarcaneapp/arcane/commit/34c1ddc87dc3af693b54804e9f7c2b997add5710) by @kmendell)
- environment data initialization on refreshes ([#925](https://github.com/getarcaneapp/arcane/pull/925) by @cabaucom376)
- missing tooltip provider ([#927](https://github.com/getarcaneapp/arcane/pull/927) by @cabaucom376)
- show correct stats based on cgroup restrictions ([#923](https://github.com/getarcaneapp/arcane/pull/923) by @kmendell)
- properly assign inUse status to volume return data([71623e3](https://github.com/getarcaneapp/arcane/commit/71623e33eadf0111beadb241a2cac8f36ab28739) by @kmendell)
- max depth control for project watcher ([#928](https://github.com/getarcaneapp/arcane/pull/928) by @kmendell)

### Dependencies

- bump the backend-dependencies group in /backend with 2 updates ([#882](https://github.com/getarcaneapp/arcane/pull/882) by @dependabot[bot])
- bump the prod-dependencies group with 3 updates ([#881](https://github.com/getarcaneapp/arcane/pull/881) by @dependabot[bot])
- bump pnpm to 10.21.0([fb63171](https://github.com/getarcaneapp/arcane/commit/fb6317125b687f3f368e3201052ac1206394a9dc) by @kmendell)
- bump cookie to 0.7.0([4a90b2b](https://github.com/getarcaneapp/arcane/commit/4a90b2b57e4d70101ce82f3c10324cde00aef2fe) by @kmendell)
- bump the prod-dependencies group with 4 updates ([#900](https://github.com/getarcaneapp/arcane/pull/900) by @dependabot[bot])
- bump the prod-dependencies group with 2 updates ([#920](https://github.com/getarcaneapp/arcane/pull/920) by @dependabot[bot])
- bump actions/download-artifact from 5 to 6 ([#929](https://github.com/getarcaneapp/arcane/pull/929) by @dependabot[bot])

### Other

- refactor next image workflow([f5c3fca](https://github.com/getarcaneapp/arcane/commit/f5c3fcaf2116d51f62349f28f72f68429a63ded0) by @kmendell)
- use upload-artifact v5([ef12e17](https://github.com/getarcaneapp/arcane/commit/ef12e17ff13fdd9b2d92a471cec1ac44667105e7) by @kmendell)
- use go cache path([48e4cc6](https://github.com/getarcaneapp/arcane/commit/48e4cc630149dfce5908db598051302e11b521fb) by @kmendell)
- workflow refactors and tweaks([d8f8d53](https://github.com/getarcaneapp/arcane/commit/d8f8d53816d5c83c2572da40fb01555debf927ae) by @kmendell)
- use github oidc for depot in release workflow([c2764db](https://github.com/getarcaneapp/arcane/commit/c2764db7564a40fc32fb6712bc138f1d14966b12) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.8.1...v1.9.0

## v1.8.1

### Bug fixes

- null checks for tag arrays in template viewer([55c592e](https://github.com/getarcaneapp/arcane/commit/55c592e42250d5b4a97748caaa1423f495fde536) by @kmendell)
- template details page now loading when no env is found([b7203ce](https://github.com/getarcaneapp/arcane/commit/b7203ce2d71c588f4c0444ad51608c85341d3b64) by @kmendell)
- header showing background in non-glass ui mode([d4811f1](https://github.com/getarcaneapp/arcane/commit/d4811f14cd554d0368d6ec0b709300f4e2de4700) by @kmendell)
- individual image update checks not using credentials([64cd997](https://github.com/getarcaneapp/arcane/commit/64cd997573777cc49ad27c9ca271f243f5ed9a41) by @kmendell)
- normzalize project name on load([754b426](https://github.com/getarcaneapp/arcane/commit/754b4262e4f84e4c2dbd27f4e79373b9a118a090) by @kmendell)
- discord notifications unable to be saved due to zod validations([fae1c94](https://github.com/getarcaneapp/arcane/commit/fae1c94caa8fa64a496a30bc9bc981aea5cbd782) by @kmendell)
- clear notification values from database is disabled([b8d10c9](https://github.com/getarcaneapp/arcane/commit/b8d10c9cff05147f815a516702b6e827159bfb8a) by @kmendell)
- remove entrypoint to fix file permission issues ([#879](https://github.com/getarcaneapp/arcane/pull/879) by @kmendell)
- tooltip showing on env switcher in sidebar hover mode([757baf6](https://github.com/getarcaneapp/arcane/commit/757baf68b95704336f712a678364fea4b2bed62c) by @kmendell)

### Dependencies

- bump golangci/golangci-lint-action from 8 to 9 ([#872](https://github.com/getarcaneapp/arcane/pull/872) by @dependabot[bot])

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.8.0...v1.8.1

## v1.8.0

### New features

- show image repo on untagged images ([#809](https://github.com/getarcaneapp/arcane/pull/809) by @kmendell)
- save compose files to local templates ([#834](https://github.com/getarcaneapp/arcane/pull/834) by @cabaucom376)
- merge oidc users with existing users toggle ([#860](https://github.com/getarcaneapp/arcane/pull/860) by @kmendell)

### Bug fixes

- pass version to docker file builds([c28abd4](https://github.com/getarcaneapp/arcane/commit/c28abd4798dfea7dbcb6ec9ecaef902ca785f117) by @kmendell)
- syntax highlighting not showing on code-editors([ab03008](https://github.com/getarcaneapp/arcane/commit/ab0300866f30231bb629c7158f6eec6d387e0375) by @kmendell)
- show ansi colors in log viewer([a6be63d](https://github.com/getarcaneapp/arcane/commit/a6be63d70d555a2c594390051cac0c697a4eb0df) by @kmendell)
- status badges not reactive to states([88fb669](https://github.com/getarcaneapp/arcane/commit/88fb669c5acc39752344e6ccf09e7dee4b52a491) by @kmendell)
- unable to create ipvlan or macvlan networks([5f4e9e0](https://github.com/getarcaneapp/arcane/commit/5f4e9e02eb0697789230c313e22e2c72492a8cb4) by @kmendell)
- unpinned sidebar overflow scrolling in non-expanded state ([#831](https://github.com/getarcaneapp/arcane/pull/831) by @cabaucom376)
- volumes not removed when selected on container removal dialog([bb928fe](https://github.com/getarcaneapp/arcane/commit/bb928fe72af2fadb912e7b4685667592f48101d6) by @kmendell)
- use proper derived logic for status baddge([e0d66b5](https://github.com/getarcaneapp/arcane/commit/e0d66b58bd45da4ad9e2a594bdee9dc0c8a41942) by @kmendell)

### Dependencies

- update module github.com/compose-spec/compose-go/v2 to v2.9.1 ([#810](https://github.com/getarcaneapp/arcane/pull/810) by @renovate[bot])
- update module github.com/docker/compose/v5 to v2.40.3 ([#811](https://github.com/getarcaneapp/arcane/pull/811) by @renovate[bot])
- update dependency svelte to v5.43.1 ([#814](https://github.com/getarcaneapp/arcane/pull/814) by @renovate[bot])
- update dependency eslint-plugin-svelte to v3.13.0 ([#813](https://github.com/getarcaneapp/arcane/pull/813) by @renovate[bot])
- update dependency svelte to v5.43.2 ([#816](https://github.com/getarcaneapp/arcane/pull/816) by @renovate[bot])
- update dependency @sveltejs/kit to v2.48.4 ([#819](https://github.com/getarcaneapp/arcane/pull/819) by @renovate[bot])
- update module github.com/shirou/gopsutil/v4 to v4.25.10 ([#827](https://github.com/getarcaneapp/arcane/pull/827) by @renovate[bot])
- update dependency @lucide/svelte to ^0.552.0 ([#822](https://github.com/getarcaneapp/arcane/pull/822) by @renovate[bot])
- update dependency bits-ui to v2.14.2 ([#826](https://github.com/getarcaneapp/arcane/pull/826) by @renovate[bot])
- update dependency globals to v16.5.0 ([#828](https://github.com/getarcaneapp/arcane/pull/828) by @renovate[bot])
- update eslint monorepo to v9.39.0 ([#825](https://github.com/getarcaneapp/arcane/pull/825) by @renovate[bot])
- update dependency isomorphic-dompurify to v2.31.0 ([#832](https://github.com/getarcaneapp/arcane/pull/832) by @renovate[bot])
- update module gorm.io/gorm to v1.31.1 ([#833](https://github.com/getarcaneapp/arcane/pull/833) by @renovate[bot])
- update dependency typescript-eslint to v8.46.3 ([#840](https://github.com/getarcaneapp/arcane/pull/840) by @renovate[bot])
- update dependency svelte to v5.43.3 ([#843](https://github.com/getarcaneapp/arcane/pull/843) by @renovate[bot])
- update dependency @codemirror/lint to v6.9.2 ([#838](https://github.com/getarcaneapp/arcane/pull/838) by @renovate[bot])
- update eslint monorepo to v9.39.1 ([#841](https://github.com/getarcaneapp/arcane/pull/841) by @renovate[bot])
- update dependency @types/node to v24.10.0 ([#836](https://github.com/getarcaneapp/arcane/pull/836) by @renovate[bot])
- update dependency axios to v1.13.2 ([#844](https://github.com/getarcaneapp/arcane/pull/844) by @renovate[bot])
- update dependency @uiw/codemirror-theme-github to v4.25.3 ([#846](https://github.com/getarcaneapp/arcane/pull/846) by @renovate[bot])
- update dependency @uiw/codemirror-themes to v4.25.3 ([#847](https://github.com/getarcaneapp/arcane/pull/847) by @renovate[bot])
- update dependency vite to v7.2.0 ([#849](https://github.com/getarcaneapp/arcane/pull/849) by @renovate[bot])
- update dependency sveltekit-superforms to v2.28.1 ([#848](https://github.com/getarcaneapp/arcane/pull/848) by @renovate[bot])
- update dependency svelte to v5.43.4 ([#858](https://github.com/getarcaneapp/arcane/pull/858) by @renovate[bot])
- bump github.com/containerd/containerd/v2 from 2.1.4 to 2.1.5 in /backend in the go_modules group across 1 directory ([#857](https://github.com/getarcaneapp/arcane/pull/857) by @dependabot[bot])
- update dependency vite to v7.2.1 ([#854](https://github.com/getarcaneapp/arcane/pull/854) by @renovate[bot])
- update module github.com/docker/docker to v28.5.2+incompatible ([#852](https://github.com/getarcaneapp/arcane/pull/852) by @renovate[bot])
- update module github.com/docker/cli to v28.5.2+incompatible ([#851](https://github.com/getarcaneapp/arcane/pull/851) by @renovate[bot])
- update module github.com/go-co-op/gocron/v2 to v2.18.0 ([#853](https://github.com/getarcaneapp/arcane/pull/853) by @renovate[bot])
- update tailwindcss monorepo to v4.1.17 ([#859](https://github.com/getarcaneapp/arcane/pull/859) by @renovate[bot])
- update dependency vite to v7.2.2 ([#864](https://github.com/getarcaneapp/arcane/pull/864) by @renovate[bot])
- update dependency @lucide/svelte to ^0.553.0 ([#865](https://github.com/getarcaneapp/arcane/pull/865) by @renovate[bot])
- update dependency react-email to v5 ([#868](https://github.com/getarcaneapp/arcane/pull/868) by @renovate[bot])
- update dependency @react-email/preview-server to v5 ([#867](https://github.com/getarcaneapp/arcane/pull/867) by @renovate[bot])
- update dependency @react-email/components to v1 ([#866](https://github.com/getarcaneapp/arcane/pull/866) by @renovate[bot])
- update dependency vite to v7.2.2 ([#869](https://github.com/getarcaneapp/arcane/pull/869) by @renovate[bot])

### Other

- responsive create container dialog ([#830](https://github.com/getarcaneapp/arcane/pull/830) by @cabaucom376)
- use depot builders and images([2bb159d](https://github.com/getarcaneapp/arcane/commit/2bb159d6996abcc223c73ccce9a39b1f42af1283) by @kmendell)
- fix typo in image name([2e49791](https://github.com/getarcaneapp/arcane/commit/2e49791c40ccc55b50d6736eab9dec98e4f97236) by @kmendell)
- build e2e tests image with depot([52aaac4](https://github.com/getarcaneapp/arcane/commit/52aaac459c6cb27f0cde0ea0c3649b306a6f86ef) by @kmendell)
- use depot token([6ad13a3](https://github.com/getarcaneapp/arcane/commit/6ad13a3dfa9f540650350afc1568e24f8c4f95c0) by @kmendell)
- remove double outputs([3a619d0](https://github.com/getarcaneapp/arcane/commit/3a619d0e24a85080a7dc3aa467d45c07a4a32404) by @kmendell)
- use depot registry([0cebb42](https://github.com/getarcaneapp/arcane/commit/0cebb42cd164b6703d7e99df77b0d0c3d5ae1aa3) by @kmendell)
- use depot token for all builds([65601d5](https://github.com/getarcaneapp/arcane/commit/65601d55e294710625d184a8adae6acc5024b1a0) by @kmendell)
- use go cache from depot([e83c717](https://github.com/getarcaneapp/arcane/commit/e83c717a96cc4e346d2e6edb67b11a922db0cb38) by @kmendell)
- revert depot usage for some workflows([fd369d1](https://github.com/getarcaneapp/arcane/commit/fd369d1d39b3e3e98c3608e36e23ce58d2ba634a) by @kmendell)
- extended dashboard tables ([#871](https://github.com/getarcaneapp/arcane/pull/871) by @kmendell)

**Full Changelog**: https://github.com/getarcaneapp/arcane/compare/v1.7.2...v1.8.0

## v1.7.2

### Bug fixes

- syntax highlighting not showing on code-editors([027155e](https://github.com/ofkm/arcane/commit/027155e092d0b91ff6c9b52d77149456deac9f72) by @Kyle Mendell)
- pass version to docker file builds([8a136cd](https://github.com/ofkm/arcane/commit/8a136cd51e52f4721452e1a32d4a17523a22de1c) by @Kyle Mendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.7.1...v1.7.2

## v1.7.1

### Bug fixes

- mobile overscroll issues([fa0a7d2](https://github.com/ofkm/arcane/commit/fa0a7d254cf2339a55ba76303b585d43b93dda1c) by @kmendell)
- use correct background colors for components when glass is disabled([615c21f](https://github.com/ofkm/arcane/commit/615c21f13244a95c00bdb22e62209a8876b16a89) by @kmendell)
- event details dialog header padding([55dca66](https://github.com/ofkm/arcane/commit/55dca6690e811e06cbb9e4cd159fefb4847903fc) by @kmendell)
- cpu count not showing under cpu meter([30cab56](https://github.com/ofkm/arcane/commit/30cab5657f79cccf9e07fb4394ced5db9e4d8f31) by @kmendell)
- settings state not persisted acorss settings pages([46bbe93](https://github.com/ofkm/arcane/commit/46bbe93c862d8f7014e2303f8280e33a293dae10) by @kmendell)
- notification settings does not show on the settings overview page([6354f9c](https://github.com/ofkm/arcane/commit/6354f9c3cf73a7fe96815b39634d3ad54feecfd2) by @kmendell)
- properly log error events to event table([caef210](https://github.com/ofkm/arcane/commit/caef21052fb92be51588da7eff5d301612f2e59a) by @kmendell)

### Other

- bump svelte from 5.42.3 to 5.43.0 in the prod-dependencies group ([#796](https://github.com/ofkm/arcane/pull/796) by @dependabot[bot])
- bump @types/node from 24.9.1 to 24.9.2 in the dev-dependencies group ([#797](https://github.com/ofkm/arcane/pull/797) by @dependabot[bot])
- Configure Renovate ([#803](https://github.com/ofkm/arcane/pull/803) by @renovate[bot])
- remove dependabot config([019f3d6](https://github.com/ofkm/arcane/commit/019f3d6ee8279cf3173de51a048121721e45616e) by @kmendell)
- update renovate config to include semantic commit type for chores([a2f24ce](https://github.com/ofkm/arcane/commit/a2f24ce4f1c836a6a89fec0525fa9fff8d3674d1) by @kmendell)
- disable renovate dashboard([dc79404](https://github.com/ofkm/arcane/commit/dc7940466ac2a8672797434208b9b8d255431757) by @kmendell)
- update dependency @sveltejs/kit to v2.48.3 ([#802](https://github.com/ofkm/arcane/pull/802) by @renovate[bot])
- update dependency @eslint/compat to v1.4.1 ([#801](https://github.com/ofkm/arcane/pull/801) by @renovate[bot])
- upgrade github.com/shirou/gopsutil to v4([57fa42c](https://github.com/ofkm/arcane/commit/57fa42c4f18c1eb1854d46b939694e2ec4561599) by @kmendell)
- layout and design of docker info dialog([3004447](https://github.com/ofkm/arcane/commit/300444703d6770f5372a28c2cec852ddaeeeca7d) by @kmendell)
- use SettingsForm hook for managing settings logic and state([e09a808](https://github.com/ofkm/arcane/commit/e09a808d09f7f1593969be11a43707224d6c7398) by @kmendell)
- fix backend linter([d36f6ad](https://github.com/ofkm/arcane/commit/d36f6ad566d504ad03126a52583c1493bff8fe54) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.7.0...v1.7.1

## v1.7.0

### New features

- arcane cli `generate secret` command ([#760](https://github.com/ofkm/arcane/pull/760) by @kmendell)
- notification system for container and image updates ([#730](https://github.com/ofkm/arcane/pull/730) by @Copilot)
- add hostname to dashboard([492222d](https://github.com/ofkm/arcane/commit/492222d26872fd51879760345bdfa4bfe1c66e39) by @kmendell)
- arcane self-updater ([#744](https://github.com/ofkm/arcane/pull/744) by @kmendell)

### Bug fixes

- text inputs not using correct string or number type for input boxes([215d8ed](https://github.com/ofkm/arcane/commit/215d8ed6e3847f7405607118f0ac986f089e5ae2) by @kmendell)
- project env interpolation not parsing env files in correct order ([#751](https://github.com/ofkm/arcane/pull/751) by @kmendell)
- load project services concurrently ([#758](https://github.com/ofkm/arcane/pull/758) by @kmendell)
- only log entrypoint when running the base arcane command([e95093f](https://github.com/ofkm/arcane/commit/e95093f2ad90b878d43ffb91b8d7a12eaf654f0c) by @kmendell)
- refresh environment on all pages([44501d4](https://github.com/ofkm/arcane/commit/44501d492f88f5b8e6f938e4844b3568406012e9) by @kmendell)
- properly persist local vs environment settings ([#775](https://github.com/ofkm/arcane/pull/775) by @kmendell)
- remove default route from customize overview ([#776](https://github.com/ofkm/arcane/pull/776) by @cabaucom376)
- responsive dialog overflow ([#786](https://github.com/ofkm/arcane/pull/786) by @cabaucom376)
- scroll-to-hide by mode, fix detachment ([#781](https://github.com/ofkm/arcane/pull/781) by @cabaucom376)
- containers unable to be sorted by name([f1905ed](https://github.com/ofkm/arcane/commit/f1905ed1b95caef0f7637de8058aeae338a83ba8) by @kmendell)
- stat card columns([ac05b46](https://github.com/ofkm/arcane/commit/ac05b463c7ed7537d1ebcf2f08aca2c87071654c) by @kmendell)
- date locale cant be loaded from date-fns if locale is en([947655c](https://github.com/ofkm/arcane/commit/947655c30dd9be29c81a42a0ccce35d1a6fdb858) by @kmendell)
- popovers fully transparent without glassmorphism ([#793](https://github.com/ofkm/arcane/pull/793) by @cabaucom376)
- encryption key validation errors([b3c7cb5](https://github.com/ofkm/arcane/commit/b3c7cb5bd64c6a5d49a0950ae7bde01f42910f4d) by @kmendell)
- sessions not using refresh tokens ([#795](https://github.com/ofkm/arcane/pull/795) by @kmendell)

### Other

- bump the dev-dependencies group with 3 updates ([#743](https://github.com/ofkm/arcane/pull/743) by @dependabot[bot])
- bump github.com/docker/compose/v5 from 2.40.0 to 2.40.1 in /backend in the backend-dependencies group ([#745](https://github.com/ofkm/arcane/pull/745) by @dependabot[bot])
- bump the prod-dependencies group with 6 updates ([#742](https://github.com/ofkm/arcane/pull/742) by @dependabot[bot])
- use ellipsis instead of three dots in source strings ([#748](https://github.com/ofkm/arcane/pull/748) by @blfpd)
- use ellipsis instead of three dots in translated strings ([#749](https://github.com/ofkm/arcane/pull/749) by @blfpd)
- add greptile.json configuration file([7e3c645](https://github.com/ofkm/arcane/commit/7e3c645e0cc8c75d245338840a343cf1664088b9) by @kmendell)
- bump vite from 7.1.10 to 7.1.11 in the npm_and_yarn group across 1 directory ([#752](https://github.com/ofkm/arcane/pull/752) by @dependabot[bot])
- move settings/customize search to backend ([#739](https://github.com/ofkm/arcane/pull/739) by @kmendell)
- bump @types/node from 24.8.1 to 24.9.1 in the dev-dependencies group ([#754](https://github.com/ofkm/arcane/pull/754) by @dependabot[bot])
- bump the prod-dependencies group with 4 updates ([#753](https://github.com/ofkm/arcane/pull/753) by @dependabot[bot])
- fix linter about complexity([bc99f5a](https://github.com/ofkm/arcane/commit/bc99f5af5d03ddf01854140d335d309b005322e3) by @kmendell)
- remove onboarding screens with simple change password dialog ([#759](https://github.com/ofkm/arcane/pull/759) by @kmendell)
- bump isomorphic-dompurify from 2.29.0 to 2.30.0 in the prod-dependencies group ([#761](https://github.com/ofkm/arcane/pull/761) by @dependabot[bot])
- bump pnpm to 10.19.0([7046e7e](https://github.com/ofkm/arcane/commit/7046e7e1f3e7ee79f21095c41bc8b25251a1e2e0) by @kmendell)
- show correct version on non-release builds([d0b6b35](https://github.com/ofkm/arcane/commit/d0b6b354de711e6abc392c7e5eb2ac4238bef744) by @kmendell)
- pass version arguments to next build([be7222a](https://github.com/ofkm/arcane/commit/be7222ae7eb707c306be9ae593071a7ca81c52e4) by @kmendell)
- bump frontend and tests pnpm version to 10.19.0([a441293](https://github.com/ofkm/arcane/commit/a441293ad308d9c06dbbb7347e5db146f6762755) by @kmendell)
- tweak glass-ui styling([f6edd50](https://github.com/ofkm/arcane/commit/f6edd5025e9522e7f0978c26bf8fc37521073c0b) by @kmendell)
- bump vite from 7.1.11 to 7.1.12 in the dev-dependencies group ([#769](https://github.com/ofkm/arcane/pull/769) by @dependabot[bot])
- bump the prod-dependencies group across 1 directory with 9 updates ([#774](https://github.com/ofkm/arcane/pull/774) by @dependabot[bot])
- tweak glass ui on sheets and dialogs([051fee6](https://github.com/ofkm/arcane/commit/051fee6d18d729bd52b49435fc6a0db1fec83516) by @kmendell)
- update backend deps([7de538c](https://github.com/ofkm/arcane/commit/7de538c550da99aaa6bc54e3f2536afa79ebdff5) by @kmendell)
- use env interpolation in project tests([7ba22ce](https://github.com/ofkm/arcane/commit/7ba22ceaef0b6c80a76a688185114696bbb02a37) by @kmendell)
- use correct project logs heading selector([2742223](https://github.com/ofkm/arcane/commit/2742223e8b191c032543bd610ccafc7227794451) by @kmendell)
- use correct project logs button selectors([dbecb46](https://github.com/ofkm/arcane/commit/dbecb460bffed17089d3ae527b9e989b4549bc58) by @kmendell)
- use drawers on mobile and dialogs on desktop([89beadc](https://github.com/ofkm/arcane/commit/89beadc5dcdbcc03ccd4426e494803179a760a95) by @kmendell)
- better align glass ui in production builds([ed9b171](https://github.com/ofkm/arcane/commit/ed9b1715542fd145c7f9618fe77eff8cb1a00c24) by @kmendell)
- login screen styling ([#780](https://github.com/ofkm/arcane/pull/780) by @cabaucom376)
- bump the prod-dependencies group with 4 updates ([#784](https://github.com/ofkm/arcane/pull/784) by @dependabot[bot])
- bump actions/upload-artifact from 4 to 5 ([#782](https://github.com/ofkm/arcane/pull/782) by @dependabot[bot])
- bump actions/download-artifact from 5 to 6 ([#783](https://github.com/ofkm/arcane/pull/783) by @dependabot[bot])
- update dialog overflow ([#788](https://github.com/ofkm/arcane/pull/788) by @cabaucom376)
- use accent color for card header ([#789](https://github.com/ofkm/arcane/pull/789) by @cabaucom376)
- table styling ([#787](https://github.com/ofkm/arcane/pull/787) by @cabaucom376)
- run formatter([a89581e](https://github.com/ofkm/arcane/commit/a89581e2a3229c29bc6cd9628edbc3191ba0795c) by @kmendell)
- restore solid backgrounds for non-glass ui([38f919b](https://github.com/ofkm/arcane/commit/38f919b3e6fbe834ee0108a33bc94e0a068405e1) by @kmendell)
- use dropdown card component for group by project([b26f873](https://github.com/ofkm/arcane/commit/b26f87347697187fee4d8a717d10e17061a9f3bb) by @kmendell)
- use new ubuntu-slim runner for smaller workflows([51213a4](https://github.com/ofkm/arcane/commit/51213a40ed798a7b6f9124a75a6027e64d35c7ef) by @kmendell)
- revert ubuntu-slim workflows([6ead191](https://github.com/ofkm/arcane/commit/6ead191a36e5e38f06b6db8d87c0482d7b5d8a28) by @kmendell)
- bump validator.js to 13.15.20([db216dd](https://github.com/ofkm/arcane/commit/db216dd5383e2f53f8d3453868996a234d7a6e5d) by @kmendell)
- bump pnpm to 10.20.0([5241be7](https://github.com/ofkm/arcane/commit/5241be7aeb2aae2202d0e00a371cfe0d6426d3a0) by @kmendell)
- table cell newline wrapping fix ([#792](https://github.com/ofkm/arcane/pull/792) by @cabaucom376)
- bump the prod-dependencies group across 1 directory with 6 updates ([#794](https://github.com/ofkm/arcane/pull/794) by @dependabot[bot])
- bump @types/dockerode from 3.3.44 to 3.3.45 in the dev-dependencies group ([#785](https://github.com/ofkm/arcane/pull/785) by @dependabot[bot])
- change upgrader image tag to 'latest'([882edae](https://github.com/ofkm/arcane/commit/882edae20675cb23f22e33fd8e01b9219592b06b) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.6.0...v1.7.0

## v1.6.0

### New features

- redeisgned templates pages ([#648](https://github.com/ofkm/arcane/pull/648) by @cabaucom376)
- show project status reason ([#708](https://github.com/ofkm/arcane/pull/708) by @kmendell)
- configurable hover and pinned states for sidebar ([#720](https://github.com/ofkm/arcane/pull/720) by @kmendell)
- add glass effect ui preview (disabled by default) ([#733](https://github.com/ofkm/arcane/pull/733) by @kmendell)

### Bug fixes

- mobile navigation glitches and scrolling issues ([#709](https://github.com/ofkm/arcane/pull/709) by @kmendell)
- show users full name instead of username in mobile user card([0086f31](https://github.com/ofkm/arcane/commit/0086f314fecacd4f37794992f42d299b85b46502) by @kmendell)
- display toast at the top on mobile and tablet devices([80decef](https://github.com/ofkm/arcane/commit/80decefdf27621a8373a0b009da1cbed0736bc8b) by @kmendell)
- save button showing behind mobile nav bar([574e22c](https://github.com/ofkm/arcane/commit/574e22c6ec0ab2c6f6eb2df4cb8d2fff34df6ba4) by @kmendell)
- environment hostname text showing under select input on mobile sheet([ac0f1fa](https://github.com/ofkm/arcane/commit/ac0f1fa671a045aecd4792825d44b6af7eda16ff) by @kmendell)
- card headers not reactive to mode-watchers theme([6aad161](https://github.com/ofkm/arcane/commit/6aad16113316fbcea28c14785074f620fe363ae9) by @kmendell)
- display full image sha256 on image details page([2f0bab5](https://github.com/ofkm/arcane/commit/2f0bab53a9089f23ed00b4975109231e1b825f3c) by @kmendell)
- show customization sub routes in mobile navigation([07713ce](https://github.com/ofkm/arcane/commit/07713ced938195def6852ac8dc35d8f9d1b5f009) by @kmendell)
- mobile nav sheet not working on small desktop screens([14bd338](https://github.com/ofkm/arcane/commit/14bd338107b2e8136599599116fe88cd0fee015d) by @kmendell)
- velocity to open nav sheet in mobile view([3d436a1](https://github.com/ofkm/arcane/commit/3d436a13ff78f48d9922affdfd4d7e9d0e6deda6) by @kmendell)
- sub nav items now showing in hover mode([c60e954](https://github.com/ofkm/arcane/commit/c60e954a7ffd92319bd028111fccc3bd035c34d9) by @kmendell)
- include version in jwt for auth sessions after updaing the server ([#724](https://github.com/ofkm/arcane/pull/724) by @kmendell)
- update file permissions to 0644 for project and templatye file creations([ca66f44](https://github.com/ofkm/arcane/commit/ca66f44df33f8f5520776371b3c2303f4b9ff42e) by @kmendell)
- handle Docker socket GID conflict in entrypoint ([#735](https://github.com/ofkm/arcane/pull/735) by @jae-jae)
- hidden table coumns data still showing even if the column is hidden([aced2a6](https://github.com/ofkm/arcane/commit/aced2a6eefaaba89525b8cbfd180e826fac92891) by @kmendell)
- update icon import ([#737](https://github.com/ofkm/arcane/pull/737) by @cabaucom376)
- z-index of search icons on settings and customize pages([87af81c](https://github.com/ofkm/arcane/commit/87af81c68475c84acdfe46c62ae97e34370320a5) by @kmendell)
- sidebar items not expanding in non hover mode([515d442](https://github.com/ofkm/arcane/commit/515d4420ff3ef5e231b0175b9f388165a7929295) by @kmendell)

### Other

- add Deutsch files([31dfa46](https://github.com/ofkm/arcane/commit/31dfa46d96e254f3bc72d48e7b56d24da4fc20c4) by @kmendell)
- bump github.com/go-co-op/gocron/v2 from 2.16.6 to 2.17.0 in /backend in the backend-dependencies group ([#701](https://github.com/ofkm/arcane/pull/701) by @dependabot[bot])
- bump the prod-dependencies group with 3 updates ([#699](https://github.com/ofkm/arcane/pull/699) by @dependabot[bot])
- bump @types/node from 24.7.1 to 24.7.2 in the dev-dependencies group ([#700](https://github.com/ofkm/arcane/pull/700) by @dependabot[bot])
- restructure scripts directory([9cd3333](https://github.com/ofkm/arcane/commit/9cd3333f2744ef7f391a31f7049e8980e4ff0617) by @kmendell)
- service worker caching tweaks([86057f1](https://github.com/ofkm/arcane/commit/86057f1c96976e8237122c2734c5451a360b9b4e) by @kmendell)
- update runner tags([c04af97](https://github.com/ofkm/arcane/commit/c04af97593922143035586f499df9524d00d1a9b) by @kmendell)
- upgrade deps([614130a](https://github.com/ofkm/arcane/commit/614130aace9470669acc4c4af5da9f6a0099a225) by @kmendell)
- remove docker build cloud from ci/cd([3063dc1](https://github.com/ofkm/arcane/commit/3063dc161fa9a72f31cdbad2a7064cf0cdeb3b32) by @kmendell)
- pin runed to 0.34.0([2946ad7](https://github.com/ofkm/arcane/commit/2946ad79d0a40596be020cef2c4b431778ebb982) by @kmendell)
- fix linter([d6290b6](https://github.com/ofkm/arcane/commit/d6290b67823c29713ab3b2a6674f5c202b98f41c) by @kmendell)
- fix after last merge([4a73728](https://github.com/ofkm/arcane/commit/4a73728f12eb8410f3547a93b6cc58491fb4f275) by @kmendell)
- bump the dev-dependencies group with 2 updates ([#716](https://github.com/ofkm/arcane/pull/716) by @dependabot[bot])
- bump the prod-dependencies group across 1 directory with 3 updates ([#717](https://github.com/ofkm/arcane/pull/717) by @dependabot[bot])
- pin setup-node to latest commit hash of v5([4851729](https://github.com/ofkm/arcane/commit/48517296c3650059a0e5d705e7a0235541b5f652) by @kmendell)
- bump sveltekit-superforms from 2.27.3 to 2.27.4 in the npm_and_yarn group across 1 directory ([#719](https://github.com/ofkm/arcane/pull/719) by @dependabot[bot])
- consolidate build next workflows using matrix([5e4229b](https://github.com/ofkm/arcane/commit/5e4229b39bce53e1cb452505c4d80e7eb3fa8270) by @kmendell)
- build next images one after another([d06ec48](https://github.com/ofkm/arcane/commit/d06ec48070012393f59f547b1d14d28008f334b0) by @kmendell)
- use ubuntu-latest for workflow builds([e2e62b6](https://github.com/ofkm/arcane/commit/e2e62b6048ca75be27f9cfe1ebe9ba8abda59ec7) by @kmendell)
- unify project, env, and template file writing logic ([#725](https://github.com/ofkm/arcane/pull/725) by @kmendell)
- bump the dev-dependencies group with 2 updates ([#728](https://github.com/ofkm/arcane/pull/728) by @dependabot[bot])
- bump the prod-dependencies group with 5 updates ([#727](https://github.com/ofkm/arcane/pull/727) by @dependabot[bot])
- replace custom sheet with drawer component ([#726](https://github.com/ofkm/arcane/pull/726) by @kmendell)
- tweak dockerfile([e640439](https://github.com/ofkm/arcane/commit/e6404392c811bbf7dadd2c773f7f184c011c5360) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.5.2...v1.6.0

## v1.5.2

### Bug fixes

- remove custom timestamps and rely soley on dockers log timestamps([c69e00a](https://github.com/ofkm/arcane/commit/c69e00a30f9b546a3b095faef010bff746197e5d) by @kmendell)
- container metrics not respecting the cpu limit / count([f9840de](https://github.com/ofkm/arcane/commit/f9840de4f06cf5a844731af804b6b19d82bf0c8a) by @kmendell)
- registry credentials not reliably being passed to remote environments([31cfd54](https://github.com/ofkm/arcane/commit/31cfd540dbd7130876685f56055a361e9a7f1d68) by @kmendell)
- revert development compose deploy limits ([#697](https://github.com/ofkm/arcane/pull/697) by @cabaucom376)
- update registry template url to new domain([1ee3f1c](https://github.com/ofkm/arcane/commit/1ee3f1c7634b68dbb40969b30945659f18a71962) by @kmendell)

### Performance Improvements

- use service-worker and better caching headers to better manage cache problems after updates([3200b39](https://github.com/ofkm/arcane/commit/3200b395bcef1c7f9fee3954c8b327fbb3d023a9) by @kmendell)

### Other

- fix go import check([fd2a50b](https://github.com/ofkm/arcane/commit/fd2a50b49b4801f6fe682b3e878d64f2a87579fb) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.5.1...v1.5.2

## v1.5.1

### Bug fixes

- do not log \_app directory([a9efa58](https://github.com/ofkm/arcane/commit/a9efa586d5e20c3b6ea171adb6eccb7c9ef9c68e) by @kmendell)
- selected environment id not persisting across refreshes([d87db5b](https://github.com/ofkm/arcane/commit/d87db5b83cfa05c0a995dfb9a1bbf5219ad3e7c3) by @kmendell)
- accent color not reset after settings form reset([99fb83d](https://github.com/ofkm/arcane/commit/99fb83d273bcd4a4266a9ac8a735c67a1dc306d6) by @kmendell)
- project -> service back button not returning to project page([cbb6faa](https://github.com/ofkm/arcane/commit/cbb6faa9129cf5e9e950c635f3d0d68f2c9f459f) by @kmendell)
- rework project redeploy logic to use compose pull & compose up -d([a5e377b](https://github.com/ofkm/arcane/commit/a5e377bee5f1871133cd0fb5351758c4f12a43c4) by @kmendell)
- use project/container name in action toast messages([3a7ea34](https://github.com/ofkm/arcane/commit/3a7ea34e272d220b777642dc4a8134169867f711) by @kmendell)
- use accent color for code editor highlighter([ee6a0ad](https://github.com/ofkm/arcane/commit/ee6a0adb68fbb87386730351416811d57d702369) by @kmendell)
- proper light and dark modes for container terminal([5c624c1](https://github.com/ofkm/arcane/commit/5c624c1114b652c589ad8720aebd08130382800f) by @kmendell)
- tail container and project logs properly on all ws hubs([b861c19](https://github.com/ofkm/arcane/commit/b861c19757bcdbd52a4ee109e497a323900d0b66) by @kmendell)
- show exposed non published ports for containers([1dcc8b2](https://github.com/ofkm/arcane/commit/1dcc8b2c19dc7f53be28dedab276d3c850284f32) by @kmendell)
- log viewer column layout duplicating timestamps, and un-needed scrollbars([3a1aeb5](https://github.com/ofkm/arcane/commit/3a1aeb5b6b7cf26c92b9d39c5c7150f2c75f8946) by @kmendell)
- volumes not showing containers they are being used by([6eac860](https://github.com/ofkm/arcane/commit/6eac860bcc93f91b4d9d0708bbc1867f581377b3) by @kmendell)
- cache diskUsagePath setting to stop repeated database calls([4cd637b](https://github.com/ofkm/arcane/commit/4cd637b439bb19979eccfd99fcf4765e58f09ef8) by @kmendell)

### Other

- use parent layout settings to avoid duplicate api calls([fb89650](https://github.com/ofkm/arcane/commit/fb89650b37bb8756ecf3eb8febe6079ddf6d722b) by @kmendell)
- bump to 10.18.2([8812a58](https://github.com/ofkm/arcane/commit/8812a58d3e5f6978eaa861934f99ad4674c38bc7) by @kmendell)
- run formatter([57300b9](https://github.com/ofkm/arcane/commit/57300b9a5aac0ea3e1a413da2f9917099790ef21) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.5.0...v1.5.1

## v1.5.0

### New features

- docker socket proxy support via environment variable ([#616](https://github.com/ofkm/arcane/pull/616) by @Copilot)
- configurable disk usage path ([#650](https://github.com/ofkm/arcane/pull/650) by @kmendell)
- health status on project service card ([#658](https://github.com/ofkm/arcane/pull/658) by @kmendell)
- customizable accent color ([#678](https://github.com/ofkm/arcane/pull/678) by @kmendell)
- allow filtering events by severity([65c7c75](https://github.com/ofkm/arcane/commit/65c7c75d7f988e5fa59613abddf478ee13a2939a) by @kmendell)
- show volume size in table ([#685](https://github.com/ofkm/arcane/pull/685) by @kmendell)

### Bug fixes

- remove tag based update logic and only use digests ([#627](https://github.com/ofkm/arcane/pull/627) by @kmendell)
- allow both pkce and plain auth challenges([fb4ac74](https://github.com/ofkm/arcane/commit/fb4ac74c0897cb8a1eaabe54dd98a6fa88242d2e) by @kmendell)
- use 'up' and 'down' labels for project table actions([e9d8d38](https://github.com/ofkm/arcane/commit/e9d8d38507f9c5b22197e88f129f215ec155dfbc) by @kmendell)
- use proper --all filter for volume pruning([734015b](https://github.com/ofkm/arcane/commit/734015ba290d954c68349a3f65d8d873ac806155) by @kmendell)
- use correct response messages for container registry test ([#665](https://github.com/ofkm/arcane/pull/665) by @kmendell)
- memory leak in websocket connections ([#664](https://github.com/ofkm/arcane/pull/664) by @kmendell)
- default not able to be overidden([2d65952](https://github.com/ofkm/arcane/commit/2d65952525b5a94c19e107579aa817148cb3e068) by @kmendell)
- unable to set global env when ui config is disabled([dfb9192](https://github.com/ofkm/arcane/commit/dfb91924c57d5591aebb600843292cbfe94bc5e4) by @kmendell)
- project editor height on project creation page([7d1ff5b](https://github.com/ofkm/arcane/commit/7d1ff5b227636641a31ba64834d75fa6f753bee5) by @kmendell)
- add proper borders to event stat cards([4523985](https://github.com/ofkm/arcane/commit/45239859233d1185cdcf672113969682ef7a1c20) by @kmendell)

### Other

- fix ES translations ([#630](https://github.com/ofkm/arcane/pull/630) by @vsc55)
- bump the backend-dependencies group in /backend with 2 updates ([#646](https://github.com/ofkm/arcane/pull/646) by @dependabot[bot])
- move compose examples to seperate folder([aab7d3a](https://github.com/ofkm/arcane/commit/aab7d3ab966ab9b0697aeb9b93b3a11e5b752650) by @kmendell)
- update readme note([8f32754](https://github.com/ofkm/arcane/commit/8f32754f1e262334c9c4dd26f62c8c9ad29dfb32) by @kmendell)
- bump the prod-dependencies group with 4 updates ([#644](https://github.com/ofkm/arcane/pull/644) by @dependabot[bot])
- bump eslint from 9.36.0 to 9.37.0 in the dev-dependencies group ([#645](https://github.com/ofkm/arcane/pull/645) by @dependabot[bot])
- ensure proper handling of contexts and spec ([#647](https://github.com/ofkm/arcane/pull/647) by @kmendell)
- cleanup and simplify application bootstrap ([#651](https://github.com/ofkm/arcane/pull/651) by @kmendell)
- bump the prod-dependencies group with 4 updates ([#654](https://github.com/ofkm/arcane/pull/654) by @dependabot[bot])
- fix logic with e2e tests caching([f910e39](https://github.com/ofkm/arcane/commit/f910e3989104528e732921a53ca782133ab47629) by @kmendell)
- use up and down selectors([d3d0607](https://github.com/ofkm/arcane/commit/d3d060703a27b4301338764b59b855404db4bc22) by @kmendell)
- bump the dev-dependencies group with 2 updates ([#655](https://github.com/ofkm/arcane/pull/655) by @dependabot[bot])
- bump the prod-dependencies group with 3 updates ([#660](https://github.com/ofkm/arcane/pull/660) by @dependabot[bot])
- fix internal reponse of challenge manager([3d7187d](https://github.com/ofkm/arcane/commit/3d7187dda8b5b3cb578f010de6e593ca5b80b02c) by @kmendell)
- update readme with new logo([4b34d0c](https://github.com/ofkm/arcane/commit/4b34d0caa92ebb39c75217f91e03f18998c5c840) by @kmendell)
- serve images from backend vs static frontend assets ([#671](https://github.com/ofkm/arcane/pull/671) by @kmendell)
- bump the backend-dependencies group in /backend with 4 updates ([#667](https://github.com/ofkm/arcane/pull/667) by @dependabot[bot])
- bump the prod-dependencies group with 3 updates ([#666](https://github.com/ofkm/arcane/pull/666) by @dependabot[bot])
- bump @types/node from 24.7.0 to 24.7.1 in the dev-dependencies group ([#672](https://github.com/ofkm/arcane/pull/672) by @dependabot[bot])
- update pwa assets ([#673](https://github.com/ofkm/arcane/pull/673) by @kmendell)
- use docker build cloud([01a6dc2](https://github.com/ofkm/arcane/commit/01a6dc217eb0adaf02113376c35e109ecff75b77) by @kmendell)
- add docker build cloud for release and e2e tests([7a981ce](https://github.com/ofkm/arcane/commit/7a981ce1231c383460c03c42eecfc7462e1add2d) by @kmendell)
- remove docker build cloud for e2e tests([2675285](https://github.com/ofkm/arcane/commit/2675285f0013fb696bdd69ffb3e05c12108ff0e5) by @kmendell)
- improve types on loading indicator([2118d6f](https://github.com/ofkm/arcane/commit/2118d6fddcf7409b497728c85fe27db93a529465) by @kmendell)
- use root page for /customize route ([#675](https://github.com/ofkm/arcane/pull/675) by @kmendell)
- use new empty component([dad95bc](https://github.com/ofkm/arcane/commit/dad95bc371205816a22f7af123131c4dfe444904) by @kmendell)
- use shadcn spinner component ([#676](https://github.com/ofkm/arcane/pull/676) by @kmendell)
- update global variable input design([87f60d6](https://github.com/ofkm/arcane/commit/87f60d696b98651c8ae252e6d1d5b974cb461786) by @kmendell)
- bump github.com/quic-go/quic-go from 0.54.0 to 0.54.1 in /backend in the go_modules group across 1 directory ([#679](https://github.com/ofkm/arcane/pull/679) by @dependabot[bot])
- cleanup svelte components ([#681](https://github.com/ofkm/arcane/pull/681) by @kmendell)
- remove stat cards from users page([bfcfc84](https://github.com/ofkm/arcane/commit/bfcfc849ecfe2023caa5d074e854d1e4e5c3f502) by @kmendell)
- simplify stat card([319557e](https://github.com/ofkm/arcane/commit/319557eb723faa68a666af0175d8424bcb65881f) by @kmendell)
- skip volume test if no inuse volumes([324edbf](https://github.com/ofkm/arcane/commit/324edbf380969f9a396f139224b0225c851dffd3) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.4.0...v1.5.0

## v1.4.0

### New features

- interactive shell access to containers ([#611](https://github.com/ofkm/arcane/pull/611) by @Copilot)
- container stats websocket, and overhaul ([#612](https://github.com/ofkm/arcane/pull/612) by @kmendell)
- configure settings on environments via the web ui ([#613](https://github.com/ofkm/arcane/pull/613) by @kmendell)
- global compose and env defaults configuration ([#617](https://github.com/ofkm/arcane/pull/617) by @kmendell)
- global environment variables ([#620](https://github.com/ofkm/arcane/pull/620) by @cabaucom376)
- mobile responsive tables ([#597](https://github.com/ofkm/arcane/pull/597) by @cabaucom376)
- option to group containers by project ([#625](https://github.com/ofkm/arcane/pull/625) by @cabaucom376)

### Bug fixes

- remove trailing slashing for all resource links([1d2e41c](https://github.com/ofkm/arcane/commit/1d2e41c0030b29bedb2ecb93cdc5740c88c32b52) by @kmendell)
- only show docker / general settings on environment page([57cff79](https://github.com/ofkm/arcane/commit/57cff793ba3cd32b6c4d3e3bdcb0c4a5d4d470ec) by @kmendell)
- add missing context([ba4d20b](https://github.com/ofkm/arcane/commit/ba4d20b78a252a17ebfc479841e5566411e60671) by @kmendell)

### Other

- fix locators for container tests([10edce8](https://github.com/ofkm/arcane/commit/10edce81d7c40111cb1701d3ab658fbf8a6f912b) by @kmendell)
- bump the prod-dependencies group with 4 updates ([#614](https://github.com/ofkm/arcane/pull/614) by @dependabot[bot])
- update readme screenshot([a18e3c0](https://github.com/ofkm/arcane/commit/a18e3c0090a27de6c608aeeb9d6ec11a53313f66) by @kmendell)
- bump the backend-dependencies group in /backend with 2 updates ([#623](https://github.com/ofkm/arcane/pull/623) by @dependabot[bot])
- bump the prod-dependencies group with 4 updates ([#622](https://github.com/ofkm/arcane/pull/622) by @dependabot[bot])
- bump the dev-dependencies group across 1 directory with 2 updates ([#621](https://github.com/ofkm/arcane/pull/621) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.3.0...v1.4.0

## v1.3.0

### New features

- mobile navigation ([#537](https://github.com/ofkm/arcane/pull/537) by @cabaucom376)
- redesigned dashboard stats and docker info cards ([#607](https://github.com/ofkm/arcane/pull/607) by @kmendell)

### Bug fixes

- correct display of user label in event details ([#563](https://github.com/ofkm/arcane/pull/563) by @neilsb)
- use display: fullscreen for app.webmanifest([d711d44](https://github.com/ofkm/arcane/commit/d711d44831e740be72f5e87c43e64805fe3ce12a) by @kmendell)
- refresh container list when environment changes ([#573](https://github.com/ofkm/arcane/pull/573) by @neilsb)
- environment handler not registering correctly([05a1806](https://github.com/ofkm/arcane/commit/05a180686c7cd2aaab4b1f2cb4912d73ff70f67a) by @kmendell)
- remove unused argument for environment handler([b3effbb](https://github.com/ofkm/arcane/commit/b3effbbad1bc65e75088b70998fcc66c4711eb08) by @kmendell)
- add work directory and config files labels to projects([1c25aa8](https://github.com/ofkm/arcane/commit/1c25aa840f59c6f9392b7e28dec9373c8e84534c) by @kmendell)
- properly align login screen elements when only oidc is enabled([4aeb845](https://github.com/ofkm/arcane/commit/4aeb845d5289cc0580a918fa045b08553324562f) by @kmendell)
- sort and filter properly using docker api ([#593](https://github.com/ofkm/arcane/pull/593) by @kmendell)
- project title not saving([fe4e8b4](https://github.com/ofkm/arcane/commit/fe4e8b43a4160a56470c1082eef2e3822fdb0bce) by @kmendell)
- use live project status vs stored value([1426374](https://github.com/ofkm/arcane/commit/14263744ebbc899b649fc205316dfe00599c4f84) by @kmendell)
- image update item not retreving the correct update data([d6c449c](https://github.com/ofkm/arcane/commit/d6c449cabae66a87a94e31d7ebf604283e5a9568) by @kmendell)
- skip onboarding when UI configuration is disabled ([#602](https://github.com/ofkm/arcane/pull/602) by @kmendell)
- pass registry credentials to environments ([#603](https://github.com/ofkm/arcane/pull/603) by @kmendell)
- remove trailing slash on projectId route([f824aa4](https://github.com/ofkm/arcane/commit/f824aa4d4dc87145a0ad771c2ce9567f25a7f807) by @kmendell)
- use correct destructive variant for registry delete item([cd4a49b](https://github.com/ofkm/arcane/commit/cd4a49ba5b352e36f3b672161a9024d7b871c3a7) by @kmendell)
- use correct status badge for container registry table([9fdbe02](https://github.com/ofkm/arcane/commit/9fdbe025de0bf4bb68129b6f1c09a65a17bd2c0f) by @kmendell)
- restrict docker dialog to screen bounds([2f74a3e](https://github.com/ofkm/arcane/commit/2f74a3e74df15d4992a00bb568437b1e09c79761) by @kmendell)

### Other

- bump @playwright/test from 1.55.0 to 1.55.1 in the dev-dependencies group ([#560](https://github.com/ofkm/arcane/pull/560) by @dependabot[bot])
- bump the prod-dependencies group across 1 directory with 5 updates ([#565](https://github.com/ofkm/arcane/pull/565) by @dependabot[bot])
- bump github.com/go-co-op/gocron/v2 from 2.16.5 to 2.16.6 in /backend in the backend-dependencies group ([#570](https://github.com/ofkm/arcane/pull/570) by @dependabot[bot])
- generalize environment routes into individual handlers ([#568](https://github.com/ofkm/arcane/pull/568) by @kmendell)
- non env endpoints registered before env middleware ([#580](https://github.com/ofkm/arcane/pull/580) by @kmendell)
- bump the prod-dependencies group across 1 directory with 5 updates ([#577](https://github.com/ofkm/arcane/pull/577) by @dependabot[bot])
- use coreos/go-oidc library for oidc auth([80317bb](https://github.com/ofkm/arcane/commit/80317bbf9301cd70d9a2e5900643650a359c5eb8) by @kmendell)
- add APP_URL to .env.dev([17738b1](https://github.com/ofkm/arcane/commit/17738b181af781c9045ba6ab7147d485adaf2fb8) by @kmendell)
- improve ui consistency and maintainability ([#582](https://github.com/ofkm/arcane/pull/582) by @cabaucom376)
- bump @codemirror/view from 6.38.3 to 6.38.4 in the prod-dependencies group ([#594](https://github.com/ofkm/arcane/pull/594) by @dependabot[bot])
- update package manager to 10.17.1([6b287e8](https://github.com/ofkm/arcane/commit/6b287e8accbac215897514b87766c2fcf8f52c69) by @kmendell)
- add CODEOWNERS([c621fab](https://github.com/ofkm/arcane/commit/c621fab260156eb757bb0f81c5ac9b422034ca00) by @kmendell)
- tweak the styling of resource detail pages ([#595](https://github.com/ofkm/arcane/pull/595) by @cabaucom376)
- enhance the development pipeline by incorporating caching and troubleshooting tools ([#596](https://github.com/ofkm/arcane/pull/596) by @cabaucom376)
- bump typescript-eslint from 8.44.1 to 8.45.0 in the prod-dependencies group ([#599](https://github.com/ofkm/arcane/pull/599) by @dependabot[bot])
- bump @types/node from 24.5.2 to 24.6.0 in the dev-dependencies group ([#598](https://github.com/ofkm/arcane/pull/598) by @dependabot[bot])
- bump the dev-dependencies group with 2 updates ([#606](https://github.com/ofkm/arcane/pull/606) by @dependabot[bot])
- bump the prod-dependencies group with 3 updates ([#605](https://github.com/ofkm/arcane/pull/605) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.2.2...v1.3.0

## v1.2.2

### Bug fixes

- container registry test connection not checking the correct endpoint([9d2c251](https://github.com/ofkm/arcane/commit/9d2c2513a2f6b610d895002af00ade1a0f1c0cc5) by @kmendell)
- project save button not the correct size([7872080](https://github.com/ofkm/arcane/commit/787208046bebf153ad2fbc807f921a119e60723f) by @kmendell)
- use correct headers and cors values for websockets ([#553](https://github.com/ofkm/arcane/pull/553) by @kmendell)
- remove project updater logic, prune images after updating ([#556](https://github.com/ofkm/arcane/pull/556) by @kmendell)
- don't override env vars with default settings ([#558](https://github.com/ofkm/arcane/pull/558) by @kmendell)
- use correct json body for system prune([13e35fd](https://github.com/ofkm/arcane/commit/13e35fdcb7541bdfcecc8f85a01802d50cf723f9) by @kmendell)

### Performance Improvements

- optimize dockerfile([f2e8bd3](https://github.com/ofkm/arcane/commit/f2e8bd375f2b8f4c852b13d235d72f15f9bdf411) by @kmendell)

### Other

- add pull request title validation([e129344](https://github.com/ofkm/arcane/commit/e1293448843f429cd6510594575ec564a581a68c) by @kmendell)
- add recommended extensions([539e00b](https://github.com/ofkm/arcane/commit/539e00ba00b668b5ff573a9b36d354782b03f7a0) by @kmendell)
- .github/workflows: Migrate workflows to Blacksmith runners ([#555](https://github.com/ofkm/arcane/pull/555) by @blacksmith-sh[bot])
- extract digest retrieval logic into a separate function([5b012ff](https://github.com/ofkm/arcane/commit/5b012ffa51a237eeb3efdad1c09ce1180abade07) by @kmendell)
- remove blacksmith runners([0b4fee5](https://github.com/ofkm/arcane/commit/0b4fee5309cf9b5e5153337e59495b70562869cb) by @kmendell)
- fix go linter([274cb4a](https://github.com/ofkm/arcane/commit/274cb4af8ca9ee24624ab642fc601a278880fcb7) by @kmendell)
- ignore linter on init function([b3d5974](https://github.com/ofkm/arcane/commit/b3d5974fd9d4d54476265ee4bab6e8e1e9b9385f) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.2.1...v1.2.2

## v1.2.1

### Bug fixes

- use correct settings return type([02db09a](https://github.com/ofkm/arcane/commit/02db09a0402c62087cf3a6aa89b80fe684b3f9d9) by @kmendell)
- use correct running container count in dashboard metric([98a9cfa](https://github.com/ofkm/arcane/commit/98a9cfafb5505553252fc88b4f45dbf3d7ae3eb4) by @kmendell)
- show correct stats for remote environments on dashboard ([#549](https://github.com/ofkm/arcane/pull/549) by @kmendell)

### Dependencies

- bump the backend-dependencies group in /backend with 3 updates ([#540](https://github.com/ofkm/arcane/pull/540) by @dependabot[bot])
- bump the prod-dependencies group with 6 updates ([#548](https://github.com/ofkm/arcane/pull/548) by @dependabot[bot])

### Other

- fix changelog with correct information([f20de40](https://github.com/ofkm/arcane/commit/f20de405d07377a5d0974a37f6938047c5bfa108) by @kmendell)
- bump the prod-dependencies group with 6 updates ([#538](https://github.com/ofkm/arcane/pull/538) by @dependabot[bot])
- bump the dev-dependencies group across 1 directory with 3 updates ([#545](https://github.com/ofkm/arcane/pull/545) by @dependabot[bot])
- add concurrency settings to E2E tests workflow([fe7ee76](https://github.com/ofkm/arcane/commit/fe7ee76dec653fc7f00874b26d613e903e138234) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.2.0...v1.2.1

## v1.2.0

### New features

- analytics plugin for number of instances ([#483](https://github.com/ofkm/arcane/pull/483) by @kmendell)
- use websockets for streaming logs ([#495](https://github.com/ofkm/arcane/pull/495) by @kmendell)
- use websockets for dashboard stats ([#496](https://github.com/ofkm/arcane/pull/496) by @kmendell)
- add pull progress popover when deploying project ([#512](https://github.com/ofkm/arcane/pull/512) by @kmendell)
- add build cache checkbox to prune dialog([5db08fc](https://github.com/ofkm/arcane/commit/5db08fc2ea41630cac69ba15c42bfcda885d4f83) by @kmendell)
- screen responsive navigation ([#516](https://github.com/ofkm/arcane/pull/516) by @cabaucom376)
- redesigned projects page ([#464](https://github.com/ofkm/arcane/pull/464) by @kmendell)
- settings page ui refresh ([#518](https://github.com/ofkm/arcane/pull/518) by @cabaucom376)
- ui configuration from env variables ([#526](https://github.com/ofkm/arcane/pull/526) by @kmendell)
- support PWA icons ([#529](https://github.com/ofkm/arcane/pull/529) by @cabaucom376)

### Bug fixes

- update default admin user printed in logs, also print the default admin password on first run([5d3a66c](https://github.com/ofkm/arcane/commit/5d3a66cdce07cb8cd509be729a880a8e81877ac9) by @kmendell)
- update network usage detection to account for networks in use([4170985](https://github.com/ofkm/arcane/commit/417098513f0621bcc2e4cd7c7040994a4187a702) by @kmendell)
- use distribution reference for image digests ([#484](https://github.com/ofkm/arcane/pull/484) by @kmendell)
- load working directory before dotenv for projects([232d62e](https://github.com/ofkm/arcane/commit/232d62ec19c191873861e31bfb27be08401fa512) by @kmendell)
- correctly validate and parse compose projects on load ([#492](https://github.com/ofkm/arcane/pull/492) by @kmendell)
- reload interface when switching environments([53c0aa4](https://github.com/ofkm/arcane/commit/53c0aa43dc7d43582a4b64ef3a4618613178d004) by @kmendell)
- dashboard not showing remote environment information([3a7b858](https://github.com/ofkm/arcane/commit/3a7b858a89dee7948326542796afdcbfa993bf9b) by @kmendell)
- image polling value allows any number ([#501](https://github.com/ofkm/arcane/pull/501) by @kmendell)
- password change not being accepted by the backend([e82b114](https://github.com/ofkm/arcane/commit/e82b11489acd8d790ed8573ba32079561d8ccf97) by @kmendell)
- use better wording on project action buttons and redploy dialog([bb25ac2](https://github.com/ofkm/arcane/commit/bb25ac240327054a444d220b721f33af98ff3179) by @kmendell)
- only watch env or compose files in filesystem watcher job([c957681](https://github.com/ofkm/arcane/commit/c957681dc46e43e7f963d22a4721499056def220) by @kmendell)
- templates wouldnt allow empty files to be loaded in the ui([33b8303](https://github.com/ofkm/arcane/commit/33b8303b09b126de76bb008eae5be2ec6e6336f2) by @kmendell)
- use projectId for saving instead of projectName([1cb7ab2](https://github.com/ofkm/arcane/commit/1cb7ab2f93a86f281903e3b72726e6c5e9be4794) by @kmendell)
- ignore root files in template directory([637460a](https://github.com/ofkm/arcane/commit/637460ab4628719a298d7790e57193da084107dd) by @kmendell)
- minor styling issue ([#528](https://github.com/ofkm/arcane/pull/528) by @cabaucom376)
- dont skip .env resolution([d8af378](https://github.com/ofkm/arcane/commit/d8af378f04dd1081f51d9aa3f06f81cdeae2b65d) by @kmendell)

### Performance Improvements

- improve websocket logs performance ([#534](https://github.com/ofkm/arcane/pull/534) by @kmendell)

### Dependencies

- bump the prod-dependencies group with 4 updates ([#480](https://github.com/ofkm/arcane/pull/480) by @dependabot[bot])
- bump the backend-dependencies group across 1 directory with 2 updates([ec7e6cb](https://github.com/ofkm/arcane/commit/ec7e6cb725e7cab70a6c9cd0da5664c4dba5d3a1) by @dependabot[bot])
- bump the backend-dependencies group across 1 directory with 2 updates ([#485](https://github.com/ofkm/arcane/pull/485) by @dependabot[bot])
- bump the prod-dependencies group with 7 updates ([#522](https://github.com/ofkm/arcane/pull/522) by @dependabot[bot])

### Other

- add service unit tests([99e8a68](https://github.com/ofkm/arcane/commit/99e8a68d87dcc815d3b4b66e5998a77cfa7451ab) by @kmendell)
- fix lints in tests([d3d50fb](https://github.com/ofkm/arcane/commit/d3d50fbf943b9bdb1b8804ae8e3f8fbfbf30731f) by @kmendell)
- move the app version check to the backend ([#473](https://github.com/ofkm/arcane/pull/473) by @kmendell)
- inject default http client into services([441f8a4](https://github.com/ofkm/arcane/commit/441f8a429798c250c9cf52442ed7a883740d2582) by @kmendell)
- make helper in loading projects([694607c](https://github.com/ofkm/arcane/commit/694607c4a4e7b5a2de916e28ece7372435b00431) by @kmendell)
- bump @types/node in the dev-dependencies group([e9f2f74](https://github.com/ofkm/arcane/commit/e9f2f7444bd5efe18da4251cc544b6c798e4f148) by @dependabot[bot])
- bump @types/node from 24.3.1 to 24.4.0 in the dev-dependencies group ([#481](https://github.com/ofkm/arcane/pull/481) by @dependabot[bot])
- use correct analytics host([c44aaec](https://github.com/ofkm/arcane/commit/c44aaec2b92bf191a5e684624f38bbff9c25a5fd) by @kmendell)
- bump @types/node from 24.4.0 to 24.5.0 in the dev-dependencies group ([#494](https://github.com/ofkm/arcane/pull/494) by @dependabot[bot])
- bump the prod-dependencies group across 1 directory with 3 updates ([#499](https://github.com/ofkm/arcane/pull/499) by @dependabot[bot])
- add download docker script([d61d12a](https://github.com/ofkm/arcane/commit/d61d12a95e04d9428d7f98f9681a2e2af4c0c7c4) by @kmendell)
- use compose-go for project releated functions ([#508](https://github.com/ofkm/arcane/pull/508) by @kmendell)
- add ARG TARGETARCH back to static docker files([86e799f](https://github.com/ofkm/arcane/commit/86e799f288c784c2b9534a8a9b7711a868e0aeee) by @kmendell)
- bump the prod-dependencies group with 3 updates ([#504](https://github.com/ofkm/arcane/pull/504) by @dependabot[bot])
- container-based development workflow with hot reload and VS Code integration ([#509](https://github.com/ofkm/arcane/pull/509) by @cabaucom376)
- cleanup go module([932824c](https://github.com/ofkm/arcane/commit/932824c1ba805a663512b8c19fa87330253dcd93) by @kmendell)
- Auto close VSCode terminals when tasks are finished ([#511](https://github.com/ofkm/arcane/pull/511) by @cabaucom376)
- include version in changelog([80fd46e](https://github.com/ofkm/arcane/commit/80fd46eea69ee92c082288361215b18a9e942900) by @kmendell)
- use local build for arcane-agent([f9a962e](https://github.com/ofkm/arcane/commit/f9a962e63ed4e7e7b10e1951726c6605fc4fe83f) by @kmendell)
- split logic for stats ws([d43a256](https://github.com/ofkm/arcane/commit/d43a25650692290b7b9ca03e30c6fb802ad4c2ac) by @kmendell)
- bump svelte from 5.38.10 to 5.39.1 in the prod-dependencies group ([#513](https://github.com/ofkm/arcane/pull/513) by @dependabot[bot])
- bump the dev-dependencies group with 2 updates ([#505](https://github.com/ofkm/arcane/pull/505) by @dependabot[bot])
- add merge conflict labeler action([04a6c2b](https://github.com/ofkm/arcane/commit/04a6c2b313a1815ff41dbf536ab9db0101602886) by @kmendell)
- simplify filesystem watcher([ae159f9](https://github.com/ofkm/arcane/commit/ae159f9d38faf191f9f64cc6db31455162fb4947) by @kmendell)
- cleanup sidebar translation keys([b5615c4](https://github.com/ofkm/arcane/commit/b5615c449a996516f6bc0037b5670310c5bed193) by @kmendell)
- fix updated sidebar text([2440475](https://github.com/ofkm/arcane/commit/24404754d98820c1fddf6c890289a3089b471337) by @kmendell)
- update projects header to new key([4912746](https://github.com/ofkm/arcane/commit/49127464754cd920e3215790ca375b543dfbbe5a) by @kmendell)
- bump vite from 7.1.5 to 7.1.6 in the dev-dependencies group ([#521](https://github.com/ofkm/arcane/pull/521) by @dependabot[bot])
- cleanup template service ([#523](https://github.com/ofkm/arcane/pull/523) by @kmendell)
- remove dead and unused code ([#525](https://github.com/ofkm/arcane/pull/525) by @kmendell)
- use git cliff for releases (thanks pocket-id :))([d742817](https://github.com/ofkm/arcane/commit/d742817ccd9c01abeaed366bb87c1576f67e4f0f) by @kmendell)
- refine settings pages ([#532](https://github.com/ofkm/arcane/pull/532) by @cabaucom376)
- update cliff.toml to include deps([9101ca3](https://github.com/ofkm/arcane/commit/9101ca3113edb284b0c188128e611a86f00c06df) by @kmendell)
- fix builds for release([191ffc1](https://github.com/ofkm/arcane/commit/191ffc1bc0b713f9114ec7e0bb6904efa9dbf6ad) by @kmendell)
- only build mac binaires on mac host([b60a87d](https://github.com/ofkm/arcane/commit/b60a87d2c4d3369c25ee45f475495cb737f1aea9) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.1.0...v1.2.0

## v1.1.0

### New features

- persistent table filters, page size, and column headers ([#449](https://github.com/ofkm/arcane/pull/449) by @kmendell)
- move quick actions to the header for more simplified look([f0b43b6](https://github.com/ofkm/arcane/commit/f0b43b67f645c1ef842e5ce215dd8e8c349fe573) by @kmendell)
- container port links and overview ([#457](https://github.com/ofkm/arcane/pull/457) by @kmendell)
- allow underscores in project names([2b464db](https://github.com/ofkm/arcane/commit/2b464db4a851eaba3e88295237f0be0b7f350815) by @kmendell)
- add usage badge to network table([6019045](https://github.com/ofkm/arcane/commit/60190456dd4687ac360610dd3c9a941c7d36d2a3) by @kmendell)

### Bug fixes

- check for updates only checking the current page of images([0da46a0](https://github.com/ofkm/arcane/commit/0da46a046aabfcc2721996583a8ad73ccf07277c) by @kmendell)
- do not recursive chown the /app/data/projects directory in entrypoint([368612a](https://github.com/ofkm/arcane/commit/368612a8f072e59d63745a700f6de9f8c588b033) by @kmendell)
- make auto-update off by defualt on fresh installs([129c5c5](https://github.com/ofkm/arcane/commit/129c5c5e1f8e69efbc8b9af496baa56046e3b6e4) by @kmendell)
- dont allow the auto updater to update arcane it self([4b0931e](https://github.com/ofkm/arcane/commit/4b0931e52935580d3040aced090ce8c39850d51b) by @kmendell)
- do not stop arcanes container it self when using the quick action([0166084](https://github.com/ofkm/arcane/commit/016608442b052df71ede8c94dff1346c4e4f6551) by @kmendell)
- project save button not using the correct styles([9825c4a](https://github.com/ofkm/arcane/commit/9825c4aa15a59c626580e5aa6f6d39cc23843613) by @kmendell)
- use correct time for auto update job([e7a5a31](https://github.com/ofkm/arcane/commit/e7a5a3173f8f24ceccf34497915e1b845d377b43) by @kmendell)
- use correct running container count on dashboard([3dad327](https://github.com/ofkm/arcane/commit/3dad32721a0e53e6f44e2f73959e1d315835d36a) by @kmendell)
- projects are not searchable([31ce3e9](https://github.com/ofkm/arcane/commit/31ce3e9866981f16cb2e838c7e419ef332c67249) by @kmendell)
- add /api/health endpoint to agent mode([83f0bc0](https://github.com/ofkm/arcane/commit/83f0bc0b3305ecbc420b05968bfe79f3dd47c344) by @kmendell)
- update banner link not clickable([69e95e0](https://github.com/ofkm/arcane/commit/69e95e0457f5a317f1b7928039bd3719dd70471d) by @kmendell)
- allow use of the local templates directory ([#462](https://github.com/ofkm/arcane/pull/462) by @kmendell)
- reschedule jobs when polling or autoupdate job settings is changed([5c3f168](https://github.com/ofkm/arcane/commit/5c3f1687dd6ab5dfb06526fb2af9b40693e60b2c) by @kmendell)

### Dependencies

- bump the prod-dependencies group across 1 directory with 6 updates ([#446](https://github.com/ofkm/arcane/pull/446) by @dependabot[bot])

### Other

- add newer zsh release script([f91fe88](https://github.com/ofkm/arcane/commit/f91fe88ee120bcfc6e72e19b7bfe8999cc919aa3) by @kmendell)
- bump package manager version to pnpm 10.16.0([1313e54](https://github.com/ofkm/arcane/commit/1313e54c3680da9ec909b2a56e89f916e43b9ac3) by @kmendell)
- remove un-needed alert for auto update and polling enabled([f2606b7](https://github.com/ofkm/arcane/commit/f2606b750af2c8f2d6cd500590073f87ae1d6886) by @kmendell)
- cleanup old service port logic on compose page([34b87c7](https://github.com/ofkm/arcane/commit/34b87c767be9cd81eb2f2d38f1772c5b6f880e1b) by @kmendell)
- fix linter([4f1c9a9](https://github.com/ofkm/arcane/commit/4f1c9a9d8cd2c7e188e8369e3593e39732310554) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.0.2...v1.1.0

## v1.0.2

### Bug fixes

- streamline image reference handling by stripping digests and ensuring tags([c2a3b7d](https://github.com/ofkm/arcane/commit/c2a3b7d566b0590bc2b7e6cd9af5d79a5d20192b) by @kmendell)
- volume usage displays incorrectly([eb92b4f](https://github.com/ofkm/arcane/commit/eb92b4f3d0862cfa3848adadf7dc393fa9c99746) by @kmendell)
- dashboard meters not using consistant styling in light/dark mode([21a93f5](https://github.com/ofkm/arcane/commit/21a93f528ff53fc830d0504f7994ff932503d3c6) by @kmendell)
- update layout of sidebar and fix the missing label for language selector([2150088](https://github.com/ofkm/arcane/commit/215008860f781ca79c203b295ce04b674222d941) by @kmendell)
- show correct counts for stat cards ([#437](https://github.com/ofkm/arcane/pull/437) by @kmendell)
- update learn more link for templates page([60e3d9b](https://github.com/ofkm/arcane/commit/60e3d9bba72533963599517e2cbf48941443c080) by @kmendell)
- remove extra image id cell in image table([d288295](https://github.com/ofkm/arcane/commit/d288295360eda0286237b8586d257aae691a59d9) by @kmendell)
- volume usage filters not filtering volumes([2d8437d](https://github.com/ofkm/arcane/commit/2d8437dc41b772074fcc8a34b8e471a77baa497d) by @kmendell)
- image pruning not respecting selected prune mode([e8b9207](https://github.com/ofkm/arcane/commit/e8b9207fafeea1526513d6f51abed1751c6a3d88) by @kmendell)

### Dependencies

- bump actions/attest-build-provenance from 2 to 3 ([#410](https://github.com/ofkm/arcane/pull/410) by @dependabot[bot])
- bump the go_modules group across 1 directory with 2 updates ([#412](https://github.com/ofkm/arcane/pull/412) by @dependabot[bot])
- bump the backend-dependencies group in /backend with 9 updates ([#414](https://github.com/ofkm/arcane/pull/414) by @dependabot[bot])
- bump the frontend-major-updates group with 2 updates ([#421](https://github.com/ofkm/arcane/pull/421) by @dependabot[bot])
- bump actions/download-artifact from 4 to 5 ([#411](https://github.com/ofkm/arcane/pull/411) by @dependabot[bot])
- bump the backend-dependencies group in /backend with 2 updates ([#436](https://github.com/ofkm/arcane/pull/436) by @dependabot[bot])

### Other

- fix release script([bf03a23](https://github.com/ofkm/arcane/commit/bf03a23184e7d1fc8f80c6f07d2fa3d9a5f52f70) by @kmendell)
- fix changelog([4882ad4](https://github.com/ofkm/arcane/commit/4882ad48cc7f2c733b0f0ae92fca838ad04ca156) by @kmendell)
- add discord link([2bfe94a](https://github.com/ofkm/arcane/commit/2bfe94af2e9fcfa267170fdda8b9c4bc295398ff) by @kmendell)
- update docker-compose.yml ([#426](https://github.com/ofkm/arcane/pull/426) by @sugarfunk)
- update agent docker compose([a7d464f](https://github.com/ofkm/arcane/commit/a7d464f036a84b7e2785d38773c39dfd1566b408) by @kmendell)
- bump the dev-dependencies group with 5 updates ([#420](https://github.com/ofkm/arcane/pull/420) by @dependabot[bot])
- remove 1.0 feedback issue([6b3f073](https://github.com/ofkm/arcane/commit/6b3f073b5eeacee159d4cfbc0450ea95f0c91966) by @kmendell)
- bump the prod-dependencies group with 13 updates ([#419](https://github.com/ofkm/arcane/pull/419) by @dependabot[bot])
- add Chinese files([e62083c](https://github.com/ofkm/arcane/commit/e62083c57c8dba0fe3666980579729a978365f17) by @kmendell)
- fix go linter([2bb66a0](https://github.com/ofkm/arcane/commit/2bb66a00b267f4800d249bd40f3d3f19fab6b545) by @kmendell)
- fix svelte check issues for code editor([2fc6c3b](https://github.com/ofkm/arcane/commit/2fc6c3ba5d2bb45958960cc086c8ecdede84aaf8) by @kmendell)
- make action buttons bindable([7b1c8f3](https://github.com/ofkm/arcane/commit/7b1c8f3e3053cc5ce01fadcd5f263f0074f58046) by @kmendell)
- refcator release workflow to have builds run in parallel([583c767](https://github.com/ofkm/arcane/commit/583c767fa44cb179664b7cd85267e892b8b04b31) by @kmendell)
- add Esperanto and French files([1daa17e](https://github.com/ofkm/arcane/commit/1daa17e953195a525300d6f34549dc019ac4c6cf) by @kmendell)
- update french name([6d9f43f](https://github.com/ofkm/arcane/commit/6d9f43f7b5587f4eca39275b4f65fa0d95281e34) by @kmendell)
- add missing translation([b308d36](https://github.com/ofkm/arcane/commit/b308d36cbed722e968c438342f41e70fe7b9eb70) by @kmendell)
- bump the prod-dependencies group with 3 updates ([#433](https://github.com/ofkm/arcane/pull/433) by @dependabot[bot])
- bump eslint-plugin-svelte from 3.12.2 to 3.12.3 in the dev-dependencies group ([#434](https://github.com/ofkm/arcane/pull/434) by @dependabot[bot])
- consolidate registry logic into a cleaner structure ([#443](https://github.com/ofkm/arcane/pull/443) by @kmendell)
- fix publish-release setp in releae workflow([a7ac9dc](https://github.com/ofkm/arcane/commit/a7ac9dc52937e67c4b32c91a0615e665e7aa2b43) by @kmendell)
- login before container attestations([eeb1d63](https://github.com/ofkm/arcane/commit/eeb1d63c887e94dda2a86180c3afc24fb0428026) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.0.1...v1.0.2

## v1.0.1

### Bug fixes

- register project handler to fix projects not pulling([038ebf6](https://github.com/ofkm/arcane/commit/038ebf61e9e8bff6ec899e9591e9c6fdb4c3db86) by @kmendell)
- onboarding not showing on fresh installs([51fa03a](https://github.com/ofkm/arcane/commit/51fa03ac6e61e5820963208c5e16977ccbfb9bd5) by @kmendell)
- onboarding flow not using correct values([c75839c](https://github.com/ofkm/arcane/commit/c75839c7d9910a71da971b87b9745af24fc8adb5) by @kmendell)
- use non secure cookie if running on http([fb2e6d9](https://github.com/ofkm/arcane/commit/fb2e6d9fd61918b615fabc45f42400ca10e6660c) by @kmendell)
- allow both http and https cookie names([b3b9f71](https://github.com/ofkm/arcane/commit/b3b9f7159ed51e388dbd208b070f35ded6ec48df) by @kmendell)

### Dependencies

- bump actions/setup-go from 5 to 6 ([#418](https://github.com/ofkm/arcane/pull/418) by @dependabot[bot])
- bump actions/cache from 3 to 4 ([#408](https://github.com/ofkm/arcane/pull/408) by @dependabot[bot])
- bump devalue to 5.3.2([5bb0880](https://github.com/ofkm/arcane/commit/5bb08809f5f4a6de80a6b8945e3992287dcb2d44) by @kmendell)

### Other

- fix dependabot paths([197ca6c](https://github.com/ofkm/arcane/commit/197ca6cfcb2d78869240d82d7586edc4fa4ce090) by @kmendell)
- use static build for agent-next image([75f14fd](https://github.com/ofkm/arcane/commit/75f14fda40767a0b85833120e9578148a075abc3) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v1.0.0...v1.0.1

## v1.0.0

### Bug fixes

- project files not removed when deleteing from the ui([65c93c6](https://github.com/ofkm/arcane/commit/65c93c6f91f9ed922f5584d158264c80f4607385) by @kmendell)

### Other

- update workflow to set dockerfile path([3f21d64](https://github.com/ofkm/arcane/commit/3f21d64661678fb12556eb7b8c0873b2f70ab2fd) by @kmendell)
- add agent preview workflow([f5e838d](https://github.com/ofkm/arcane/commit/f5e838dcb1f83c804abc21ddc5071f6f006b273c) by @kmendell)
- combined preview workflows([52386d9](https://github.com/ofkm/arcane/commit/52386d9ef2855baea6d486e8f748ef166a58fed3) by @kmendell)
- refactor encryption logic([3e59fc5](https://github.com/ofkm/arcane/commit/3e59fc54bda01bcdedeae8dc7f441905fe99a11b) by @kmendell)
- move health check to dedicated api endpoint([d52c308](https://github.com/ofkm/arcane/commit/d52c30820607b61cb3b0310635331e4c847629fc) by @kmendell)
- refactor and simplify cookies([c70523a](https://github.com/ofkm/arcane/commit/c70523aa346a9c50010d1d30d31e5794a75e995b) by @kmendell)
- cleanup auth middleware, refactor logging([09431a3](https://github.com/ofkm/arcane/commit/09431a3140ff5eefda387ec5c27e014f0afd7fb2) by @kmendell)
- cleanup old settings keys([9b65e72](https://github.com/ofkm/arcane/commit/9b65e72f2ecb051c6e4005b6a1a43505beed808e) by @kmendell)
- translate files([d75a3fc](https://github.com/ofkm/arcane/commit/d75a3fcf684a235f966ad8e4a381c9a4d6f4f456) by @kmendell)
- build frontend for svelte check([ce1b035](https://github.com/ofkm/arcane/commit/ce1b035ef762486b4b4e349041bebb6bd365aac3) by @kmendell)
- fix translations key([167225d](https://github.com/ofkm/arcane/commit/167225d37eb771fad1b4370caae88fabd7c40e9b) by @kmendell)
- add crowdin file and fix tests([fb1008c](https://github.com/ofkm/arcane/commit/fb1008cdee36dc2436afcc344e730ec87f2f6200) by @kmendell)
- add ci skip tag to config([fa23075](https://github.com/ofkm/arcane/commit/fa2307530beb73c48974c5dd5920f28092f15332) by @kmendell)
- update repo resources([7e58de2](https://github.com/ofkm/arcane/commit/7e58de2d4b57368cd5fdcfbaa162dd10b5cd5547) by @kmendell)
- update env example([3181371](https://github.com/ofkm/arcane/commit/318137195294a54e5b2f2d1443b6f8751960217b) by @kmendell)
- fix workflows runs([c50108c](https://github.com/ofkm/arcane/commit/c50108c5e85b194531642d57e67912f6bc8e74d5) by @kmendell)
- add Nederlands files([87ce674](https://github.com/ofkm/arcane/commit/87ce67446c66df18334ee7b467cf320b68df21a1) by @kmendell)
- refactor test utilities([69ba1d0](https://github.com/ofkm/arcane/commit/69ba1d02350712b80baf943c73aa151d417b478d) by @kmendell)
- add container spec([136230d](https://github.com/ofkm/arcane/commit/136230d5d14cd6ee87de554c0c4430d0a06967c1) by @kmendell)
- add registry spec([87b3604](https://github.com/ofkm/arcane/commit/87b36042ac56d6b41258a67aa10f827054fdfc28) by @kmendell)
- add 1.0 feedback issue template([67f5a8a](https://github.com/ofkm/arcane/commit/67f5a8a9f7e5c905a33ca75c538de1576342598e) by @kmendell)
- prepare for merge([c9fe3bd](https://github.com/ofkm/arcane/commit/c9fe3bdb144be3c09bae4e22543582831f6df6ac) by @kmendell)
- update release scripts([6fc67ca](https://github.com/ofkm/arcane/commit/6fc67ca71eb044cf9d4b57ad0553c77e5410907f) by @kmendell)
- fix next image pipefall([5e9528b](https://github.com/ofkm/arcane/commit/5e9528b0bb2732db658fab2355893ab0b35b05f5) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/1.0-preview...v1.0.0

## 1.0-preview

### New features

- zod v4 form validation, and sheet based forms ([#301](https://github.com/ofkm/arcane/pull/301) by @kmendell)
- remote environments ([#305](https://github.com/ofkm/arcane/pull/305) by @kmendell)
- redesign login page([8063f08](https://github.com/ofkm/arcane/commit/8063f08bbcfc6caf8642185f70767fb607f1f157) by @kmendell)
- events are now shown in the ui ([#355](https://github.com/ofkm/arcane/pull/355) by @kmendell)
- migrate logging to json([b66afe2](https://github.com/ofkm/arcane/commit/b66afe258028c373f18f126403b70ce719d8efa9) by @kmendell)
- migrate logging to json([6ea6c77](https://github.com/ofkm/arcane/commit/6ea6c77dc55faa629919ce626e1c6e5cf08ee07e) by @kmendell)
- change port to 3552, cleanup old code([9705277](https://github.com/ofkm/arcane/commit/970527767b11b8eca774e68e0c64de3bd2e97d9e) by @kmendell)
- add copier utility functions for struct mapping([477c2d5](https://github.com/ofkm/arcane/commit/477c2d5d7e9a7635026ba305e15e643fc970870c) by @kmendell)
- show error status for image updates, show if a credential was used([7718605](https://github.com/ofkm/arcane/commit/7718605ea7386d7eba281b5ef98d3c1e18b33417) by @kmendell)
- add event details dialog([d14609c](https://github.com/ofkm/arcane/commit/d14609c4535ddc87a09385ead4acdcc0ccf920fb) by @kmendell)
- enhance volume details with container names and IDs([1c5cb35](https://github.com/ofkm/arcane/commit/1c5cb359d4f54612fd5107d6a1643a74e01304ad) by @kmendell)

### Bug fixes

- mismtached json type for database([44dbd27](https://github.com/ofkm/arcane/commit/44dbd27b00810d98e58cdad30961d8581fa4c1ca) by @kmendell)
- stack logic ([#313](https://github.com/ofkm/arcane/pull/313) by @kmendell)
- cleanup hooks and layout logic and disable SSR so local development works([e3750e5](https://github.com/ofkm/arcane/commit/e3750e5359e5faeab0bedbfa850481b26d8f7d1d) by @kmendell)
- image maturity/update logic([92ed4a0](https://github.com/ofkm/arcane/commit/92ed4a02937fc01448c56489981c4d017062e685) by @kmendell)
- switch from bcrypt to argon2 for password hashing([1485a53](https://github.com/ofkm/arcane/commit/1485a53044e7b0f1bb8c159fe1dcd45e7836f763) by @kmendell)
- lazy load all resources([066eadc](https://github.com/ofkm/arcane/commit/066eadcd64ff3c44f3ae76693c338a969fe55952) by @kmendell)
- template loading and usage([c994404](https://github.com/ofkm/arcane/commit/c994404d48c7a8ab7eabc88128656ea4bcf207f1) by @kmendell)
- update system meters dynamically([16e41cf](https://github.com/ofkm/arcane/commit/16e41cfcfb483f78f45b666f7f1e064346bf5b26) by @kmendell)
- add more options for onboarding ([#321](https://github.com/ofkm/arcane/pull/321) by @kmendell)
- auto update service logic ([#323](https://github.com/ofkm/arcane/pull/323) by @kmendell)
- incorrect user reponse structure and missing types([4622ca6](https://github.com/ofkm/arcane/commit/4622ca6b6c9b137dc9fe4d3cc3c5802f1a9f7703) by @kmendell)
- layout shift when using dropdown menus([e404eee](https://github.com/ofkm/arcane/commit/e404eee5f4179727ee31054b2559732825e17066) by @kmendell)
- show create container sheet([aa089c5](https://github.com/ofkm/arcane/commit/aa089c5b7b074f4510e6cb9421a4d8bbda3339ff) by @kmendell)
- simplify sqlite string, and make sure postgres migrations work([1a01113](https://github.com/ofkm/arcane/commit/1a01113aa77cd57a5c4d71fd2c159de0460c4373) by @kmendell)
- use containerId for removing containers([20cf8c9](https://github.com/ofkm/arcane/commit/20cf8c94701a70cf3f7f0a0f6f981cde72324333) by @kmendell)
- truncate volume name text([5111195](https://github.com/ofkm/arcane/commit/5111195a7f3eacd4aad9dfc246b948da8425f2f4) by @kmendell)
- onboarding oidc config([cadda0a](https://github.com/ofkm/arcane/commit/cadda0aa7a8bc1f77bce7b8997af58e08b113ded) by @kmendell)
- image dropdown not deleting images([12a2e8d](https://github.com/ofkm/arcane/commit/12a2e8d56b3a459627a8f1e78b848679d92e0539) by @kmendell)
- only show floating header after scrolling on compose page([6582e1e](https://github.com/ofkm/arcane/commit/6582e1e036b37f05a85d48d6eadb1a742a06aba8) by @kmendell)
- remove unused prop([3d8a350](https://github.com/ofkm/arcane/commit/3d8a350812e6829dadc6e03fa55e6d56e0180d1b) by @kmendell)
- use correct redirect after login([58a4340](https://github.com/ofkm/arcane/commit/58a43404ef3bde179cd86b3568bfb1be3105493e) by @kmendell)
- add loading indicators to metric cards, fix some styling on the dashboard([d9be7cc](https://github.com/ofkm/arcane/commit/d9be7cc5d809856c13fbf4f20819402aa7ce4ba3) by @kmendell)
- cleanup docker settings page ui([4874a48](https://github.com/ofkm/arcane/commit/4874a48c6bd23410ec1b8026742b3575fd028c8f) by @kmendell)
- use Arcane as page title for all pages([c1f4aed](https://github.com/ofkm/arcane/commit/c1f4aed593cadb980624072266a00eba5b7a6032) by @kmendell)
- only show edit user button for local users([a0eb2f4](https://github.com/ofkm/arcane/commit/a0eb2f421a99d018f8a347cd598f8b9f8e542790) by @kmendell)
- use correct destructive variant for user dropdown menu([84fb150](https://github.com/ofkm/arcane/commit/84fb1506b6bb7808ff96bf4c715b00d94fd051e7) by @kmendell)
- add missing props to button([044396c](https://github.com/ofkm/arcane/commit/044396c641cc3713976e0ed4b846470b2db53e0b) by @kmendell)
- revert redirect in layout([c659707](https://github.com/ofkm/arcane/commit/c65970710f16cbe2ae2547a474c64be4779ee08e) by @kmendell)
- make System username red on event table([0a8bff6](https://github.com/ofkm/arcane/commit/0a8bff6186246ea0643b6063db4cedff3d121013) by @kmendell)
- correct counts of containers and images on dashboard([520a18a](https://github.com/ofkm/arcane/commit/520a18a52a8e3ac437efa7b418804eb8ae96495a) by @kmendell)
- remove missing util file([23d7745](https://github.com/ofkm/arcane/commit/23d7745baf0f27a886169646e9413d6099b7525a) by @kmendell)
- remove oidc client secret from api reponses([4ab9a9d](https://github.com/ofkm/arcane/commit/4ab9a9d9ecbb98840a57a2c64c0e01ff8c0edd9b) by @kmendell)
- session validation timeouts([a267b91](https://github.com/ofkm/arcane/commit/a267b91506ec1cea1f7e6c983d05aa5826353cda) by @kmendell)
- optimize conversion of slog attributes for logging([10df97f](https://github.com/ofkm/arcane/commit/10df97f27b4a70c12b51ff3f186d28be6bdcc2b1) by @kmendell)
- settings not saving on submission([520178b](https://github.com/ofkm/arcane/commit/520178b28141ce697c63a12f4b92da64de573a95) by @kmendell)
- only allow role changes for oidc users([f5a3302](https://github.com/ofkm/arcane/commit/f5a3302f846b063e74ff6e10259e22c6fc331713) by @kmendell)
- status badge color is now reactive([8c2c24d](https://github.com/ofkm/arcane/commit/8c2c24df79179f00f127e697f913107a2ff7fd37) by @kmendell)
- remove ping group and utility in Dockerfile-static([c7ff050](https://github.com/ofkm/arcane/commit/c7ff050c56848807cf2133e8d7673d00a826ae58) by @kmendell)
- show x of x running for conatiner metric card([a03f336](https://github.com/ofkm/arcane/commit/a03f3365b3454343c125715d40de8649e2b9b260) by @kmendell)
- use dockerInfo for container and image counts([3413dc4](https://github.com/ofkm/arcane/commit/3413dc43192aa841d7b34178b889f2bc5e5baf68) by @kmendell)
- use dedicated endpoint for totalImageSize([58edb08](https://github.com/ofkm/arcane/commit/58edb08bdda3413ea07d2e3d018188d0917166cc) by @kmendell)
- return correct network reponse data on page load([b767fd5](https://github.com/ofkm/arcane/commit/b767fd577afcd1c123d42f3af019b214b7e1f980) by @kmendell)
- return correct event api reponse on page load([f9f3082](https://github.com/ofkm/arcane/commit/f9f3082667686225003eb7a73f92cb9bf8af0684) by @kmendell)
- use correct container data in api on page load([d33dedc](https://github.com/ofkm/arcane/commit/d33dedc77e2fc355b61238ced48f3f3492b56185) by @kmendell)
- use correct volume data in api on page load([c9bbffe](https://github.com/ofkm/arcane/commit/c9bbffe8ad141820ddfeb89e480ba0dd1c8ae8bf) by @kmendell)
- make onboardin security settings page the same as the normal settings page([20800ef](https://github.com/ofkm/arcane/commit/20800efb47ececf2d7ad32844dabc3bb491f27ce) by @kmendell)
- use correct image api reponse data([a08882a](https://github.com/ofkm/arcane/commit/a08882adc2fa46c081aa5574aa4e800b8494c277) by @kmendell)
- persist Docker image ID as primary key and improve tag selection logic([6e7ac85](https://github.com/ofkm/arcane/commit/6e7ac853da7f675f3ce1ce8867c447203b290035) by @kmendell)
- enhance container stats and configuration display with derived flags for environment variables, ports, labels, and network settings([3a232df](https://github.com/ofkm/arcane/commit/3a232df5f43a1dd3114f705742f62b2689aee715) by @kmendell)
- improve error handling and streaming logic in GetStatsStream and GetLogsStream methods([3a407d3](https://github.com/ofkm/arcane/commit/3a407d3da18ec0b04ca8a02680b96c2903249ac0) by @kmendell)
- add validation for stack ID and improve error handling in GetStackLogsStream method([57f25d2](https://github.com/ofkm/arcane/commit/57f25d2851e6762eb9416c4bd05434c9af0f42d6) by @kmendell)
- enhance login response to include token pair and set cookie for password change([587a656](https://github.com/ofkm/arcane/commit/587a656540d6de7f22b5a8679e60a893933fd07c) by @kmendell)
- make image update item reactive with status once clicked([fe5caf6](https://github.com/ofkm/arcane/commit/fe5caf639b6a35cf19b53d8a1c78fe1133fdba0d) by @kmendell)
- add user ID validation in token verification process([5595894](https://github.com/ofkm/arcane/commit/55958945c077eeabea17cf43694fb6256c2756c2) by @kmendell)
- refactor user creation logic to use CreateUser type and improve type safety([6ccb106](https://github.com/ofkm/arcane/commit/6ccb106795f9376d58ec04b1809e8ae5bebe138f) by @kmendell)
- projects page wont load if no stacks are found([320edc9](https://github.com/ofkm/arcane/commit/320edc9596ef382e49d58fcaa9949f5f5b4d37d7) by @kmendell)
- image table disappears when filtering images([12c6d9c](https://github.com/ofkm/arcane/commit/12c6d9c1d9bdff2348720bbe99a8a39eaa55077d) by @kmendell)
- pagination round one fixes (containers, images, and projects)([8349d1b](https://github.com/ofkm/arcane/commit/8349d1b84a85f2b112b54ab527e38fd390c18872) by @kmendell)
- stopAll button use the correct count([8bd2f5c](https://github.com/ofkm/arcane/commit/8bd2f5cec774fffe6bf612004b690dbcc878fe7c) by @kmendell)
- use new image detail type([63f8211](https://github.com/ofkm/arcane/commit/63f821186d105ab7f2aa17a37bb6f4ddf01a94af) by @kmendell)
- auth session redirect([9da620a](https://github.com/ofkm/arcane/commit/9da620a9534052d3aa0c9e26ca5c41cfe3cc7caa) by @kmendell)
- user display not showing in sidebar([e059cf2](https://github.com/ofkm/arcane/commit/e059cf2cb1ce78ea28e0a968d7690a67dd8ab594) by @kmendell)
- make sure oidc uses refresh tokens([9f185eb](https://github.com/ofkm/arcane/commit/9f185eba457f7f2ccf74ffa24753e6b3924efb50) by @kmendell)
- auth redirect (i hope)([92c1685](https://github.com/ofkm/arcane/commit/92c1685c238e87d19fb56a54c40f6c6b20f6b157) by @kmendell)
- sidebar shows on logon([6f14c05](https://github.com/ofkm/arcane/commit/6f14c050c899633d3e6feb83ff71c81fda3475b1) by @kmendell)
- redirect to /compose after project delete([ca8b4c6](https://github.com/ofkm/arcane/commit/ca8b4c6254f0da2a8d4f94a08ca3593be1988b87) by @kmendell)
- rework templates with new schema ([#389](https://github.com/ofkm/arcane/pull/389) by @kmendell)
- update link to template settings in dialog component([55b8fb5](https://github.com/ofkm/arcane/commit/55b8fb5fa4fcc85f4ad8969a7acf7666acc78a4a) by @kmendell)
- fix performance of projects page and rely only on filesystem watcher for updating the database([dee13bc](https://github.com/ofkm/arcane/commit/dee13bcb3eecea7ee939e817e4e39364a9e871b3) by @kmendell)
- add container force removal checkboxes([6e449b2](https://github.com/ofkm/arcane/commit/6e449b2af26161284b4fc548e9cb9fb8fea5b82d) by @kmendell)
- use prune mode behavior([751f7c7](https://github.com/ofkm/arcane/commit/751f7c74e3a3f70aa121b6a52a08f3ce37ec1801) by @kmendell)
- global prune not pruning volumes([6a55fa1](https://github.com/ofkm/arcane/commit/6a55fa1a054ca49b49fa479d1610961859460f7d) by @kmendell)
- do not allow auth method to be turned off is only one is enabled([b310334](https://github.com/ofkm/arcane/commit/b3103347455525623781722670a8dbb21d6d4820) by @kmendell)
- container details page not laoding([c5e5b51](https://github.com/ofkm/arcane/commit/c5e5b51756e246b990fea23556b7754206450a94) by @kmendell)
- move auto updater to just updater confirm working with projects([1382213](https://github.com/ofkm/arcane/commit/1382213820ce7a70d9ccac4ed0fea1b4b6d41bf8) by @kmendell)
- do not run auto update job on container start([97736be](https://github.com/ofkm/arcane/commit/97736bef8e624d00e69e928f34da99dcc5d1e115) by @kmendell)
- cleanup of orphaned image update records after applying updates([31155c5](https://github.com/ofkm/arcane/commit/31155c5ca8ae6f8d982f8c616bd0612fc2f75784) by @kmendell)
- add missing isAdmin prop([659933a](https://github.com/ofkm/arcane/commit/659933a342bb8063d78048ea767542d62d0a1423) by @kmendell)
- add exclude label for updater([123f575](https://github.com/ofkm/arcane/commit/123f5753ce23515cc8d2cd1e2e12965e221d0665) by @kmendell)
- use prefered username in oidc cliams([ee46e9a](https://github.com/ofkm/arcane/commit/ee46e9aabe84b96fa1e1e49b40a1ca1b441f4b73) by @kmendell)
- restore translucency to badges([1a93bdc](https://github.com/ofkm/arcane/commit/1a93bdc3f3bd8609b763177a1789398221c46209) by @kmendell)
- remove container registry field data on sheet reopen([66f26f5](https://github.com/ofkm/arcane/commit/66f26f5ea613e6e378909667609f3255fa8c34c2) by @kmendell)
- use correct cookie timeout value([8b247a5](https://github.com/ofkm/arcane/commit/8b247a5c1d5c4342ca716eb7d2f411ee68357eb2) by @kmendell)
- correctly use minute value for sessions timeout([3b3c9f4](https://github.com/ofkm/arcane/commit/3b3c9f4e24512adeed49033eca2cc4c440e4fc1c) by @kmendell)

### Documentation

- update development docs([a9e0037](https://github.com/ofkm/arcane/commit/a9e0037e616bcb36ff14bfcb1620e960e9d6b118) by @kmendell)
- update remote environment documentation([9e21050](https://github.com/ofkm/arcane/commit/9e21050043bbf372099f33d54ba639c299dcd593) by @kmendell)
- update docusaurus to 3.8.1([0df0b3a](https://github.com/ofkm/arcane/commit/0df0b3ab0de28f0c470a52ac62ecab1575699f1a) by @kmendell)
- switch to refined-cf-pages-action for deploying site([b24ca61](https://github.com/ofkm/arcane/commit/b24ca615766d55fabdf14810c4f5519794c58b1d) by @kmendell)
- update configuration docs([eaac425](https://github.com/ofkm/arcane/commit/eaac425feceed249af01a3a1f7ee861ac03a1dfc) by @kmendell)

### Other

- use user-store for storing user([c124cdd](https://github.com/ofkm/arcane/commit/c124cddf3468b97f7550fb03cf52a405c3ad24cb) by @kmendell)
- fix tests([88797db](https://github.com/ofkm/arcane/commit/88797db25b88e0d49129b7e3f1d4f371e28d3778) by @kmendell)
- add go linter([1b04d74](https://github.com/ofkm/arcane/commit/1b04d74c67be57c1e4fb9b6ae5cc6d04ee694dea) by @kmendell)
- exclude frontend([29221ea](https://github.com/ofkm/arcane/commit/29221eaa50db026c14bd21b95dcb49ab2aa15742) by @kmendell)
- add gomod to dependabot([e5502fd](https://github.com/ofkm/arcane/commit/e5502fd61fecceac1533a7f42f6ef9a7685d5635) by @kmendell)
- remove agent-dto from frontend([f34166b](https://github.com/ofkm/arcane/commit/f34166b8f0cf806a955b97ed11f2fe1f0ecd1265) by @kmendell)
- fix type errors ([#311](https://github.com/ofkm/arcane/pull/311) by @kmendell)
- fix doc upload path([3843c7f](https://github.com/ofkm/arcane/commit/3843c7f88491069868c04e13cc05fdc0a8705fd0) by @kmendell)
- merge two preview workflows([0591973](https://github.com/ofkm/arcane/commit/059197394e7ba7122bf96a1ee22412ccd7a3621d) by @kmendell)
- update build paths for prod deployment([7a1ccbd](https://github.com/ofkm/arcane/commit/7a1ccbd0c8e6b0dc8a110bf545f6d6bc0e68ffc0) by @kmendell)
- fix go lint issues ([#312](https://github.com/ofkm/arcane/pull/312) by @kmendell)
- fix some tests([3dad305](https://github.com/ofkm/arcane/commit/3dad3054ddb6d60b6eb8e5c694aa4356bc803cc4) by @kmendell)
- upgrade npm packages([c412f32](https://github.com/ofkm/arcane/commit/c412f328839a263cd40a83b3784d65305aa4be19) by @kmendell)
- upgrade npm packages([1a3201e](https://github.com/ofkm/arcane/commit/1a3201e8353fd42779375531d035c4cdc5af4f9c) by @kmendell)
- use correct converter service([3e01a42](https://github.com/ofkm/arcane/commit/3e01a4266b50a4583aa0c43999f0a129c7001c99) by @kmendell)
- remove old csrf([ce8166a](https://github.com/ofkm/arcane/commit/ce8166addf0286682db8c9094dda332026b40547) by @kmendell)
- enable hot reloading for backend([d0b8f67](https://github.com/ofkm/arcane/commit/d0b8f672f38e5ffaf0bcee8a86c7989b12ed51dc) by @kmendell)
- remove unused function([6bc8f0c](https://github.com/ofkm/arcane/commit/6bc8f0c531947fa5f8ad76b8c6fb618b619acc18) by @kmendell)
- fix error handling([e750ba0](https://github.com/ofkm/arcane/commit/e750ba04247364e1c68a3e0d580a9c3dc820bfa0) by @kmendell)
- improve error handling in DeployStack method([72c57dd](https://github.com/ofkm/arcane/commit/72c57dd5051456ffbf35de5fe1d91ddae7eb9e5a) by @kmendell)
- remove air .bin directory([68402db](https://github.com/ofkm/arcane/commit/68402db1503c0d805e8faba3a6230ac1a556ba8a) by @kmendell)
- improve ui/ux of lazy loading on dashboard([6ce5094](https://github.com/ofkm/arcane/commit/6ce50946b48dfc80e84a2ef383d539ad781a501b) by @kmendell)
- clean up some ui elements([9282252](https://github.com/ofkm/arcane/commit/9282252e599863b420b79e22bac985018b01ab60) by @kmendell)
- use Geist font([362c50c](https://github.com/ofkm/arcane/commit/362c50cce3c368282d3157c41157d6381d855ec5) by @kmendell)
- add font files([866525f](https://github.com/ofkm/arcane/commit/866525f7c5f5aa6fbaf4f3d5de3211532d1e5acf) by @kmendell)
- fix go linter issues([e1613b1](https://github.com/ofkm/arcane/commit/e1613b1346cbc765a937dd7f446103a15993a5ac) by @kmendell)
- fix svelte check([fd10ad0](https://github.com/ofkm/arcane/commit/fd10ad002d09e2286bdb35ab5fd0ebe269eb0980) by @kmendell)
- pagination models and logic ([#330](https://github.com/ofkm/arcane/pull/330) by @kmendell)
- image update indicator ([#340](https://github.com/ofkm/arcane/pull/340) by @kmendell)
- update dropdown menu component([cde041a](https://github.com/ofkm/arcane/commit/cde041a068531e08e908a92324c1d5a2c6f89df3) by @kmendell)
- fix some layout issues([7ef9edf](https://github.com/ofkm/arcane/commit/7ef9edff70f66612e971428e28638616301a7255) by @kmendell)
- cleanup metric cards([9528cf6](https://github.com/ofkm/arcane/commit/9528cf6f63d69d2c402da91d5500a5c3b3bda6d0) by @kmendell)
- relayout dashboard([bcee55a](https://github.com/ofkm/arcane/commit/bcee55af1a36cba30f32a8396121e7bdba0077f1) by @kmendell)
- use destructive variant for dropdowns([d5de0dd](https://github.com/ofkm/arcane/commit/d5de0ddcbe186539df403fee4b6eede7947a316d) by @kmendell)
- cleanup networks table([ee6cb4c](https://github.com/ofkm/arcane/commit/ee6cb4ca93d06d8cb8ad137f588a13ef24a0fae9) by @kmendell)
- add back link for images([133866f](https://github.com/ofkm/arcane/commit/133866fa83326115750727778532bd4ec180ceef) by @kmendell)
- stop website deployments on push([f1b0691](https://github.com/ofkm/arcane/commit/f1b0691d563573fe12c0311f3a0afe8e2a5c37d6) by @kmendell)
- use capital letter for state text([c48106f](https://github.com/ofkm/arcane/commit/c48106fd88cda48e25760c3a47108ddde8457fa6) by @kmendell)
- fix incorrect docker type([5b4488a](https://github.com/ofkm/arcane/commit/5b4488af7b656d52a2883734cee017af3c507641) by @kmendell)
- improve compose states and importing logic([8a11c76](https://github.com/ofkm/arcane/commit/8a11c764be0ccd456390d4f74b86cd09b2c43caa) by @kmendell)
- cleanup some repo files([82ac390](https://github.com/ofkm/arcane/commit/82ac390defad278db6eaa7263726b93ff6ceaa8d) by @kmendell)
- fix lockfile([b900a77](https://github.com/ofkm/arcane/commit/b900a776ce0fe6d5b0f6bb08b05e9a4bb2bbafac) by @kmendell)
- remove unused import([faa561d](https://github.com/ofkm/arcane/commit/faa561de8c4e6063ed611e92a9c43275a8a2d7f3) by @kmendell)
- add backend logic for playwright tests and fix exsisting tests ([#350](https://github.com/ofkm/arcane/pull/350) by @kmendell)
- add docker build tag for e2e tests([933668d](https://github.com/ofkm/arcane/commit/933668df6521dec8b2a830cf97e61ad97967a075) by @kmendell)
- use npm install over npm ci([c9e0366](https://github.com/ofkm/arcane/commit/c9e036688e69979bb72bac93f4be974199a289e4) by @kmendell)
- cleanup e2e tests workflow([92a6726](https://github.com/ofkm/arcane/commit/92a67263879fd1446b059fbbd24b7950f08c4cfd) by @kmendell)
- remove --build from tests([28fc996](https://github.com/ofkm/arcane/commit/28fc996972375870257270c6d9644c9f78bffdab) by @kmendell)
- fix go lint issues([fc90831](https://github.com/ofkm/arcane/commit/fc9083123f0259836218bbb9c18981c038e1a231) by @kmendell)
- update dependabot path([52022e6](https://github.com/ofkm/arcane/commit/52022e605c79c65ccf1064dd540b254f56071400) by @kmendell)
- use oidc well-known to discover urls ([#351](https://github.com/ofkm/arcane/pull/351) by @kmendell)
- cleanup github assets, and remove docs and doc workflows([00be577](https://github.com/ofkm/arcane/commit/00be57785d1c7d8133a0f0ad89e41dce95610e02) by @kmendell)
- update readme with development note ([6aa482a](https://github.com/ofkm/arcane/commit/6aa482a1a82d3a6938e0e169830eeb58221e3d01) by @kmendell)
- add preview workflow([3f9450a](https://github.com/ofkm/arcane/commit/3f9450ac5d4f50c30055b4e1a77cdeff86af84bc) by @kmendell)
- add qemu to preview workflow([285fea8](https://github.com/ofkm/arcane/commit/285fea85a6ed943b8d4548e73af32dbc20bc0009) by @kmendell)
- update preview workflow([74685ca](https://github.com/ofkm/arcane/commit/74685cae9dcf1cd90f4d50b2d5adaba76d611d6a) by @kmendell)
- update preview workflow to use 1.0-preview([63d7dec](https://github.com/ofkm/arcane/commit/63d7deccd6ac2a100d3cb1023c6295ca2c1bde50) by @kmendell)
- auto update now uses the new image_update_service([550ae59](https://github.com/ofkm/arcane/commit/550ae59512eecddb049e91d9a30d6cbab94001f2) by @kmendell)
- switch to sql migrations, and key value store for settings ([#353](https://github.com/ofkm/arcane/pull/353) by @kmendell)
- fix svelte check([4103356](https://github.com/ofkm/arcane/commit/41033566e9cec74a5a7dde4d7a1d6d1e915d4de4) by @kmendell)
- fix go linter([4948dde](https://github.com/ofkm/arcane/commit/4948dde46b954cc426faabeb9ececb71ac393729) by @kmendell)
- frontend stack to project migration([9809d51](https://github.com/ofkm/arcane/commit/9809d51c7421f19765f2b2134c31ab47254bfa2d) by @kmendell)
- add project pages tests([31fcedd](https://github.com/ofkm/arcane/commit/31fcedd69b4933ef44aca375e8e563743b5759b5) by @kmendell)
- add a static projects folder for tests([0dd2a2e](https://github.com/ofkm/arcane/commit/0dd2a2e1024b47ba95ad59093349066687cef135) by @kmendell)
- fix fk migrations([e8954c0](https://github.com/ofkm/arcane/commit/e8954c0967f65bf27f52adddb51d6f99cd6a0d93) by @kmendell)
- add missing cases to event service([651e8f3](https://github.com/ofkm/arcane/commit/651e8f3c4b3243315f9135b0d33f553334ad94eb) by @kmendell)
- remove selected labels([6e3fd3e](https://github.com/ofkm/arcane/commit/6e3fd3eca11a28dc62ba73c69258b6ad6ea20c5e) by @kmendell)
- fix e2e tests([c0ca6c3](https://github.com/ofkm/arcane/commit/c0ca6c32bbcf8a0524f4fc6c945f1fafc34e83aa) by @kmendell)
- fix the layout of some pages([8c95616](https://github.com/ofkm/arcane/commit/8c95616e526caaa2e1af0d50af354db662d42f69) by @kmendell)
- add updated error page([708bf42](https://github.com/ofkm/arcane/commit/708bf4240e66f40eee03a660f0af3aeb0db920af) by @kmendell)
- restyle toast prompts([4441989](https://github.com/ofkm/arcane/commit/44419897bc5f9b3d5736989d0a53b6382f79b178) by @kmendell)
- redesign loading indicator([601a64e](https://github.com/ofkm/arcane/commit/601a64e7682c8f4b8d0b7a50c8bd388aa7e2257e) by @kmendell)
- fix some minor issues([ff95d7e](https://github.com/ofkm/arcane/commit/ff95d7ec20aa2e998b6046510ae8ee590eb197ca) by @kmendell)
- update to go 1.25([c0a5d94](https://github.com/ofkm/arcane/commit/c0a5d94370dc2109216a5e924ba3b236e101c9ef) by @kmendell)
- update to go 1.25([b02cbf0](https://github.com/ofkm/arcane/commit/b02cbf09cdd26a94cd391a0162525e8de9c846d4) by @kmendell)
- update checkout action to v5 and improve cache dependency path([4709771](https://github.com/ofkm/arcane/commit/4709771d25b3a65d8c9a2500a32f4a7864c4ab5a) by @kmendell)
- improve stack listing by detaching cache update context and removing unused fields([2bfef50](https://github.com/ofkm/arcane/commit/2bfef50afc8baef3b455abf23e599e4bc7a4a14a) by @kmendell)
- use uuid as ID in base model([082d4ef](https://github.com/ofkm/arcane/commit/082d4eff58f4d2c54812cc3e4d24a81f46c77103) by @kmendell)
- remove image size from dashboard([a0f8def](https://github.com/ofkm/arcane/commit/a0f8defe6dd987c76918a020d6a31aa8a89cf92a) by @kmendell)
- fix linter([bc56777](https://github.com/ofkm/arcane/commit/bc567772c0ce2cbbdc956face95de58eb636ddbc) by @kmendell)
- test new svelte check workflow([b869d3f](https://github.com/ofkm/arcane/commit/b869d3f9a8c83b5f399b3e9102925d54080ed685) by @kmendell)
- test new svelte check workflow([0532a94](https://github.com/ofkm/arcane/commit/0532a94a7cd9965486c8f4a43a6773d0a2747a4e) by @kmendell)
- revert svelte check workflow([27f4154](https://github.com/ofkm/arcane/commit/27f4154394d8e3d5702df98f4bc4cee354bc96e3) by @kmendell)
- dont lint update settings([cdfc209](https://github.com/ofkm/arcane/commit/cdfc209a731a672d10646feb829845fda89b4f71) by @kmendell)
- update tests to port 3552([8c6baa4](https://github.com/ofkm/arcane/commit/8c6baa4956d36c1bb90440421ec34d28a1cb6f55) by @kmendell)
- update remaining 8080 ports to 3552([97af662](https://github.com/ofkm/arcane/commit/97af66248b22e833c2c709cdd3306633b9d40f88) by @kmendell)
- switch to pnpm and add release workflows([25ddecd](https://github.com/ofkm/arcane/commit/25ddecdd07757669a1f29adb7aa7fc6cb8b4c061) by @kmendell)
- update dockerfile with pnpm([6298cc5](https://github.com/ofkm/arcane/commit/6298cc52ce73d1815924ae1658751d756344936a) by @kmendell)
- simplify docker file([0b9a7f5](https://github.com/ofkm/arcane/commit/0b9a7f5fd6cafdf16f97ab41aee0045a21d24013) by @kmendell)
- add required deps and restructure docker file([9b93ea3](https://github.com/ofkm/arcane/commit/9b93ea385809cbaeaf657c76dc4b3bfd87e40554) by @kmendell)
- update @codemirror/language dependency to version 6.11.3([0f68dea](https://github.com/ofkm/arcane/commit/0f68deaf4353e76f9d393b65f211a12ce8e7f34f) by @kmendell)
- add missing @codemirror/lint and @codemirror/state dependencies([62e8ba1](https://github.com/ofkm/arcane/commit/62e8ba1a8d97d8b2e114ccd37e6e290e8eaaf4a8) by @kmendell)
- add 1.0 preview release workflow([2eb1448](https://github.com/ofkm/arcane/commit/2eb1448fea46fa6e44885e56a6e39c041d98db1a) by @kmendell)
- use static for 1.0 preview([7399b28](https://github.com/ofkm/arcane/commit/7399b2808f8ebf49e1c40663f31b0657e2165c91) by @kmendell)
- update Dockerfile and migration logic for SQLite, add new dependencies([f723ed1](https://github.com/ofkm/arcane/commit/f723ed1d4ad19b3571a87f6dd5c07cdc7ac5e52c) by @kmendell)
- add correct packages to Dockerfile-static([94a85df](https://github.com/ofkm/arcane/commit/94a85df13bb501ff807223385ff595642ac0c2e2) by @kmendell)
- add timestamp to preview release([6a60a67](https://github.com/ofkm/arcane/commit/6a60a6774985c5f2a6a37c2afcdc85e8aa9ceb5a) by @kmendell)
- move the 1.0-preview tag to latest commit([95cd7c6](https://github.com/ofkm/arcane/commit/95cd7c6691bc1d2373a962e8b175d66ded60af44) by @kmendell)
- remove advanced codeql([7e5196c](https://github.com/ofkm/arcane/commit/7e5196ced35f558d13a948b2bb5d1382a7696ccd) by @kmendell)
- fix svelte check([3e073e8](https://github.com/ofkm/arcane/commit/3e073e825f87ab9d7c5bc2348df519798176b721) by @kmendell)
- cleanup([2b713ea](https://github.com/ofkm/arcane/commit/2b713ea9a5306d1e4cc4b055415ac54af0e6038e) by @kmendell)
- cleanup image,stack, and network services([66084a4](https://github.com/ofkm/arcane/commit/66084a40dddf8ca0297c1f248c9571f1bead8540) by @kmendell)
- cleanup more backend services and restructure dtos([a66ea02](https://github.com/ofkm/arcane/commit/a66ea025f2a1b4d74aab22dc0ac8fcb071afce88) by @kmendell)
- models and services to remove user session handling([feb9dfb](https://github.com/ofkm/arcane/commit/feb9dfbd950626cc9e35a8041340478322c08e2f) by @kmendell)
- add backend unit tests and implement registry utility tests([9e6bdfc](https://github.com/ofkm/arcane/commit/9e6bdfc2f2d7268bb3191290e5da7ba823a2e304) by @kmendell)
- update backend tests workflow to include GCC installation and enable race detection([ae7e660](https://github.com/ofkm/arcane/commit/ae7e6605813d9271a270918e3bf7214b375c6a95) by @kmendell)
- add build tags to unit tests([18db647](https://github.com/ofkm/arcane/commit/18db647a84526fa3e61b9f8a0d4462264cc1d01d) by @kmendell)
- fix linter([5e097b4](https://github.com/ofkm/arcane/commit/5e097b43cf7dc2947647258031948b2de5ff4cfb) by @kmendell)
- improve error handling and response validation in image fetching logic([a434c6e](https://github.com/ofkm/arcane/commit/a434c6e8633bbf2f1accb1cb82dbb08bc2c29c9e) by @kmendell)
- update tables names to remove \_table([7a2d823](https://github.com/ofkm/arcane/commit/7a2d823d076f6d23493ca4df2638519aca56c597) by @kmendell)
- add both sqlite and postgres e2e tests([c2a39c8](https://github.com/ofkm/arcane/commit/c2a39c8099cf84a8cf222d415b000461f5de2cae) by @kmendell)
- remove comments([6fa04e6](https://github.com/ofkm/arcane/commit/6fa04e6e847e6de19413117abe4ad9498a348d08) by @kmendell)
- add fs watcher utility to sync the stacks when a change is made on the filesystem([f465d36](https://github.com/ofkm/arcane/commit/f465d3645e0d3a7c3e6693a33828557a83bdbccc) by @kmendell)
- cleanup on some auth services([c724e47](https://github.com/ofkm/arcane/commit/c724e47aa5e75944da52783789f8e64dbd8afa4f) by @kmendell)
- move some helpers to utils([3b51b65](https://github.com/ofkm/arcane/commit/3b51b65de1c437c3ae759fbb35f76a987a91ab1b) by @kmendell)
- fix linter([2a8cd2a](https://github.com/ofkm/arcane/commit/2a8cd2abe77dbfb2b849a230ec823e80ff344bac) by @kmendell)
- remove and refactor some tests([b58c9ce](https://github.com/ofkm/arcane/commit/b58c9ce5232760d517942f782e787059aea09cb3) by @kmendell)
- fix test selectors([aab7202](https://github.com/ofkm/arcane/commit/aab72022da59fa87fc161d7b41f4a4c889f93ed5) by @kmendell)
- remove lockfile install for tests([13ce35f](https://github.com/ofkm/arcane/commit/13ce35f29a9dd64b3b65c550fc6ea80fc999b8f6) by @kmendell)
- test new svelte check workflow([02cd170](https://github.com/ofkm/arcane/commit/02cd1700238fdd0db2df041dd1120a0d4ff4d71e) by @kmendell)
- network and volume handling in frontend and backend([6f2442a](https://github.com/ofkm/arcane/commit/6f2442ad26633c64f0cd49ea3e32ae01efd61d60) by @kmendell)
- fix linter([ce1b2de](https://github.com/ofkm/arcane/commit/ce1b2de4cf7ed36d3b66ece16ac1da18cbf7e1d1) by @kmendell)
- fix volume tests([a813667](https://github.com/ofkm/arcane/commit/a81366741d3c4254d699c5ec9619ada3673b6ecb) by @kmendell)
- add network.spec([11b3c30](https://github.com/ofkm/arcane/commit/11b3c306c5ab5760c08c560a4cbdfa1b575a582a) by @kmendell)
- fix go linter([e362bad](https://github.com/ofkm/arcane/commit/e362badab0678f6dabcff6b288fff04af7a255ea) by @kmendell)
- recreate arcane table using tanstack table ([#390](https://github.com/ofkm/arcane/pull/390) by @kmendell)
- fix go linter([6e8f2f3](https://github.com/ofkm/arcane/commit/6e8f2f37e8b945a1a6c819987062cd8b99ff5bfd) by @kmendell)
- enhance encryption initialization and key handling([e2e8ddb](https://github.com/ofkm/arcane/commit/e2e8ddbe13d720f4a12321bba3b467466c4ba765) by @kmendell)
- cleanup logging([2a3fb4e](https://github.com/ofkm/arcane/commit/2a3fb4ed0b397acd508cd1d14a7f11256b6c7b2e) by @kmendell)
- update SettingVariable methods to use value receiver and add recvcheck linter([6e5ab7f](https://github.com/ofkm/arcane/commit/6e5ab7fbb2e12bafe3d8845477adb6d19b6ec64d) by @kmendell)
- project creation and edit form validation using zod([ee807fe](https://github.com/ofkm/arcane/commit/ee807feb2287a869ae8bfd741f7e5d8792c8f415) by @kmendell)
- add image pull popover when pulling projects([2edc661](https://github.com/ofkm/arcane/commit/2edc661020bc6135d3354eb11d4d0dd62627af48) by @kmendell)
- add arrow to popover([2923311](https://github.com/ofkm/arcane/commit/292331116f53e1ae657f2ac717b30d17a3d6c354) by @kmendell)
- move progress popover to its own component([c83995d](https://github.com/ofkm/arcane/commit/c83995d70cd3c5ca3e7bbee62f3b65d627babb7c) by @kmendell)
- improve log viewer performance([b53c3fc](https://github.com/ofkm/arcane/commit/b53c3fc4bdc8d93f0a6bb92a91e84d7c67e246b3) by @kmendell)
- redesign dashboard([41a4b8b](https://github.com/ofkm/arcane/commit/41a4b8b5de6dd785625ee530283fdd2cb2feda11) by @kmendell)
- code editor rework ([#396](https://github.com/ofkm/arcane/pull/396) by @kmendell)
- update lockfile([2a7b582](https://github.com/ofkm/arcane/commit/2a7b582332eff199516d75d47b2dcaa94c0e267e) by @kmendell)
- update tests to use new dropdown button([586cf29](https://github.com/ofkm/arcane/commit/586cf29cf21d7d06921aed278339f4ae0aacbde6) by @kmendell)
- remove old unused test([0858131](https://github.com/ofkm/arcane/commit/085813153953d76695f7349e223d5711b84c374f) by @kmendell)
- always pull latest test images([bc13ca2](https://github.com/ofkm/arcane/commit/bc13ca243fb842852bfe2e53883e5d63687ca965) by @kmendell)
- fix lints([94178d6](https://github.com/ofkm/arcane/commit/94178d622f8d5c6ad5a127a642edaa425b2abcef) by @kmendell)
- cleanup unused routes([ba75009](https://github.com/ofkm/arcane/commit/ba75009d3c1df8e9a3109f13ad0157eec1a0a072) by @kmendell)
- use zod schemas on settings pages ([#397](https://github.com/ofkm/arcane/pull/397) by @kmendell)
- update lockfile([f1fbfd8](https://github.com/ofkm/arcane/commit/f1fbfd839e3f8c879617f33bfda37a7f92720bc1) by @kmendell)
- cleanup app.css([017c387](https://github.com/ofkm/arcane/commit/017c387db934f31ce214f2acdaa2587079f63096) by @kmendell)
- return error([b8c8b1b](https://github.com/ofkm/arcane/commit/b8c8b1bdb9ccb85fbdad6f1af6758fa663b6ea3f) by @kmendell)
- run formatter([f0390cd](https://github.com/ofkm/arcane/commit/f0390cd66a9bfbf0b94524b331890b376de4b19b) by @kmendell)
- add gravatar enabled setting([e2c88af](https://github.com/ofkm/arcane/commit/e2c88aff0ab36897115f44b0ceba1a07a86af0a1) by @kmendell)
- fix linter([5140cb2](https://github.com/ofkm/arcane/commit/5140cb23b381e0f884f8d8078641b75b03f5c8bb) by @kmendell)
- simplify response handling in image update endpoints([6add097](https://github.com/ofkm/arcane/commit/6add0973ea3a145baf6cc4975fbe1291ae556c14) by @kmendell)
- migrate logging to slog package and enhance logger configuration([2e69fe1](https://github.com/ofkm/arcane/commit/2e69fe16ad6e8e4d8f8105cea9ddaff18112dab9) by @kmendell)
- refactor api route structure, update auth middleware to actually pass if a user is an admin or not([4b0868e](https://github.com/ofkm/arcane/commit/4b0868e1ba8819d5b22832a17e31244617f203d1) by @kmendell)
- role mappings for OIDC users([7e7f8c0](https://github.com/ofkm/arcane/commit/7e7f8c0f82d6a9b2c4e23047c139b4405cc42957) by @kmendell)
- add environment to compose files([ffde804](https://github.com/ofkm/arcane/commit/ffde8044c50407db565ce583c574466540294dd5) by @kmendell)
- fix linter, refactor admin claim logic([a97097a](https://github.com/ofkm/arcane/commit/a97097a291df7f58a856700404878043397f0cfc) by @kmendell)
- refactor oidc status config([3c2d54d](https://github.com/ofkm/arcane/commit/3c2d54d78c60729070e66f84747d55b943e9ed78) by @kmendell)
- revert cookie time([94f0206](https://github.com/ofkm/arcane/commit/94f0206419c87fc646e5d91c572bd24c4c878082) by @kmendell)
- add image polling job([51e365e](https://github.com/ofkm/arcane/commit/51e365ebf4a2d1e47c912784fb08f885c212ba3a) by @kmendell)
- remote environments with access tokens ([#401](https://github.com/ofkm/arcane/pull/401) by @kmendell)
- update dockerfile location for e2e tests([3501f1e](https://github.com/ofkm/arcane/commit/3501f1ed29aefa55343d472bf9f79776200b5a58) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.15.1...1.0-preview

## v0.15.1

### New features

- migrate to Go backend, serve frontend from backend ([#291](https://github.com/ofkm/arcane/pull/291) by @kmendell)

### Bug fixes

- proper compose validation ([#272](https://github.com/ofkm/arcane/pull/272) by @kmendell)
- remove oidc env and args from docker build([e462e8b](https://github.com/ofkm/arcane/commit/e462e8bc271cf92f5b93c09c3d4fe8e87f5018bf) by @kmendell)
- compose network race condition ([#274](https://github.com/ofkm/arcane/pull/274) by @kmendell)
- layout of editors in compose details view([c052902](https://github.com/ofkm/arcane/commit/c05290291f556ac3e45c3479fe6ff2d3c72db6da) by @kmendell)

### Other

- compose spec type ([#275](https://github.com/ofkm/arcane/pull/275) by @kmendell)
- add dtos for most handlers([27d2500](https://github.com/ofkm/arcane/commit/27d25001731113f54ee6ab9252ee6118193cb729) by @kmendell)
- rework auto update service, and auto search registries ([#296](https://github.com/ofkm/arcane/pull/296) by @kmendell)
- remove docker host setting and only use local socket([f352383](https://github.com/ofkm/arcane/commit/f352383c911ba01b7d1bb0d085919f2450e17ff2) by @kmendell)
- fix some ui issues([5360bd6](https://github.com/ofkm/arcane/commit/5360bd619c3410992a39508c04f21e98a3fb5d9e) by @kmendell)
- auto search through private registries([a65f537](https://github.com/ofkm/arcane/commit/a65f537d585332efd80b9ba1e12bcb20fa3fde94) by @kmendell)
- fix playwright e2e tests ([#298](https://github.com/ofkm/arcane/pull/298) by @kmendell)
- make sure to copy dist folder([b71b549](https://github.com/ofkm/arcane/commit/b71b5495f6dc0d6da370e7426e715c76b7ef1bff) by @kmendell)
- restructure dockerfile([94d4653](https://github.com/ofkm/arcane/commit/94d46533e506091b0eb223bc390bcc526c43a907) by @kmendell)
- restructure dockerfile([bc15668](https://github.com/ofkm/arcane/commit/bc156687410f1c38677b63752904e8385599aa07) by @kmendell)
- fix docker compose syntax([ae4d89d](https://github.com/ofkm/arcane/commit/ae4d89d9c3fb9650cfb835852ca9229e40a04346) by @kmendell)
- fix type errors([bfd417a](https://github.com/ofkm/arcane/commit/bfd417a8adc6ea5d07b34453db740a6c4785011c) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.15.0...v0.15.1

## v0.15.0

### New features

- remote agents ([82cbab5](https://github.com/ofkm/arcane/commit/82cbab506083d6820611b68c3bafea36299a4f7c) by @kmendell)
- use drizzle as a database backend ([54061d3](https://github.com/ofkm/arcane/commit/54061d303945871bd998c3acf4cb331ce6eee560) by @kmendell)
- system usage meters([64dde28](https://github.com/ofkm/arcane/commit/64dde28ef34d43ce2bc5fa3390d2db9e013098e0) by @kmendell)

### Bug fixes

- container status sorting incorrect ([64faad3](https://github.com/ofkm/arcane/commit/64faad3479b541b04addb8ac2d31e0148061ea0a) by @kmendell)
- remove duplicate agent sidebar item([6545794](https://github.com/ofkm/arcane/commit/6545794c47f11566803a1c8772169919471dc439) by @kmendell)
- rename stacks to compose projects ([b38b298](https://github.com/ofkm/arcane/commit/b38b29851882d4c3dd91b4385f1ad1fb30035b8c) by @kmendell)
- deploy to agent dropdown button ([6092c4f](https://github.com/ofkm/arcane/commit/6092c4f67900f48ebc88d2463524669f8ad3c8f8) by @kmendell)
- volumes table truncate not being applied([ce50de7](https://github.com/ofkm/arcane/commit/ce50de7b96ad40fc7ae221517e86a8cea35b1625) by @kmendell)
- incorrect github link on login page([3205312](https://github.com/ofkm/arcane/commit/3205312997badc6e47069dae9ab422052aabb818) by @kmendell)
- container creation type mismatches not allowing containers to be created([e8aece6](https://github.com/ofkm/arcane/commit/e8aece65771c56d84360280835edc496130e88c9) by @kmendell)
- pruning button not showing loading status([419cd9e](https://github.com/ofkm/arcane/commit/419cd9ede5e905d4858b204e1228383ab8425037) by @kmendell)
- implement main compose spec functionality ([e2fc0ac](https://github.com/ofkm/arcane/commit/e2fc0ac7d53d27bb4c03f5bb50b059dd90faf1e4) by @kmendell)
- parse ipam config correctly([2585d69](https://github.com/ofkm/arcane/commit/2585d69e9ebb38fe44a0a71c4895455219a4c1a6) by @kmendell)
- agents not showing compose projects in table([0ab2757](https://github.com/ofkm/arcane/commit/0ab2757c47b0dba5d839d6853467febb503243f5) by @kmendell)
- use new template root url([55fdacd](https://github.com/ofkm/arcane/commit/55fdacd2bef3cebbba549fb90c2d27ae1ce2d4a8) by @kmendell)
- store image maturity in database instead of cache ([1b29808](https://github.com/ofkm/arcane/commit/1b298088172b959ea38b8ab624a24c6a3af3b65e) by @kmendell)
- cpu and ram usage bars not showing correct values([01fbb16](https://github.com/ofkm/arcane/commit/01fbb166675d1ff34e0a63516014140feecec598) by @kmendell)
- use system storage on dashboard([6e7a83c](https://github.com/ofkm/arcane/commit/6e7a83c8cb230f032adeefe8326c57da301f001e) by @kmendell)
- rework auto update service([d88178a](https://github.com/ofkm/arcane/commit/d88178a2c2c9edc308cbedccd80b83fbdc0ba2c7) by @kmendell)
- missing ) in migrations([635d932](https://github.com/ofkm/arcane/commit/635d932180395a0b8d2b1ec55f8ec0f0a382ab88) by @kmendell)
- support removing agents([c33a872](https://github.com/ofkm/arcane/commit/c33a872370ce82cc59839078f90448c6ce90daa1) by @kmendell)
- create database in docker build([24b33e8](https://github.com/ofkm/arcane/commit/24b33e8715faa0cff1d814df4427de8bd2d2415c) by @kmendell)

### Documentation

- update template docs with new root url([8c8a576](https://github.com/ofkm/arcane/commit/8c8a576c366c703114f3bdecb9ab25f118cef5ab) by @kmendell)
- add agent docs([a01dc39](https://github.com/ofkm/arcane/commit/a01dc397671cecc4a9024ee668113a68a8beb0d2) by @kmendell)
- add agent category([39d8201](https://github.com/ofkm/arcane/commit/39d8201e4e0707f8c7cf26e3e802796bfd1d00f4) by @kmendell)
- update agent docs([9971a9a](https://github.com/ofkm/arcane/commit/9971a9ab938a03834d7b5d4b87a085647d7b06ce) by @kmendell)
- update agent docs([419ce4d](https://github.com/ofkm/arcane/commit/419ce4d0b7e704be89916da4c77a6dc7f83cbd43) by @kmendell)
- add agent config docs([417a8b0](https://github.com/ofkm/arcane/commit/417a8b09e2f93d35137184b04633f24878f54326) by @kmendell)

### Dependencies

- bump tar-fs from 2.1.2 to 2.1.3 in the npm_and_yarn group ([#261](https://github.com/ofkm/arcane/pull/261) by @dependabot[bot])

### Other

- allow both envs([8521b7b](https://github.com/ofkm/arcane/commit/8521b7bf252d1d665e9cfa979fb9b43986b2b15e) by @kmendell)
- create db in test script([428b827](https://github.com/ofkm/arcane/commit/428b8277ede96b15f4e0902078fd82c35695c895) by @kmendell)
- fix test setup script([2a75cfb](https://github.com/ofkm/arcane/commit/2a75cfb3055672315c2d4f4be4a73b197df0a994) by @kmendell)
- fix migration logic([f523d41](https://github.com/ofkm/arcane/commit/f523d41331c28e2c60a1e0fe7c0507de032a2489) by @kmendell)
- add better static ip logging([327bb30](https://github.com/ofkm/arcane/commit/327bb3010f0dfd8bf233f0d06befe21933cecfe4) by @kmendell)
- remove stacks from agent headers([883a069](https://github.com/ofkm/arcane/commit/883a0696ca2b63e2751195be998380f9001bcae1) by @kmendell)
- code review fixes"([c374480](https://github.com/ofkm/arcane/commit/c374480c537c30bd0e14a632c2600978061fd4c6) by @kmendell)
- add missing agent types([#241](https://github.com/ofkm/arcane/pull/241) by @kmendell)
- move where db is created([d4fcda0](https://github.com/ofkm/arcane/commit/d4fcda04678a409538ba8393d7db0750221b4cec) by @kmendell)
- bump the dev-dependencies group with 2 updates ([#249](https://github.com/ofkm/arcane/pull/249) by @dependabot[bot])
- bump the prod-dependencies group across 1 directory with 10 updates ([#267](https://github.com/ofkm/arcane/pull/267) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.14.0...v0.15.0

## v0.14.0

### New features

- compose and .env template ([#231](https://github.com/ofkm/arcane/pull/231) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.13.1...v0.14.0

## v0.13.1

### Bug fixes

- re-release 0.13.0 as 0.13.1([bc2e4a2](https://github.com/ofkm/arcane/commit/bc2e4a2edcfe225aee4df50e8d98b06e6b2de7c4) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.13.0...v0.13.1

## v0.13.0

### New features

- allow changing user usernames([74321b5](https://github.com/ofkm/arcane/commit/74321b52e891cb25c8d205caf4c451696fc3c200) by @kmendell)
- make compose editor widths resizeable([64c33e6](https://github.com/ofkm/arcane/commit/64c33e65c87146d9cedc5647b2840b3ca6623a13) by @kmendell)
- simplify container and satck detail pages ([#227](https://github.com/ofkm/arcane/pull/227) by @kmendell)

### Bug fixes

- theming not applying correct values([e0d125e](https://github.com/ofkm/arcane/commit/e0d125e5793f242efc787304664fe7166843dfa4) by @kmendell)
- update size classes for consistency across components([3ceb93d](https://github.com/ofkm/arcane/commit/3ceb93df9bbf3bfce040ca2d277670786bf116db) by @kmendell)
- make font size more consistant in editors([efbbe75](https://github.com/ofkm/arcane/commit/efbbe75217f292e8a38fb2b6b8985b7e6c79e264) by @kmendell)
- container log performance issues ([#222](https://github.com/ofkm/arcane/pull/222) by @kmendell)
- remove old references to app-settings.json([65f20d1](https://github.com/ofkm/arcane/commit/65f20d1415b4f174172b212a425949356131d03a) by @kmendell)

### Other

- remove tailwind config from components.json([f58ddca](https://github.com/ofkm/arcane/commit/f58ddca47bfe94b9acaf86496024285e6f218960) by @kmendell)
- bump the prod-dependencies group with 2 updates ([#220](https://github.com/ofkm/arcane/pull/220) by @dependabot[bot])
- fix types of converter service([9b10e2a](https://github.com/ofkm/arcane/commit/9b10e2a1d13ddc020ad6c1d7f937dac431a510c1) by @kmendell)
- fix lexical analysis in converter service([d02e8d0](https://github.com/ofkm/arcane/commit/d02e8d0b83b15dc2ff63a3beb5236be266d0e24d) by @kmendell)
- update imports from 'bits-ui' to '$lib/utils.js' for consistency([448500c](https://github.com/ofkm/arcane/commit/448500ceb9c71f60547868bb96aafd4081c39bfe) by @kmendell)
- run formatter([9283765](https://github.com/ofkm/arcane/commit/9283765cf9a05518376a0346e27bfe2b9bc9656e) by @kmendell)
- revert lucide svelte version([40e3f30](https://github.com/ofkm/arcane/commit/40e3f30f4c8d0ee8908a3fde5f47c88e38c57d1c) by @kmendell)
- revert lucide svelte version([e2a5d53](https://github.com/ofkm/arcane/commit/e2a5d53520d99e1dffe648138123f4caca385427) by @kmendell)
- bump the prod-dependencies group with 2 updates ([#223](https://github.com/ofkm/arcane/pull/223) by @dependabot[bot])
- bump the prod-dependencies group with 2 updates ([#224](https://github.com/ofkm/arcane/pull/224) by @dependabot[bot])
- bump bits-ui from 1.8.0 to 2.1.0 in the frontend-major-updates group ([#225](https://github.com/ofkm/arcane/pull/225) by @dependabot[bot])
- update tailwindcss to version 4.1.7 and refactor class names for consistency([f585b94](https://github.com/ofkm/arcane/commit/f585b94cd875c23e1df91cf6fc470fd2a9581455) by @kmendell)
- bump the prod-dependencies group with 4 updates ([#228](https://github.com/ofkm/arcane/pull/228) by @dependabot[bot])
- add new screenshot([d9e826a](https://github.com/ofkm/arcane/commit/d9e826ab5d69b1e8fd74c5a0d7b8a70f6e1b429d) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.12.0...v0.13.0

## v0.12.0

### New features

- stack logs tab([696d74a](https://github.com/ofkm/arcane/commit/696d74a2391acae08c1fb306a6ae26463bf5bf50) by @kmendell)
- convert docker run to docker compose ([#219](https://github.com/ofkm/arcane/pull/219) by @kmendell)

### Bug fixes

- external networks names not being respected([712fa00](https://github.com/ofkm/arcane/commit/712fa001b672212a98d61633dca96d3092b29a22) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.11.1...v0.12.0

## v0.11.1

### Bug fixes

- largest images differ on dashboard and container images([9ffd0f6](https://github.com/ofkm/arcane/commit/9ffd0f68378518e2b717a078d4800578395228ba) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.11.0...v0.11.1

## v0.11.0

### New features

- save page sizes for all tables([e01d7eb](https://github.com/ofkm/arcane/commit/e01d7ebd05d93f1b9a716ec8dae4535c8e0e1f2a) by @kmendell)

### Bug fixes

- stack deployments for external networks ([#199](https://github.com/ofkm/arcane/pull/199) by @kmendell)
- use correct stack api endpoints([4ea2c12](https://github.com/ofkm/arcane/commit/4ea2c125319df1b797842f649f43ae649414bbd4) by @kmendell)
- cleanup failed stack deployments if they fail([6fa7bd7](https://github.com/ofkm/arcane/commit/6fa7bd71d511e1b0286e07e6165470c6abfdada0) by @kmendell)
- dashboard overview card arrangement ([#215](https://github.com/ofkm/arcane/pull/215) by @kmendell)

### Dependencies

- bump ajinabraham/njsscan-action from 6 to 9 ([#202](https://github.com/ofkm/arcane/pull/202) by @dependabot[bot])

### Other

- bump the dev-dependencies group with 2 updates ([#201](https://github.com/ofkm/arcane/pull/201) by @dependabot[bot])
- upgrade deps excluding svelte([aee3b6d](https://github.com/ofkm/arcane/commit/aee3b6d3ad2ac92fb1d65ee2db5ee0abddbae5b7) by @kmendell)
- fix the existing e2e tests([338dc57](https://github.com/ofkm/arcane/commit/338dc57b6bd30ab5298b9c7bdd647a5b34ac2c71) by @kmendell)
- update workflow to use built int docker([284f2c6](https://github.com/ofkm/arcane/commit/284f2c6364826c5bb7466e8d2c93d278649e318f) by @kmendell)
- create .env in test workflow([2f2e2aa](https://github.com/ofkm/arcane/commit/2f2e2aa5ddde0f4f4f9d9712cbf0564f835e48c1) by @kmendell)
- cleanup comments and logging([540650b](https://github.com/ofkm/arcane/commit/540650b4261f48d5f2703f0d80d76de03c9b537d) by @kmendell)
- custom stack implementation ([#208](https://github.com/ofkm/arcane/pull/208) by @kmendell)
- bump the prod-dependencies group across 1 directory with 3 updates ([#216](https://github.com/ofkm/arcane/pull/216) by @dependabot[bot])
- bump the prod-dependencies group with 3 updates ([#217](https://github.com/ofkm/arcane/pull/217) by @dependabot[bot])
- remove tailwind.config.ts([95bcc32](https://github.com/ofkm/arcane/commit/95bcc32efe93d4d9636b4a555527b2abf38921bd) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.10.0...v0.11.0

## v0.10.0

### New features

- environment variable support in compose files ([#195](https://github.com/ofkm/arcane/pull/195) by @kmendell)

### Bug fixes

- table selection states not getting invailidated([d1ef3cb](https://github.com/ofkm/arcane/commit/d1ef3cb4a0656bfb95736dcd0fcaab11649d4e18) by @kmendell)
- stacks not starting with more than one network ([#191](https://github.com/ofkm/arcane/pull/191) by @kmendell)
- improve loading speed of stack and container pages ([#194](https://github.com/ofkm/arcane/pull/194) by @kmendell)

### Documentation

- clean up and redesign docs ([#189](https://github.com/ofkm/arcane/pull/189) by @kmendell)

### Other

- change header text to be more generalized([78835b3](https://github.com/ofkm/arcane/commit/78835b34d99e5d754c594353ab06fe20c76290c7) by @kmendell)
- bump the prod-dependencies group with 3 updates ([#192](https://github.com/ofkm/arcane/pull/192) by @dependabot[bot])
- add nodejs scan([0268696](https://github.com/ofkm/arcane/commit/026869685a61580ca12946782c59716d116f3cde) by @kmendell)
- eslint fixes([f9c8361](https://github.com/ofkm/arcane/commit/f9c8361d0d7fe07d2d849dc74cbb913e2745c577) by @kmendell)
- more eslint fixes([c31defe](https://github.com/ofkm/arcane/commit/c31defe0dcde2c6a6093475ea25f1bab5076855e) by @kmendell)
- clean up and eslint fixes([3426e87](https://github.com/ofkm/arcane/commit/3426e870a34a001f125648996227d0517c8fd4bf) by @kmendell)
- more eslint fixes([8bc6621](https://github.com/ofkm/arcane/commit/8bc6621fe114f38014daaf9c3eaa5b902bafb2d6) by @kmendell)
- remove required props([4779008](https://github.com/ofkm/arcane/commit/4779008e9e621bdf15b6fc0968cff8139a7985f4) by @kmendell)
- bump eslint-plugin-svelte from 3.6.0 to 3.7.0 in the dev-dependencies group ([#193](https://github.com/ofkm/arcane/pull/193) by @dependabot[bot])
- update button styles ([#196](https://github.com/ofkm/arcane/pull/196) by @kmendell)
- remove unused imports([f61cc22](https://github.com/ofkm/arcane/commit/f61cc224a527af51eb763cb01bba3f1b1a21bbb4) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.9.2...v0.10.0

## v0.9.2

### Bug fixes

- cache image maturity results to improve page loading([ee6eb1e](https://github.com/ofkm/arcane/commit/ee6eb1e52d31aa319f8148bce902e2d5696b97d4) by @kmendell)

### Documentation

- fix sidebar on mobile devices([eafc076](https://github.com/ofkm/arcane/commit/eafc076e87dedb2260b0f9a92e8eca4278a98bea) by @kmendell)

### Dependencies

- bump prettier-plugin-svelte from 3.3.3 to 3.4.0 in the dev-dependencies group ([#188](https://github.com/ofkm/arcane/pull/188) by @dependabot[bot])

### Other

- bump the prod-dependencies group with 2 updates ([#187](https://github.com/ofkm/arcane/pull/187) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.9.1...v0.9.2

## v0.9.1

### Bug fixes

- settings not loading values from json file([ad65e80](https://github.com/ofkm/arcane/commit/ad65e803c53e5c9f8b639e0620b6e85a61b50941) by @kmendell)
- volumes cant be deleted from volume details page([76bc5b8](https://github.com/ofkm/arcane/commit/76bc5b8e362b8e8de216d18d7f6acf9fd86d171b) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.9.0...v0.9.1

## v0.9.0

### New features

- add logged in users name in sidebar([e86659b](https://github.com/ofkm/arcane/commit/e86659bd94b3d4918ab17c3243d0e3c7a7512cf0) by @kmendell)
- oidc login support ([#172](https://github.com/ofkm/arcane/pull/172) by @kmendell)
- add dark / light mode toggle([f24cae1](https://github.com/ofkm/arcane/commit/f24cae1afcb26090005fe9fab4a9376a6725f749) by @kmendell)
- image maturity indicator and image update indicators ([#181](https://github.com/ofkm/arcane/pull/181) by @kmendell)

### Bug fixes

- selectedIds persisting after api call is returned([0c01485](https://github.com/ofkm/arcane/commit/0c0148504e29a165afef75b9d07c2794e4371335) by @kmendell)
- stacks not deploying if a health check is defined([664f330](https://github.com/ofkm/arcane/commit/664f330ac8fef08c71bc8f35b401978f4c9e44bd) by @kmendell)
- use svg icon over png([da5a591](https://github.com/ofkm/arcane/commit/da5a591327b2ac78c7ca89a017e6bc7d24d40d6d) by @kmendell)
- truncate long images names on dashboard table([87556c9](https://github.com/ofkm/arcane/commit/87556c94e9f3449977a8f035c0597834c1d82675) by @kmendell)
- sort images and containers but uptime and size([05cc599](https://github.com/ofkm/arcane/commit/05cc5992134040d76624b2e4525b071e0da1cc00) by @kmendell)
- duplicated service badge links on stack start([aca8932](https://github.com/ofkm/arcane/commit/aca8932a787703824c3f35c44851cc37407fabc7) by @kmendell)
- container logs duplicated and not formatted correctly([5aa5f04](https://github.com/ofkm/arcane/commit/5aa5f048f6c4b4ca36183c682daf1d3418cc1737) by @kmendell)
- UI consistency and layout updates ([#185](https://github.com/ofkm/arcane/pull/185) by @kmendell)

### Documentation

- add oidc documentation([f8f60bd](https://github.com/ofkm/arcane/commit/f8f60bd11726342c5e252af6970aebf247945cff) by @kmendell)
- add oidc documentation for ui config([5e3c6ba](https://github.com/ofkm/arcane/commit/5e3c6ba8005c78bcb663340992620f0ca4fea700) by @kmendell)

### Dependencies

- bump docker/build-push-action from 5 to 6 ([#182](https://github.com/ofkm/arcane/pull/182) by @dependabot[bot])

### Other

- cleanup some old comments([50cb424](https://github.com/ofkm/arcane/commit/50cb42468808107d72411250241811e97a3f1287) by @kmendell)
- update svelte-sonner to 1.0.0([3ad26ce](https://github.com/ofkm/arcane/commit/3ad26ce7b5a0b08c2a631c6322ae32215e77b1df) by @kmendell)
- bump @lucide/svelte from 0.509.0 to 0.510.0 in the prod-dependencies group across 1 directory ([#178](https://github.com/ofkm/arcane/pull/178) by @dependabot[bot])
- update tab list ui([d131d85](https://github.com/ofkm/arcane/commit/d131d85e634488d4e51647820a9d34ff63f82cb3) by @kmendell)
- add build workflow for next image([35cef3a](https://github.com/ofkm/arcane/commit/35cef3ad47dab582cf9ae509051c7ce959bd59d1) by @kmendell)
- set dummy env variables for docker build([6f299ed](https://github.com/ofkm/arcane/commit/6f299ed7386348c1f788c851017fa5f6f40d0e22) by @kmendell)
- disable blank issues([cb6023d](https://github.com/ofkm/arcane/commit/cb6023d388608de69d90b602ee67bbfa9d1c3321) by @kmendell)
- upgrade shadcn-svelte and tailwind classes ([#183](https://github.com/ofkm/arcane/pull/183) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.8.0...v0.9.0

## v0.8.0

### New features

- private docker registries ([#162](https://github.com/ofkm/arcane/pull/162) by @kmendell)
- remove delete button from actions dropdown menu for bulk removing ([#169](https://github.com/ofkm/arcane/pull/169) by @kmendell)
- used/unused filtering for images and volumes ([#170](https://github.com/ofkm/arcane/pull/170) by @kmendell)

### Bug fixes

- use uid/gid 200 in container ([#156](https://github.com/ofkm/arcane/pull/156) by @kmendell)
- importing stacks if files are in the data/stacks directory ([#161](https://github.com/ofkm/arcane/pull/161) by @kmendell)
- remove id columns from dashboard tables([a414cbb](https://github.com/ofkm/arcane/commit/a414cbb5777468b0e2cd4346eac83ba709f03eaa) by @kmendell)
- dockerhost from settings not being respected ([#171](https://github.com/ofkm/arcane/pull/171) by @kmendell)

### Documentation

- update quickstart with latest configuration([34dd97c](https://github.com/ofkm/arcane/commit/34dd97c2d60a9781bd9317157505b13136040f46) by @kmendell)
- fix volume mapping typos([435fb34](https://github.com/ofkm/arcane/commit/435fb349f990f4b7ed15223c33c3bea0a58739ec) by @kmendell)

### Other

- remove log-level from compose file([694a764](https://github.com/ofkm/arcane/commit/694a764bb95e66a228b4a4f8b28b10c397a24b17) by @kmendell)
- add arcane.svg ([6f7af5d](https://github.com/ofkm/arcane/commit/6f7af5d427634028c66d50fdff60c370b7fe9f5c) by @kmendell)
- bump the prod-dependencies group across 1 directory with 7 updates ([#167](https://github.com/ofkm/arcane/pull/167) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.7.1...v0.8.0

## v0.7.1

### Bug fixes

- show error messages in toasts ([#148](https://github.com/ofkm/arcane/pull/148) by @kmendell)
- compose stacks not starting from the stack directory([7090c4e](https://github.com/ofkm/arcane/commit/7090c4e0950274e0334bc229e5c3b1435ee3e22d) by @kmendell)
- container permissions and removed the need for DOCKER_GID([dde20c0](https://github.com/ofkm/arcane/commit/dde20c0cff5dea6812e29677dae8254ad41abaa1) by @kmendell)

### Other

- remove pull requests from eslint([76e27c9](https://github.com/ofkm/arcane/commit/76e27c9859acea0a6f227fd6c20a14ee25b34235) by @kmendell)
- add dependabot groups for npm([3808fc1](https://github.com/ofkm/arcane/commit/3808fc11687221bbd2f8842f9b70c1aadce06f67) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.7.0...v0.7.1

## v0.7.0

### New features

- container service link for stacks ([#131](https://github.com/ofkm/arcane/pull/131) by @kmendell)
- use stack names as folder names ([#143](https://github.com/ofkm/arcane/pull/143) by @kmendell)

### Bug fixes

- use data in relative path for base directory([7f8dd2c](https://github.com/ofkm/arcane/commit/7f8dd2cb213476ee30baac7faee990d41089d703) by @kmendell)
- use data in relative path for base directory([29ba132](https://github.com/ofkm/arcane/commit/29ba132eae64fc6eb3e1da57455623b9d3eeeab4) by @kmendell)
- container logs not streaming from server ([#138](https://github.com/ofkm/arcane/pull/138) by @kmendell)
- container stats not live updating ([#139](https://github.com/ofkm/arcane/pull/139) by @kmendell)
- onboarding errors and protections ([#142](https://github.com/ofkm/arcane/pull/142) by @kmendell)
- redirect to list view after removing a container or stack([0fa0f03](https://github.com/ofkm/arcane/commit/0fa0f03aa36c6a4da482d06226c075921c232c1e) by @kmendell)
- remove stack name link when its external([7499aee](https://github.com/ofkm/arcane/commit/7499aeeac6ebda4fa1fd5b24cb71b44a1aca30a2) by @kmendell)

### Other

- remove data files([9422299](https://github.com/ofkm/arcane/commit/9422299722fb2b7742a9d853053e040f98a7f704) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.6.0...v0.7.0

## v0.6.0

### New features

- .env configuration support ([#128](https://github.com/ofkm/arcane/pull/128) by @kmendell)

### Bug fixes

- remove ping group and iputils from container so GID 999 is available([4a9e619](https://github.com/ofkm/arcane/commit/4a9e6194cf38a00b4e3a8e71cabd72dd9c896e52) by @kmendell)
- user creation button not showing loading state([d79b2ff](https://github.com/ofkm/arcane/commit/d79b2ff76825f88fbe0c833515a17458bdef5002) by @kmendell)
- password policy not able to be saved([976cd83](https://github.com/ofkm/arcane/commit/976cd831bc064062a0329d0975dd1b64dd17bd32) by @kmendell)

### Other

- bump vite from 6.3.4 to 6.3.5 ([#123](https://github.com/ofkm/arcane/pull/123) by @dependabot[bot])
- bump typescript-eslint from 8.31.1 to 8.32.0 ([#120](https://github.com/ofkm/arcane/pull/120) by @dependabot[bot])
- bump eslint from 9.25.1 to 9.26.0 ([#124](https://github.com/ofkm/arcane/pull/124) by @dependabot[bot])
- bump mode-watcher from 1.0.4 to 1.0.6 ([#121](https://github.com/ofkm/arcane/pull/121) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.5.0...v0.6.0

## v0.5.0

### New features

- add confiramtion dialog before stopping all running containers([1a696c0](https://github.com/ofkm/arcane/commit/1a696c08e7b15f13bfdf4b0542d444facbeeb851) by @kmendell)

### Bug fixes

- use correct cursor on all buttons([50d4211](https://github.com/ofkm/arcane/commit/50d4211c23743c1e5fda6324be9220e7e367ae05) by @kmendell)
- loading states on action buttons not reflecting status([8305078](https://github.com/ofkm/arcane/commit/8305078dcd1fd07a89976466d90350d5e05e0b3f) by @kmendell)
- session cookie not being created on http sites ([#112](https://github.com/ofkm/arcane/pull/112) by @kmendell)

### Documentation

- add analytics to doc site([a7b381b](https://github.com/ofkm/arcane/commit/a7b381b9102c947e32914d46f690d9a06384164f) by @kmendell)

### Other

- update release script to use correct syntax([3a7c1b3](https://github.com/ofkm/arcane/commit/3a7c1b3b8b5898ade3091919870e5fd240dfa8b5) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.4.1...v0.5.0

## v0.4.1

### Bug fixes

- adjust ownership handling in entrypoint script([a3ec54a](https://github.com/ofkm/arcane/commit/a3ec54a058548a66ae9e637cdd6e34228c5e995b) by @kmendell)

### Documentation

- update wording of image features([c8ddbc9](https://github.com/ofkm/arcane/commit/c8ddbc92feda40d4e44100b2160998b1896dc6de) by @kmendell)
- update docker compose layout([8e0eaa7](https://github.com/ofkm/arcane/commit/8e0eaa7048788226b6c3f4fa126f83775c1eca7f) by @kmendell)

### Other

- add screenshot to readme([b3ade80](https://github.com/ofkm/arcane/commit/b3ade80285d4720f9590eea7a34575b2c9b62621) by @kmendell)
- update screenshot([3cf0c13](https://github.com/ofkm/arcane/commit/3cf0c13f8cb90f54bb87d7fbb1736994e1b94ade) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.4.0...v0.4.1

## v0.4.0

### New features

- image inspection page([c3f5665](https://github.com/ofkm/arcane/commit/c3f5665bf5c67077a9d21d33dc23ec0a530ea041) by @kmendell)
- volume inspection page ([#75](https://github.com/ofkm/arcane/pull/75) by @kmendell)
- network inspection page ([#76](https://github.com/ofkm/arcane/pull/76) by @kmendell)
- dashboard quick actions ([#77](https://github.com/ofkm/arcane/pull/77) by @kmendell)
- auto update containers and stacks ([#83](https://github.com/ofkm/arcane/pull/83) by @kmendell)
- user authentication ([#86](https://github.com/ofkm/arcane/pull/86) by @kmendell)

### Bug fixes

- show ipvaln/macvlan ip address on details page([77495da](https://github.com/ofkm/arcane/commit/77495da4b40a7da02a50deea336ced9a7885abe5) by @kmendell)
- disable autofill for input fields([c7ff1c0](https://github.com/ofkm/arcane/commit/c7ff1c063161a1bca8aff4b426db0011e8b19f48) by @kmendell)
- set default restart policy to unless-stopped([4c578e4](https://github.com/ofkm/arcane/commit/4c578e4d9faca22333f15f011ed2c98c46c3ebb3) by @kmendell)
- use for watching containers([e99ec10](https://github.com/ofkm/arcane/commit/e99ec10787af07e4f4e27e7fb8195c45ccde00c7) by @kmendell)
- make sure data is watched by effect([cd89d48](https://github.com/ofkm/arcane/commit/cd89d48677c1ebb899979663e7ddaeba9410705d) by @kmendell)
- container table showing when no containers found([4f63742](https://github.com/ofkm/arcane/commit/4f63742dd584a5d598876497b46c6d6090503938) by @kmendell)

### Documentation

- cleanup and fix some documentation([37e8ccd](https://github.com/ofkm/arcane/commit/37e8ccdd25b1a20774b5237b270835918a56f722) by @kmendell)
- fix sidebar([ffcd012](https://github.com/ofkm/arcane/commit/ffcd012dd619d7efbbe69dcce73c2497e43959d7) by @kmendell)
- remove architecture file([353b11a](https://github.com/ofkm/arcane/commit/353b11a38d4e630ecf80d6957c23e212eb458074) by @kmendell)
- update install guide and building docs([0249b58](https://github.com/ofkm/arcane/commit/0249b5839a8be55c37451abee3a905319efe1189) by @kmendell)
- fix typos and incorrect items([6079a52](https://github.com/ofkm/arcane/commit/6079a5290344c9d2a7f26b7a2908eba47acc02b1) by @kmendell)
- update guides section with troubleshootig info([5facc19](https://github.com/ofkm/arcane/commit/5facc198906014099b9f9b1fb10b0c5c02f93f69) by @kmendell)
- update note about registry credentials([6e0e5aa](https://github.com/ofkm/arcane/commit/6e0e5aaf207a1e9bd13cfccd19b68d407f125fd0) by @kmendell)

### Dependencies

- bump actions/cache from 3 to 4 ([#81](https://github.com/ofkm/arcane/pull/81) by @dependabot[bot])

### Other

- update dockerfile with labels([cc23955](https://github.com/ofkm/arcane/commit/cc239556f404f575f2bf3b9de6873e4c9803a5ef) by @kmendell)
- update readme([b785b79](https://github.com/ofkm/arcane/commit/b785b794d2a2cb6af46b4a3263b0002fb434b79e) by @kmendell)
- add assets for readme([05b95e4](https://github.com/ofkm/arcane/commit/05b95e4e0ae0d1d968d2bfa29009c0a703afc395) by @kmendell)
- create SECURITY.md([ac700eb](https://github.com/ofkm/arcane/commit/ac700ebffdf04d8991e1fe257262853befc72626) by @kmendell)
- add license([ae19fa1](https://github.com/ofkm/arcane/commit/ae19fa164fe4b6ff4009836e8575c94028f41eb2) by @kmendell)
- add docker and gha to dependabot([9956ffa](https://github.com/ofkm/arcane/commit/9956ffa911c841514e0a8b64dbc437f065cec947) by @kmendell)
- bump bits-ui from 1.3.19 to 1.4.0 ([#84](https://github.com/ofkm/arcane/pull/84) by @dependabot[bot])
- bump typescript-eslint from 8.31.0 to 8.31.1 ([#85](https://github.com/ofkm/arcane/pull/85) by @dependabot[bot])
- reate codeql.yml([75def23](https://github.com/ofkm/arcane/commit/75def235f539f5ad1d4884c1b7597064cd19b6d2) by @kmendell)
- bump bits-ui from 1.4.0 to 1.4.2 ([#87](https://github.com/ofkm/arcane/pull/87) by @dependabot[bot])
- bump sveltekit-superforms from 2.24.1 to 2.25.0 ([#88](https://github.com/ofkm/arcane/pull/88) by @dependabot[bot])
- add FUNDING.yml([d881fba](https://github.com/ofkm/arcane/commit/d881fbabda6b6d004122e1bd26265ebe481798ce) by @kmendell)
- add eslint workflow([fffebad](https://github.com/ofkm/arcane/commit/fffebadbef055f7ade70e172bcdd26047a9d5c28) by @kmendell)
- change eslint to run on ubuntu 22.04([3880e67](https://github.com/ofkm/arcane/commit/3880e675b87c7cfb8f8dd012896b291e4ccb36eb) by @kmendell)
- update package-lock.json([2f57c13](https://github.com/ofkm/arcane/commit/2f57c134851409a851d0ce94ad417d8759237c41) by @kmendell)
- bump bits-ui from 1.4.2 to 1.4.3 ([#91](https://github.com/ofkm/arcane/pull/91) by @dependabot[bot])
- bump @sveltejs/kit from 2.20.7 to 2.20.8 ([#92](https://github.com/ofkm/arcane/pull/92) by @dependabot[bot])
- add issue type to feature template([27a5082](https://github.com/ofkm/arcane/commit/27a50824255fafcfb32d4b0b1f9fec675c722c9b) by @kmendell)
- add issue type to bug template([5ddbb9d](https://github.com/ofkm/arcane/commit/5ddbb9dd7d867210dd132c5b022b6c8b0cb4f78f) by @kmendell)
- update readme layout([fd6b77a](https://github.com/ofkm/arcane/commit/fd6b77acff75beaae13c1f37b8453ef411f89ee4) by @kmendell)
- update eslint workflow([3068a8e](https://github.com/ofkm/arcane/commit/3068a8e36c1e455b4fe385ef65d66646b747020e) by @kmendell)
- Rename contributing.md to CONTRIBUTING.md([aae2e5a](https://github.com/ofkm/arcane/commit/aae2e5a4ebf99c0f30291f636ebf80ecca5a9008) by @kmendell)
- remove header from contributing([7ce2d2a](https://github.com/ofkm/arcane/commit/7ce2d2a18c58a133b90f0ee1970a83f8bfce0230) by @kmendell)
- add svelte-check matcher([dbf6a68](https://github.com/ofkm/arcane/commit/dbf6a68bb18e27e2c3880e14e164a6f34355a8df) by @kmendell)
- add svelte-check workflow([d41a915](https://github.com/ofkm/arcane/commit/d41a915786c076c7aa5bc7eadd10a4d662a37dc5) by @kmendell)
- update eslint workflow([8953180](https://github.com/ofkm/arcane/commit/895318067e33b0571e0b1d3b2fca329f640f3fee) by @kmendell)
- bump eslint version([307663d](https://github.com/ofkm/arcane/commit/307663dc409156fe02af14407c41d442e2e6019b) by @kmendell)
- api, tables, and ui cleanup and refactor code, add e2e tests ([#96](https://github.com/ofkm/arcane/pull/96) by @kmendell)
- add note about private registries([469a5e9](https://github.com/ofkm/arcane/commit/469a5e920119ebd7f646af97205e3675720b52b3) by @kmendell)
- bump @lucide/svelte from 0.503.0 to 0.507.0 ([#103](https://github.com/ofkm/arcane/pull/103) by @dependabot[bot])
- bump svelte-check from 4.1.6 to 4.1.7 ([#99](https://github.com/ofkm/arcane/pull/99) by @dependabot[bot])
- bump bits-ui from 1.4.3 to 1.4.6 ([#101](https://github.com/ofkm/arcane/pull/101) by @dependabot[bot])
- bump zod from 3.24.3 to 3.24.4 ([#102](https://github.com/ofkm/arcane/pull/102) by @dependabot[bot])

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.3.0...v0.4.0

## v0.3.0

### New features

- settings page overhaul ([#48](https://github.com/ofkm/arcane/pull/48) by @kmendell)
- add in-use/unused badge on volumes and images([75ea68b](https://github.com/ofkm/arcane/commit/75ea68b04164f734af5d9fdc560fd983620d6a96) by @kmendell)
- add create container logic ([#53](https://github.com/ofkm/arcane/pull/53) by @kmendell)
- mass-delete images, volumes, and networks ([#69](https://github.com/ofkm/arcane/pull/69) by @kmendell)
- add container resource card([37ec736](https://github.com/ofkm/arcane/commit/37ec736c4bb0c58bb2bf65681e04ad5e4bd280a1) by @kmendell)

### Bug fixes

- unused badge color and layout([67e5bc5](https://github.com/ofkm/arcane/commit/67e5bc552f814af8d4e77a26f415c58a65c4de4f) by @kmendell)
- add link to container details in table column([72bd842](https://github.com/ofkm/arcane/commit/72bd8425439fdbca4cf44af2035869d0e5dc9406) by @kmendell)
- custom badge colors and look([a1e59bd](https://github.com/ofkm/arcane/commit/a1e59bd895fa681332b13dd8a6e668ef885a5c14) by @kmendell)
- remove badges on detail pages([4404bd2](https://github.com/ofkm/arcane/commit/4404bd268b61b79118198b52899585f05f21b2ab) by @kmendell)
- remove badges on detail pages([1da4c79](https://github.com/ofkm/arcane/commit/1da4c791f22a03214953a3786bfa1bb9dc54f062) by @kmendell)
- remove docker connected label from sidebar([13d9060](https://github.com/ofkm/arcane/commit/13d90601af75c0df2ae7eefc389778b567ff5ddb) by @kmendell)
- use new status badge instead of custom-badge([90303a6](https://github.com/ofkm/arcane/commit/90303a64a749bcc9754ce8cdaa3a1597c5dbbe9b) by @kmendell)
- disable checkbox if stack is external([93884eb](https://github.com/ofkm/arcane/commit/93884ebeaffec8412f1e4ab6371b6d2c19cf596d) by @kmendell)
- show total image size in dashboard card([9e4749c](https://github.com/ofkm/arcane/commit/9e4749ccd42538e3b44b2e919322daff8da40220) by @kmendell)
- show docker engine version in card([8e5fc5b](https://github.com/ofkm/arcane/commit/8e5fc5b3eea8db26f11ebfe951402093addd97f6) by @kmendell)
- image pulling not repecting user defined tag([41af290](https://github.com/ofkm/arcane/commit/41af2909f79b8e6e5d4fc7bc0a0e26193ad59dd0) by @kmendell)
- stacks not saving on edit([ba13d7b](https://github.com/ofkm/arcane/commit/ba13d7bbda14349d5f25cafa74ce74284448bc38) by @kmendell)
- restore yaml editor functionality([f0484ec](https://github.com/ofkm/arcane/commit/f0484ecca5ca399769d73ca7ac6c164c4b5b3bc9) by @kmendell)
- add api endpoints for stacks and container actions ([#73](https://github.com/ofkm/arcane/pull/73) by @kmendell)

### Documentation

- setup documentation WIP ([#72](https://github.com/ofkm/arcane/pull/72) by @kmendell)

### Other

- bump svelte from 5.28.1 to 5.28.2 ([#47](https://github.com/ofkm/arcane/pull/47) by @dependabot[bot])
- bump vite from 6.3.2 to 6.3.3 ([#55](https://github.com/ofkm/arcane/pull/55) by @dependabot[bot])
- use neutral theme([de3952a](https://github.com/ofkm/arcane/commit/de3952a9c890dc1d4fb0e40c7139d29419c010fb) by @kmendell)
- cleanup dashboard links([5ec6edc](https://github.com/ofkm/arcane/commit/5ec6edc79bdd33202f533926807bf9017c17cbb5) by @kmendell)
- change wording of readme([b42c013](https://github.com/ofkm/arcane/commit/b42c01393df8dfbd3d21b7ea8686f0351e9c8744) by @kmendell)
- fix docker-service([5acfd98](https://github.com/ofkm/arcane/commit/5acfd98e8e2aecfbabc6b26256d33a7809545ad8) by @kmendell)
- remove unused CSS variables and styles([25170a3](https://github.com/ofkm/arcane/commit/25170a3c1c6cd99af184c57efdd6d1105cf8bac6) by @kmendell)
- add prettier formatting([215221d](https://github.com/ofkm/arcane/commit/215221da866380eb5e60e0e3f8eaba75a6c4addd) by @kmendell)
- clean up unused imports and comments across multiple components([9a1afa6](https://github.com/ofkm/arcane/commit/9a1afa68e3f31c733029f22547b6d3da2e3ae3c8) by @kmendell)
- clean up import statements in docker-service.ts([99d3f76](https://github.com/ofkm/arcane/commit/99d3f76dd5c3e6014c9b01e46683d79300cb7cb1) by @kmendell)
- reorganize services and types ([#71](https://github.com/ofkm/arcane/pull/71) by @kmendell)
- remove npmrc([a452c2d](https://github.com/ofkm/arcane/commit/a452c2dc2c9ccb1a2603bf058cd35b9efdaab775) by @kmendell)
- format code([6308a6a](https://github.com/ofkm/arcane/commit/6308a6ae3cb134e185d923e5a43b446f628ead58) by @kmendell)
- remove unused imports([8ce5629](https://github.com/ofkm/arcane/commit/8ce562978485af1825acaf849e0847f9f6a5b152) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.2.0...v0.3.0

## v0.2.0

### New features

- link stack containers to container details page ([#41](https://github.com/ofkm/arcane/pull/41) by @kmendell)
- add yaml editor component ([#44](https://github.com/ofkm/arcane/pull/44) by @kmendell)
- implement full docker compose spec ([#45](https://github.com/ofkm/arcane/pull/45) by @kmendell)

### Other

- bump typescript-eslint from 8.30.1 to 8.31.0 ([#38](https://github.com/ofkm/arcane/pull/38) by @dependabot[bot])
- bump eslint from 9.25.0 to 9.25.1 ([#37](https://github.com/ofkm/arcane/pull/37) by @dependabot[bot])
- improve dockerfile([1a66037](https://github.com/ofkm/arcane/commit/1a66037f6e01a25efa4370190ebf6faea1a742be) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.1.1...v0.2.0

## v0.1.1

### Bug fixes

- container details card layout([94fde0e](https://github.com/ofkm/arcane/commit/94fde0e470043b519d27dfd6e5aa0c27779496ae) by @kmendell)
- container env details layout([b2f7e28](https://github.com/ofkm/arcane/commit/b2f7e28fd31875c768c845ab4cbbc8e99406ea01) by @kmendell)
- container port details layout([721cacb](https://github.com/ofkm/arcane/commit/721cacb35292ec06060afbc6fa0b4f7fbddaca08) by @kmendell)
- make container details grid more reponsive([17b5abf](https://github.com/ofkm/arcane/commit/17b5abf55d5f37a6f02ae4d7f236c9a65beb63ba) by @kmendell)
- log display improvements([8343c9d](https://github.com/ofkm/arcane/commit/8343c9d3dd71cb85297de817a97c764b455848b6) by @kmendell)

### Other

- bump @lucide/svelte from 0.501.0 to 0.503.0 ([#39](https://github.com/ofkm/arcane/pull/39) by @dependabot[bot])
- add release workflow([0fa9aae](https://github.com/ofkm/arcane/commit/0fa9aaea598fc61a2105b2cc3f3f82465e3255a9) by @kmendell)

**Full Changelog**: https://github.com/ofkm/arcane/compare/v0.1.0...v0.1.1

## v0.1.0

### New features

- add container logs([213dc2f](https://github.com/ofkm/arcane/commit/213dc2f8bdef9540a2a64f40d9b57d949ff889db) by @kmendell)
- application settings page([10084f8](https://github.com/ofkm/arcane/commit/10084f832b11c02eb93a3aa1b76f644497ce0f6e) by @kmendell)
- redesign dashboard page([5ed6aa1](https://github.com/ofkm/arcane/commit/5ed6aa12aacac5aea6dee682336b115e1f8c4ce4) by @kmendell)
- redesign ui to be more modern([942d674](https://github.com/ofkm/arcane/commit/942d674792f9be891f76d5ac581969a7e99e7608) by @kmendell)
- update sidebar ui([9547de6](https://github.com/ofkm/arcane/commit/9547de6ae30e60f8560277a0dd365be077989730) by @kmendell)
- initial stakc implementation([924b3f1](https://github.com/ofkm/arcane/commit/924b3f1483d79a4ae314b2be16d4f2da1ea4acca) by @kmendell)
- configurable stack directory ([#13](https://github.com/ofkm/arcane/pull/13) by @kmendell)
- create and delete volumes ([#29](https://github.com/ofkm/arcane/pull/29) by @kmendell)
- pull/remove images ([#33](https://github.com/ofkm/arcane/pull/33) by @kmendell)
- filter and sorting on all tables ([#35](https://github.com/ofkm/arcane/pull/35) by @kmendell)
- app version update notification ([#36](https://github.com/ofkm/arcane/pull/36) by @kmendell)

### Bug fixes

- improve container list table([13822be](https://github.com/ofkm/arcane/commit/13822befb2db7793feb75baa2e821edb53c2243d) by @kmendell)
- pull real data for dashboard([d66c735](https://github.com/ofkm/arcane/commit/d66c73540a39deddbc81a56e655573a6a2d176c8) by @kmendell)
- improve image list page([a46e249](https://github.com/ofkm/arcane/commit/a46e2493e99059ac850b0528897e9708019a7ff5) by @kmendell)
- ensure we are using consistant data tables([2e5ec48](https://github.com/ofkm/arcane/commit/2e5ec48bfb4c9861fefa3273bd919445f38de032) by @kmendell)
- type error fixes([75a2997](https://github.com/ofkm/arcane/commit/75a2997f18f4366d4c70f8fdf5025c4cd3c8af83) by @kmendell)
- dockerfile and docker socket permissions([3b1359d](https://github.com/ofkm/arcane/commit/3b1359df3841f9722a2d61216905afc208bfe84d) by @kmendell)
- use /app/data for settings and stack storage ([#18](https://github.com/ofkm/arcane/pull/18) by @kmendell)
- button size consistancy([03b636d](https://github.com/ofkm/arcane/commit/03b636dfd2e47078f848d54232edb887438afd15) by @kmendell)
- use correct github url([ee2a49c](https://github.com/ofkm/arcane/commit/ee2a49cc6959cb120a6e4d1353400228edbb4b6e) by @kmendell)

### Dependencies

- bump dockerode from 4.0.5 to 4.0.6 ([#1](https://github.com/ofkm/arcane/pull/1) by @dependabot[bot])

### Other

- initial commit([1ef5cdc](https://github.com/ofkm/arcane/commit/1ef5cdc13ba139fe82b5821919bcd83491dfc11e) by @kmendell)
- add the rest of the routes([898acf9](https://github.com/ofkm/arcane/commit/898acf97b429f3ab6b83363036e1a23855cb0a3a) by @kmendell)
- add docker connection logic([52bdcfa](https://github.com/ofkm/arcane/commit/52bdcfaa416149d0fc2f3d0cfd8b7d7eca17c2b1) by @kmendell)
- move table actions([ecf73ca](https://github.com/ofkm/arcane/commit/ecf73ca76975804553aa25aedd72954ac06ff67d) by @kmendell)
- improve container details page([46b4699](https://github.com/ofkm/arcane/commit/46b4699bd9d1fc26a79a663ef27275efb41b86e8) by @kmendell)
- improve container details page([d7d5d51](https://github.com/ofkm/arcane/commit/d7d5d510c9d560dfb29663e78f3820abbfe40b61) by @kmendell)
- add docker build files, and scripts([6505e66](https://github.com/ofkm/arcane/commit/6505e66b8466556716eeef40066b885711dfc43f) by @kmendell)
- update logo([34c6e46](https://github.com/ofkm/arcane/commit/34c6e4655bb0bab6e1bed16454f2b39650463e8a) by @kmendell)
- add issue templates([265e89c](https://github.com/ofkm/arcane/commit/265e89c26851e64f4e0cdc1a2f8df8b484aaeba7) by @kmendell)
- update release script([4680e6b](https://github.com/ofkm/arcane/commit/4680e6b39a90c6ecc9602e024f6987ce53b73112) by @kmendell)
- update release script([220df9b](https://github.com/ofkm/arcane/commit/220df9b482e9d2dd1c6a52fcb54806c263376bed) by @kmendell)

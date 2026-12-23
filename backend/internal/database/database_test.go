package database

import (
	stdsql "database/sql"
	"encoding/json/v2"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/pressly/goose/v3"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/database/migrations"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/sqlite"
)

func sqliteMigrationVersions(t *testing.T) []int64 {
	t.Helper()
	db, err := stdsql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, nil)
	require.NoError(t, err)
	versions := []int64{}
	for _, source := range provider.ListSources() {
		versions = append(versions, source.Version)
	}
	return versions
}

func TestMigrateDatabase_UpgradesV2Database(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-v2.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, migrations.BaselineVersion))
	// Arcane v2 records every historical SQL migration below the baseline.
	for version := int64(1); version < migrations.BaselineVersion; version++ {
		_, err := rawDB.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, true)`, version)
		require.NoError(t, err)
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, latestMigrationVersion))
	versions := sqliteMigrationVersions(t)
	assert.Equal(t, versions[len(versions)-1], readGooseSQLiteVersion(t, dsn))

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, migrations.BaselineVersion))
	assert.Equal(t, migrations.BaselineVersion, readGooseSQLiteVersion(t, dsn))
}

func TestMigrateDatabase_RejectsPreBaselineDatabase(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-old.db")
	_, err := rawDB.ExecContext(ctx, `CREATE TABLE goose_db_version (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		version_id INTEGER NOT NULL,
		is_applied INTEGER NOT NULL,
		tstamp TIMESTAMP DEFAULT (datetime('now'))
	)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, true), (?, true)`, migrations.BaselineVersion-1)
	require.NoError(t, err)

	err = migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, latestMigrationVersion)
	require.ErrorContains(t, err, "upgrade to Arcane v2.17.1 first")
	assert.Equal(t, migrations.BaselineVersion-1, readGooseSQLiteVersion(t, dsn))
}

func TestInitialize_CreatesSQLiteDirectory(t *testing.T) {
	tempDir := t.TempDir()
	dsn := "file:" + filepath.Join(tempDir, "nested", "arcane-test.db")

	db, err := Initialize(t.Context(), dsn, MigrationOptions{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.DirExists(t, filepath.Join(tempDir, "nested"))
	require.DirNotExists(t, filepath.Join("var", "folders"))
}

func TestMigrateDatabase_BlocksDowngradeWithoutFlag(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-test.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, latestMigrationVersion))
	targetVersion := downgradeTargetVersion(t)

	err := migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, targetVersion)
	require.Error(t, err)
	require.ErrorContains(t, err, "ARCANE_ALLOW_DOWNGRADE=true")
	require.ErrorContains(t, err, "newer than this Arcane binary supports")

	highestVersionVersions := sqliteMigrationVersions(t)
	highestVersion := highestVersionVersions[len(highestVersionVersions)-1]
	assert.Equal(t, highestVersion, readGooseSQLiteVersion(t, dsn))
}

func TestMigrateDatabase_DowngradesWhenAllowed(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-test.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, latestMigrationVersion))
	targetVersion := downgradeTargetVersion(t)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, targetVersion))
	assert.Equal(t, targetVersion, readGooseSQLiteVersion(t, dsn))
}

func TestMigration096_EdgeOnlyEnvironments_ConvertsDirectAndDowngrades(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-edge-only.db")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 95))
	_, err := rawDB.Exec(`INSERT INTO environments (id, name, api_url, status, enabled, is_edge, access_token) VALUES
		('0', 'Local', 'http://localhost:3552', 'online', TRUE, 0, NULL),
		('d1', 'Prod Server', 'http://prod-1:3553', 'online', TRUE, 0, 'token-d1'),
		('d2', 'prod  server!', 'http://prod-2:3553', 'offline', TRUE, 0, 'token-d2'),
		('d3', '', 'http://blank:3553', 'online', TRUE, 0, 'token-d3'),
		('d4', 'Ünïcode Name', 'http://unicode:3553', 'online', TRUE, 0, 'token-d4'),
		('d5', 'Staging', 'http://staging:3553', 'online', TRUE, 0, 'token-d5'),
		('e1', 'Staging Edge', 'edge://staging', 'online', TRUE, 1, NULL)`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 96))
	type environmentRow struct {
		apiURL      string
		status      string
		accessToken stdsql.NullString
	}
	environments := map[string]environmentRow{}
	rows, err := rawDB.Query(`SELECT id, api_url, status, access_token FROM environments`)
	require.NoError(t, err)
	for rows.Next() {
		var id string
		var row environmentRow
		require.NoError(t, rows.Scan(&id, &row.apiURL, &row.status, &row.accessToken))
		environments[id] = row
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())

	for id, apiURL := range map[string]string{
		"d1": "edge://prod-server-d1",
		"d2": "edge://prod-server-d2",
		"d3": "edge://d3",
		"d4": "edge://n-code-name",
		"d5": "edge://staging-d5",
	} {
		assert.Equal(t, environmentRow{apiURL: apiURL, status: "pending"}, environments[id], id)
	}
	assert.Equal(t, environmentRow{apiURL: "edge://staging", status: "online"}, environments["e1"])
	assert.Equal(t, environmentRow{apiURL: "http://localhost:3552", status: "online"}, environments["0"])

	var columnCount int
	require.NoError(t, rawDB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('environments') WHERE name = 'is_edge'`).Scan(&columnCount))
	assert.Zero(t, columnCount)
	require.NoError(
		t,
		rawDB.QueryRow("SELECT COUNT(*) FROM pragma_table_info('vulnerability_risk_snapshots') WHERE name IN ('score_average', '"+
			"score_weight', 'exploited_running')").Scan(&columnCount),
	)
	assert.Equal(t, 3, columnCount)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 95))
	isEdge := map[string]int{}
	rows, err = rawDB.Query(`SELECT id, is_edge FROM environments`)
	require.NoError(t, err)
	for rows.Next() {
		var id string
		var edge int
		require.NoError(t, rows.Scan(&id, &edge))
		isEdge[id] = edge
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	assert.Equal(t, map[string]int{"0": 0, "d1": 1, "d2": 1, "d3": 1, "d4": 1, "d5": 1, "e1": 1}, isEdge)
	require.NoError(
		t,
		rawDB.QueryRow("SELECT COUNT(*) FROM pragma_table_info('vulnerability_risk_snapshots') WHERE name IN ('score_average', '"+
			"score_weight', 'exploited_running')").Scan(&columnCount),
	)
	assert.Zero(t, columnCount)
}

func TestMigration100_RemovesDashboardReadPermission(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-dashboard-read.db")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 99))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('r1', 'Mixed', '["containers:list","dashboard:read","images:list"]'),
		('r2', 'Dashboard only', '["dashboard:read"]'),
		('r3', 'Untouched', '["volumes:list"]')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('k1', 'Key', 'hash', 'prefix')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission) VALUES
		('p1', 'k1', 'dashboard:read'),
		('p2', 'k1', 'containers:list')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 100))
	rolePermissions := map[string]string{}
	rows, err := rawDB.QueryContext(ctx, `SELECT id, permissions FROM roles WHERE id IN ('r1', 'r2', 'r3')`)
	require.NoError(t, err)
	for rows.Next() {
		var id, permissions string
		require.NoError(t, rows.Scan(&id, &permissions))
		rolePermissions[id] = permissions
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	assert.Equal(t, map[string]string{
		"r1": `["containers:list","images:list"]`,
		"r2": `[]`,
		"r3": `["volumes:list"]`,
	}, rolePermissions)
	var apiKeyPermission string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT group_concat(permission) FROM api_key_permissions WHERE api_key_id = 'k1'`).Scan(&apiKeyPermission))
	assert.Equal(t, "containers:list", apiKeyPermission)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 99))
	var r1Permissions string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'r1'`).Scan(&r1Permissions))
	assert.JSONEq(t, `["containers:list","images:list"]`, r1Permissions)
}

func TestMigration101_ConvertsCronSchedulesToFiveFields(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-cron-five-field.db")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 100))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES
		('pollingInterval', '0 0 * * * *'),
		('autoHealInterval', '@every 5m'),
		('scheduledPruneInterval', '30 2 * * *'),
		('projectsDirectory', 'a b c d e f')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO system_backup_policies (id, schedule) VALUES ('s1', '0 0 3 * * *'), ('s2', '@daily')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO volume_backup_policies (id, volume_name, schedule) VALUES ('v1', 'data', '0 */15 * * * *')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('systemVolumeBackupConfig',
		'{"policies":[{"id":"p1","enabled":true,"schedule":"0 0 2 * * *"},{"id":"p2","schedule":"@weekly"},{"id":"p3","schedule":"15 4 * * *"}]}')`)
	require.NoError(t, err)

	volumeConfigSchedules := func() []string {
		var value string
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'systemVolumeBackupConfig'`).Scan(&value))
		var config struct {
			Policies []struct {
				Schedule string `json:"schedule"`
			} `json:"policies"`
		}
		require.NoError(t, json.Unmarshal([]byte(value), &config))
		schedules := make([]string, 0, len(config.Policies))
		for _, policy := range config.Policies {
			schedules = append(schedules, policy.Schedule)
		}
		return schedules
	}

	schedules := func() map[string]string {
		values := map[string]string{}
		rows, queryErr := rawDB.QueryContext(ctx, `
			SELECT key, value FROM settings WHERE key IN ('pollingInterval', 'autoHealInterval', 'scheduledPruneInterval', 'projectsDirectory')
			UNION ALL SELECT id, schedule FROM system_backup_policies
			UNION ALL SELECT id, schedule FROM volume_backup_policies`)
		require.NoError(t, queryErr)
		for rows.Next() {
			var id, value string
			require.NoError(t, rows.Scan(&id, &value))
			values[id] = value
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		return values
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 101))
	assert.Equal(t, map[string]string{
		"pollingInterval":        "0 * * * *",
		"autoHealInterval":       "@every 5m",
		"scheduledPruneInterval": "30 2 * * *",
		"projectsDirectory":      "a b c d e f",
		"s1":                     "0 3 * * *",
		"s2":                     "@daily",
		"v1":                     "*/15 * * * *",
	}, schedules())
	assert.Equal(t, []string{"0 2 * * *", "@weekly", "15 4 * * *"}, volumeConfigSchedules())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 100))
	assert.Equal(t, map[string]string{
		"pollingInterval":        "0 0 * * * *",
		"autoHealInterval":       "@every 5m",
		"scheduledPruneInterval": "0 30 2 * * *",
		"projectsDirectory":      "a b c d e f",
		"s1":                     "0 0 3 * * *",
		"s2":                     "@daily",
		"v1":                     "0 */15 * * * *",
	}, schedules())
	assert.Equal(t, []string{"0 0 2 * * *", "@weekly", "0 15 4 * * *"}, volumeConfigSchedules())
}

func TestMigration102_CleansUpRBACPermissions(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-rbac-cleanup.db")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 101))
	pre102Permissions := strings.Fields(`
		users:list users:read users:create users:update users:delete roles:list roles:read apikeys:list
		apikeys:read apikeys:create apikeys:update apikeys:delete federated:list federated:read
		federated:create federated:update federated:delete settings:read settings:write environments:list
		environments:read environments:create environments:update environments:delete environments:pair
		environments:sync registries:list registries:read registries:create registries:update
		registries:delete registries:test registries:browse registries:delete-tags templates:list
		templates:read templates:create templates:update templates:delete variables:read variables:create
		variables:update variables:delete variables:sync git-repositories:list git-repositories:read
		git-repositories:create git-repositories:update git-repositories:delete git-repositories:test
		git-repositories:sync s3-destinations:list s3-destinations:read s3-destinations:create
		s3-destinations:update s3-destinations:delete s3-destinations:test s3-destinations:sync
		system-backups:read system-backups:manage system-backups:restore system-backups:recovery-key
		events:read events:delete customize:manage diagnostics:read containers:list containers:read
		containers:logs containers:create containers:start containers:stop containers:restart
		containers:redeploy containers:edit containers:kill containers:pause containers:delete
		containers:exec containers:autoupdate projects:list projects:read projects:logs projects:create
		projects:update projects:deploy projects:down projects:restart projects:delete projects:archive
		images:list images:read images:pull images:push images:build images:tag images:commit images:prune
		images:delete images:upload images:patch volumes:list volumes:read volumes:create volumes:rename
		volumes:delete volumes:prune volumes:upload volumes:backup networks:list networks:read
		networks:create networks:delete networks:prune networks:connect networks:disconnect swarm:read
		swarm:init swarm:join swarm:leave swarm:spec swarm:nodes swarm:services swarm:services:logs
		swarm:stacks swarm:configs swarm:secrets swarm:unlock podman:read podman:pods podman:quadlets
		podman:quadlets:lifecycle podman:kube podman:secrets podman:autoupdate gitops:list gitops:read
		gitops:create gitops:update gitops:delete gitops:sync gitops:lifecycle gitops:backup webhooks:list
		webhooks:create webhooks:update webhooks:delete jobs:manage notifications:manage system:read
		system:prune system:upgrade image-updates:read image-updates:check vulnerabilities:read
		vulnerabilities:scan vulnerabilities:manage build-workspaces:manage activities:read
		activities:cancel activities:delete
	`)
	pre102JSON, err := json.Marshal(pre102Permissions)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('r7', 'Custom admin', ?),
		('r8', 'Builder', '["images:build"]')`, string(pre102JSON))
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('r1', 'Customizer', '["containers:list","customize:manage"]'),
		('r2', 'Checker', '["image-updates:check","images:list"]'),
		('r3', 'Already applies', '["image-updates:check","image-updates:apply"]'),
		('r4', 'Untouched', '["volumes:list"]'),
		('r5', 'Renamed', '["containers:edit","jobs:manage","swarm:read","podman:quadlets:lifecycle","settings:write"]'),
		('r6', 'Settings reader', '["settings:read"]')`)
	require.NoError(t, err)
	catalogRoles := make(map[string]string, len(authz.AllPermissions()))
	for i, permission := range authz.AllPermissions() {
		if slices.Contains([]string{
			authz.PermGitOpsBidirectional, authz.PermProjectsJobsRun, authz.PermProjectsExport, authz.PermProjectsBackup, authz.PermProjectsRestore,
			authz.PermPluginsList, authz.PermPluginsRead, authz.PermPluginsExecute,
		}, permission) || strings.HasPrefix(permission, "variables:providers:") {
			continue
		}
		id := fmt.Sprintf("c%d", i)
		catalogRoles[id] = permission
		_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES (?, ?, ?)`, id, "Catalog "+id, `["`+permission+`"]`)
		require.NoError(t, err)
	}
	_, err = rawDB.ExecContext(ctx, `INSERT INTO environments (id, name, api_url, status, enabled) VALUES ('e1', 'Remote', 'edge://remote', 'online', TRUE)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES
		('k1', 'Key', 'hash', 'prefix'),
		('k2', 'Admin key', 'hash2', 'prefix2'),
		('k3', 'Builder key', 'hash3', 'prefix3')`)
	require.NoError(t, err)
	for i, permission := range pre102Permissions {
		_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES (?, 'k2', ?, NULL)`,
			fmt.Sprintf("a%d", i), permission)
		require.NoError(t, err)
	}
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
		('b1', 'k3', 'images:build', 'e1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
		('p1', 'k1', 'customize:manage', NULL),
		('p2', 'k1', 'image-updates:check', NULL),
		('p3', 'k1', 'image-updates:check', 'e1'),
		('p4', 'k1', 'containers:list', NULL),
		('p5', 'k1', 'swarm:services', 'e1'),
		('p6', 'k1', 'notifications:manage', NULL),
		('p7', 'k1', 'settings:read', 'e1'),
		('p8', 'k1', 'settings:update', NULL)`)
	require.NoError(t, err)

	rolePermissionsWhere := func(where string) map[string][]string {
		values := map[string][]string{}
		rows, queryErr := rawDB.QueryContext(ctx, `SELECT id, permissions FROM roles WHERE `+where)
		require.NoError(t, queryErr)
		for rows.Next() {
			var id, permissions string
			require.NoError(t, rows.Scan(&id, &permissions))
			var decoded []string
			require.NoError(t, json.Unmarshal([]byte(permissions), &decoded))
			slices.Sort(decoded)
			values[id] = decoded
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		return values
	}
	rolePermissions := func() map[string][]string {
		return rolePermissionsWhere(`id IN ('r1', 'r2', 'r3', 'r4', 'r5', 'r6')`)
	}
	apiKeyPermissionsFor := func(apiKeyID string) []string {
		values := []string{}
		rows, queryErr := rawDB.QueryContext(ctx, `SELECT permission || '@' || COALESCE(environment_id, '') FROM api_key_permissions
			WHERE api_key_id = ? ORDER BY permission, environment_id`, apiKeyID)
		require.NoError(t, queryErr)
		for rows.Next() {
			var value string
			require.NoError(t, rows.Scan(&value))
			values = append(values, value)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		slices.Sort(values)
		return values
	}
	apiKeyPermissions := func() []string {
		return apiKeyPermissionsFor("k1")
	}
	sorted := func(permissions ...string) []string {
		return slices.Sorted(slices.Values(permissions))
	}
	expanded := func(permissions ...string) []string {
		return sorted(authz.ExpandPermissions(permissions)...)
	}
	grants := func(environmentID string, permissions []string) []string {
		out := make([]string, len(permissions))
		for i, permission := range permissions {
			out[i] = permission + "@" + environmentID
		}
		return out
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 149))
	checker := expanded("image-updates:check", "image-updates:apply")
	assert.Equal(t, map[string][]string{
		"r1": {"containers:list"},
		"r2": expanded("image-updates:check", "image-updates:apply", "images:list"),
		"r3": checker,
		"r4": {"volumes:list"},
		"r5": expanded(
			"containers:update",
			"jobs:list", "jobs:read", "jobs:update", "jobs:run", "jobs:restart", "jobs:retry", "jobs:cancel", "jobs:ack",
			"swarm:read",
			"swarm-services:list", "swarm-services:read",
			"swarm-stacks:list", "swarm-stacks:read",
			"swarm-nodes:list", "swarm-nodes:read",
			"swarm-configs:list", "swarm-configs:read",
			"swarm-secrets:list", "swarm-secrets:read",
			"podman-quadlets:start", "podman-quadlets:stop", "podman-quadlets:restart",
			"settings:update", "environment-settings:update",
		),
		"r6": expanded("settings:read", "environment-settings:read"),
	}, rolePermissions())
	renamedCatalogPermissions := []string{
		"settings:read", "settings:update", "variables:read", "system-backups:read", "swarm:read",
		"podman:read", "image-updates:read", "image-updates:check", "vulnerabilities:read", "activities:read",
		"gitops:backup", "projects:deploy", "projects:create",
	}
	for id, permissions := range rolePermissionsWhere(`id LIKE 'c%'`) {
		permission := catalogRoles[id]
		assert.Equal(t, permissions, expanded(permissions...), "%s must be closed under catalog requirements", permission)
		assert.Subset(t, permissions, authz.ExpandPermissions([]string{permission}), permission)
		if !slices.Contains(renamedCatalogPermissions, permission) {
			assert.Equal(t, expanded(permission), permissions, permission)
		}
	}
	assert.Contains(t, rolePermissions()["r5"], "images:read")
	assert.Contains(t, rolePermissions()["r5"], "activities:list")
	assert.Equal(t, sorted(slices.Concat(
		grants("", checker),
		grants("e1", checker),
		grants("", []string{"containers:list"}),
		grants("e1", expanded("swarm-services:create", "swarm-services:update", "swarm-services:delete")),
		grants("", expanded("notifications:list", "notifications:read", "notifications:update", "notifications:delete", "notifications:test")),
		grants("e1", expanded("settings:read", "environment-settings:read")),
		grants("", expanded("settings:update", "environment-settings:update")),
	)...), apiKeyPermissions())
	assert.Equal(t, sorted(authz.AllPermissions()...), rolePermissionsWhere(`id = 'r7'`)["r7"])
	customAdmin := authz.NewPermissionSet()
	customAdmin.AddGlobal(rolePermissionsWhere(`id = 'r7'`)["r7"]...)
	assert.True(t, customAdmin.IsGlobalAdmin())
	assert.Equal(t, sorted(grants("", authz.AllPermissions())...), apiKeyPermissionsFor("k2"))
	assert.Contains(t, rolePermissionsWhere(`id = 'r8'`)["r8"], "build-workspaces:list")
	assert.Contains(t, apiKeyPermissionsFor("k3"), "build-workspaces:list@e1")
	var shortIDs int
	require.NoError(t, rawDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM api_key_permissions WHERE id NOT IN ('p2', 'p3', 'p4', 'p7', 'p8') AND id NOT LIKE 'a%' AND id <> 'b1' AND length(id) <> 36`,
	).Scan(&shortIDs))
	assert.Zero(t, shortIDs)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 101))
	assert.Equal(t, map[string][]string{
		"r1": {"containers:list"},
		"r2": sorted("image-updates:check", "images:list", "image-updates:read", "activities:read"),
		"r3": sorted("image-updates:check", "image-updates:read", "activities:read"),
		"r4": {"volumes:list"},
		"r5": sorted(
			"containers:edit", "containers:read", "containers:list",
			"images:read", "images:list", "networks:list", "volumes:list",
			"activities:read",
			"jobs:manage",
			"swarm:read",
			"podman:quadlets:lifecycle",
			"settings:write", "settings:read",
		),
		"r6": {"settings:read"},
	}, rolePermissions())
	assert.Equal(t, sorted(
		"activities:read@",
		"activities:read@e1",
		"containers:list@",
		"image-updates:check@",
		"image-updates:check@e1",
		"image-updates:read@",
		"image-updates:read@e1",
		"notifications:manage@",
		"settings:read@",
		"settings:read@e1",
		"settings:write@",
		"swarm:services@e1",
	), apiKeyPermissions())
	preserved := slices.DeleteFunc(slices.Clone(pre102Permissions), func(permission string) bool {
		return permission == "customize:manage"
	})
	assert.Equal(t, sorted(preserved...), rolePermissionsWhere(`id = 'r7'`)["r7"])
	assert.Equal(t, sorted(grants("", preserved)...), apiKeyPermissionsFor("k2"))
	assert.Equal(t, sorted("images:build", "images:list", "images:read", "activities:read"), rolePermissionsWhere(`id = 'r8'`)["r8"])
	assert.Equal(t, grants("e1", sorted("images:build", "images:list", "images:read", "activities:read")), apiKeyPermissionsFor("k3"))
}

func TestMigration104_AddsAgentEnrollmentToken(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-enrollment-tokens.db")
	hasTable := func() bool {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'enrollment_tokens'`).Scan(&count))
		return count == 1
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 104))
	assert.True(t, hasTable())
	_, err := rawDB.ExecContext(ctx, `INSERT INTO enrollment_tokens (id, name, token_hash, token_encrypted) VALUES ('t1', 'first', 'hash', 'enc-1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO enrollment_tokens (id, name, token_hash, token_encrypted) VALUES ('t2', 'second', 'hash', 'enc-2')`)
	require.Error(t, err, "token hashes are unique")
	_, err = rawDB.ExecContext(ctx, `INSERT INTO enrollment_tokens (id, name, token_hash, token_encrypted, environment_id, max_uses) VALUES ('t3', 'bound', 'hash-3', 'enc-3', 'env-1', 1)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO enrollment_tokens (id, name, token_hash, token_encrypted, environment_id) VALUES ('t4', 'bound again', 'hash-4', 'enc-4', 'env-1')`)
	require.Error(t, err, "an environment holds at most one bound token")
	_, err = rawDB.ExecContext(ctx, `INSERT INTO enrollment_tokens (id, name, token_hash, token_encrypted) VALUES ('t5', 'unbound', 'hash-5', 'enc-5')`)
	require.NoError(t, err, "unbound tokens are not limited by the environment index")
	_, err = rawDB.ExecContext(ctx, `INSERT INTO enrollment_tokens (id, name, token_hash) VALUES ('t6', 'no secret', 'hash-6')`)
	require.Error(t, err, "the encrypted token is required")

	var useCount int
	var maxUses, environmentID stdsql.NullString
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT use_count, max_uses, environment_id FROM enrollment_tokens WHERE id = 't1'`).Scan(&useCount, &maxUses, &environmentID))
	assert.Zero(t, useCount)
	assert.False(t, maxUses.Valid, "max uses defaults to unlimited")
	assert.False(t, environmentID.Valid)

	hasRequestHashColumn := func() bool {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('environments') WHERE name = 'enrollment_request_hash'`).Scan(&count))
		return count == 1
	}
	assert.True(t, hasRequestHashColumn())
	_, err = rawDB.ExecContext(ctx, `INSERT INTO environments (id, name, api_url, status, enabled) VALUES ('e1', 'one', 'agent://e1', 'pending', true), ('e2', 'two', 'agent://e2', 'pending', true)`)
	require.NoError(t, err, "environments without an enrollment request are not limited by the request index")
	_, err = rawDB.ExecContext(ctx, `UPDATE environments SET enrollment_request_hash = 'request' WHERE id = 'e1'`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `UPDATE environments SET enrollment_request_hash = 'request' WHERE id = 'e2'`)
	require.Error(t, err, "an enrollment request belongs to at most one environment")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 103))
	assert.False(t, hasTable())
	assert.False(t, hasRequestHashColumn())
}

func TestMigration105_GlobalVariableInjectIntoContainers_BackfillsExistingAndDowngrades(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-global-variable-inject.db")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 104))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO global_variables (id, created_at, key, value) VALUES ('var-existing', CURRENT_TIMESTAMP, 'PUID', '1000')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 105))
	_, err = rawDB.ExecContext(ctx, `INSERT INTO global_variables (id, created_at, key, value) VALUES ('var-new', CURRENT_TIMESTAMP, 'DB_PASSWORD', 'secret')`)
	require.NoError(t, err)

	var existingInjected, newInjected bool
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT inject_into_containers FROM global_variables WHERE id = 'var-existing'`).Scan(&existingInjected))
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT inject_into_containers FROM global_variables WHERE id = 'var-new'`).Scan(&newInjected))
	assert.True(t, existingInjected, "variables that existed before the migration keep being injected")
	assert.False(t, newInjected)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 104))
	var columnCount int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('global_variables') WHERE name = 'inject_into_containers'`).Scan(&columnCount))
	assert.Zero(t, columnCount)
}

func TestMigration106_AddsImageUpdateCreated(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-image-update-created.db")
	createdColumns := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('image_updates') WHERE name IN ('current_created', 'latest_created')`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 106))
	assert.Equal(t, 2, createdColumns())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 105))
	assert.Zero(t, createdColumns())
}

func TestMigration107_AddsUserBackdrops(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-user-backdrops.db")
	schemaObjects := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'user_backdrops') +
			(SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'backdrop_hash')`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 107))
	assert.Equal(t, 2, schemaObjects())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 106))
	assert.Zero(t, schemaObjects())
}

func TestMigration108_AddsBackupOrphanedAtAndKeepsExistingBackups(t *testing.T) {
	ctx := t.Context()
	orphanedColumns := func(rawDB *stdsql.DB) int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM pragma_table_info('volume_backups') WHERE name = 'orphaned_at') +
			(SELECT COUNT(*) FROM pragma_table_info('system_backup_runs') WHERE name = 'orphaned_at')`).Scan(&count))
		return count
	}
	retentionSettings := func(rawDB *stdsql.DB) []string {
		rows, err := rawDB.QueryContext(ctx, `SELECT value FROM settings WHERE key = 'unmanagedBackupRetentionDays'`)
		require.NoError(t, err)
		defer func() { require.NoError(t, rows.Close()) }()
		var values []string
		for rows.Next() {
			var value string
			require.NoError(t, rows.Scan(&value))
			values = append(values, value)
		}
		require.NoError(t, rows.Err())
		return values
	}

	fresh, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-backup-orphaned-fresh.db")
	require.NoError(t, migrateDatabase(ctx, fresh, dbProviderSQLite, MigrationOptions{}, 108))
	assert.Equal(t, 2, orphanedColumns(fresh))
	assert.Empty(t, retentionSettings(fresh), "fresh installs use the setting's default")

	existing, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-backup-orphaned-existing.db")
	require.NoError(t, migrateDatabase(ctx, existing, dbProviderSQLite, MigrationOptions{}, 107))
	_, err := existing.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('instanceId', 'instance-1')`)
	require.NoError(t, err)
	require.NoError(t, migrateDatabase(ctx, existing, dbProviderSQLite, MigrationOptions{}, 108))
	assert.Equal(t, []string{"0"}, retentionSettings(existing), "existing installs keep their backups until an admin opts in")

	require.NoError(t, migrateDatabase(ctx, existing, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 107))
	assert.Zero(t, orphanedColumns(existing))
	assert.Empty(t, retentionSettings(existing))
}

func TestMigration109_AddsGitRepositoryProvider(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-git-repository-provider.db")
	providerColumns := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('git_repositories') WHERE name = 'provider'`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 109))
	assert.Equal(t, 1, providerColumns())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 108))
	assert.Zero(t, providerColumns())
}

func TestMigration110_RenamesEnvironmentsLandingPage(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-landing-page.db")
	landingPage := func(id string) string {
		var page stdsql.NullString
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT json_extract(preferences, '$.defaultLandingPage') FROM users WHERE id = ?`, id).Scan(&page))
		return page.String
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 109))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, roles, preferences) VALUES
		('envs', 'envs', 'unused', '[]', '{"defaultLandingPage":"/environments","theme":"dark"}'),
		('other', 'other', 'unused', '[]', '{"defaultLandingPage":"/containers"}'),
		('none', 'none', 'unused', '[]', NULL)`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 110))
	assert.Equal(t, "/agents", landingPage("envs"))
	assert.Equal(t, "/containers", landingPage("other"))
	assert.Empty(t, landingPage("none"))

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 109))
	assert.Equal(t, "/environments", landingPage("envs"))
	assert.Equal(t, "/containers", landingPage("other"))
}

func TestMigration111_AddsGitOpsComposeOverrideAndEnv(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-gitops-override-env.db")
	syncColumns := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('gitops_syncs') WHERE name IN ('compose_override_path', 'env_content')`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 111))
	assert.Equal(t, 2, syncColumns())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 110))
	assert.Zero(t, syncColumns())
}

func TestMigration112_AddsCustomImages(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-custom-images.db")
	schemaObjects := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'custom_images') +
			(SELECT COUNT(*) FROM settings WHERE key IN ('customLogoHash', 'customLogoFullHash', 'customFaviconHash', 'customPwaIconHash'))`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 112))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES
		('customLogoHash', 'a'), ('customLogoFullHash', 'b'), ('customFaviconHash', 'c'), ('customPwaIconHash', 'd')`)
	require.NoError(t, err)
	assert.Equal(t, 5, schemaObjects())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 111))
	assert.Zero(t, schemaObjects())
}

func TestMigration113_SplitsPasswordPolicyIntoGranularSettings(t *testing.T) {
	ctx := t.Context()
	granularKeys := []string{
		"authPasswordMinLength",
		"authPasswordRequireUppercase",
		"authPasswordRequireLowercase",
		"authPasswordRequireNumber",
		"authPasswordRequireSymbol",
	}
	tests := []struct {
		name   string
		preset string
		down   string
		want   []string
	}{
		{name: "basic", preset: "basic", want: []string{"8", "false", "false", "false", "false"}, down: "basic"},
		{name: "standard", preset: "standard", want: []string{"10", "true", "true", "true", "false"}, down: "standard"},
		{name: "strong", preset: "strong", want: []string{"12", "true", "true", "true", "true"}, down: "strong"},
		{name: "unknown", preset: "bogus", want: []string{"12", "true", "true", "true", "true"}, down: "strong"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-password-policy.db")
			settingValues := func(keys ...string) []string {
				values := make([]string, 0, len(keys))
				for _, key := range keys {
					var value string
					require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(value), '') FROM settings WHERE key = ?`, key).Scan(&value))
					values = append(values, value)
				}
				return values
			}

			require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 112))
			_, err := rawDB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('authPasswordPolicy', ?)`, tt.preset)
			require.NoError(t, err)

			require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 113))
			assert.Equal(t, tt.want, settingValues(granularKeys...))
			assert.Equal(t, []string{""}, settingValues("authPasswordPolicy"))

			require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 112))
			assert.Equal(t, []string{tt.down}, settingValues("authPasswordPolicy"))
			assert.Equal(t, []string{"", "", "", "", ""}, settingValues(granularKeys...))
		})
	}

	t.Run("no stored policy", func(t *testing.T) {
		rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-password-policy-empty.db")
		countRows := func() int {
			var count int
			require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key LIKE 'authPassword%'`).Scan(&count))
			return count
		}

		require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 113))
		assert.Zero(t, countRows())

		require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 112))
		assert.Zero(t, countRows())
	})
}

func TestMigration114_AddsImageUpdateBlocked(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-image-update-blocked.db")
	blockedColumns := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('image_updates') WHERE name IN ('blocked_reason', 'blocked_policy')`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 114))
	assert.Equal(t, 2, blockedColumns())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 113))
	assert.Zero(t, blockedColumns())
}

func TestMigration115_GrantsGitOpsBidirectional(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-gitops-bidirectional.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 114))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('m1', 'Pusher', '["gitops:list","gitops:read","gitops:backup"]'),
		('m2', 'Reader', '["gitops:list","gitops:read"]')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('mk1', 'Pusher key', 'hash-mk1', 'mk1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission) VALUES ('mp1', 'mk1', 'gitops:backup')`)
	require.NoError(t, err)
	granted := func() (string, string, int) {
		var pusher, reader string
		var keyGrants int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'm1'`).Scan(&pusher))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'm2'`).Scan(&reader))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_key_permissions WHERE api_key_id = 'mk1' AND permission = 'gitops:bidirectional'`).Scan(&keyGrants))
		return pusher, reader, keyGrants
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 115))
	pusher, reader, keyGrants := granted()
	assert.JSONEq(t, `["gitops:list","gitops:read","gitops:backup","gitops:bidirectional"]`, pusher)
	assert.JSONEq(t, `["gitops:list","gitops:read"]`, reader)
	assert.Equal(t, 1, keyGrants)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 114))
	pusher, reader, keyGrants = granted()
	assert.JSONEq(t, `["gitops:list","gitops:read","gitops:backup"]`, pusher)
	assert.JSONEq(t, `["gitops:list","gitops:read"]`, reader)
	assert.Zero(t, keyGrants)
}

func TestMigration116_AddsLdapUserColumns(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-ldap-users.db")
	schemaObjects := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM pragma_table_info('users') WHERE name IN ('ldap_id', 'disabled')) +
			(SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_users_ldap_id')`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 116))
	assert.Equal(t, 3, schemaObjects())
	_, err := rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, ldap_id) VALUES ('l1', 'alice', '', 'uuid-1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, ldap_id) VALUES ('l2', 'bob', '', 'uuid-1')`)
	require.Error(t, err)
	var disabled bool
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT disabled FROM users WHERE id = 'l1'`).Scan(&disabled))
	assert.False(t, disabled)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 115))
	assert.Zero(t, schemaObjects())
}

func TestMigration117_GrantsProjectsJobsRun(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-projects-jobs-run.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 116))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('j1', 'Deployer', '["projects:list","projects:read","projects:deploy"]'),
		('j2', 'Reader', '["projects:list","projects:read"]')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO environments (id, name, api_url, status, enabled) VALUES ('je1', 'Remote', 'edge://remote', 'online', TRUE)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('jk1', 'Deploy key', 'hash-jk1', 'jk1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
		('jp1', 'jk1', 'projects:deploy', NULL),
		('jp2', 'jk1', 'projects:deploy', 'je1')`)
	require.NoError(t, err)
	granted := func() (string, string, string) {
		var deployer, reader, scopes string
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'j1'`).Scan(&deployer))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'j2'`).Scan(&reader))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COALESCE(group_concat(scope, ','), '') FROM (
			SELECT COALESCE(environment_id, 'global') AS scope FROM api_key_permissions
			WHERE api_key_id = 'jk1' AND permission = 'projects:jobs:run' ORDER BY scope)`).Scan(&scopes))
		return deployer, reader, scopes
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 117))
	deployer, reader, scopes := granted()
	assert.JSONEq(t, `["projects:list","projects:read","projects:deploy","projects:jobs:run"]`, deployer)
	assert.JSONEq(t, `["projects:list","projects:read"]`, reader)
	assert.Equal(t, "global,je1", scopes)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 116))
	deployer, reader, scopes = granted()
	assert.JSONEq(t, `["projects:list","projects:read","projects:deploy"]`, deployer)
	assert.JSONEq(t, `["projects:list","projects:read"]`, reader)
	assert.Empty(t, scopes)
}

func TestMigration118_HardensPostgresSchema(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-schema-hardening.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 117))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('ak1', 'Key 1', 'hash-1', 'ak1')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 118))
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('ak2', 'Key 2', 'hash-1', 'ak2')`)
	require.Error(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 117))
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('ak2', 'Key 2', 'hash-1', 'ak2')`)
	require.NoError(t, err)
}

func TestMigration119_GrantsProjectsExport(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-projects-export.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 118))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('x1', 'Creator', '["projects:list","projects:read","projects:create"]'),
		('x2', 'Reader', '["projects:list","projects:read"]')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO environments (id, name, api_url, status, enabled) VALUES ('xe1', 'Remote', 'edge://remote', 'online', TRUE)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES ('xk1', 'Create key', 'hash-xk1', 'xk1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
		('xp1', 'xk1', 'projects:create', NULL),
		('xp2', 'xk1', 'projects:create', 'xe1')`)
	require.NoError(t, err)
	granted := func() (string, string, string) {
		var creator, reader, scopes string
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'x1'`).Scan(&creator))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'x2'`).Scan(&reader))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COALESCE(group_concat(scope, ','), '') FROM (
			SELECT COALESCE(environment_id, 'global') AS scope FROM api_key_permissions
			WHERE api_key_id = 'xk1' AND permission = 'projects:export' ORDER BY scope)`).Scan(&scopes))
		return creator, reader, scopes
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 119))
	creator, reader, scopes := granted()
	assert.JSONEq(t, `["projects:list","projects:read","projects:create","projects:export"]`, creator)
	assert.JSONEq(t, `["projects:list","projects:read"]`, reader)
	assert.Equal(t, "global,xe1", scopes)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 118))
	creator, reader, scopes = granted()
	assert.JSONEq(t, `["projects:list","projects:read","projects:create"]`, creator)
	assert.JSONEq(t, `["projects:list","projects:read"]`, reader)
	assert.Empty(t, scopes)
}

func TestMigration120_CreatesProjectBackupsAndGrantsProjectsBackup(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-project-backups.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 119))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('b1', 'Backups', '["projects:list","projects:read","volumes:list","volumes:read","volumes:backup"]'),
		('b2', 'Volumes only', '["volumes:list","volumes:read","volumes:backup"]')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES
		('bk1', 'Backup key', 'hash-bk1', 'bk1'),
		('bk2', 'Mixed key', 'hash-bk2', 'bk2'),
		('bk3', 'Other env key', 'hash-bk3', 'bk3')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
		('bp1', 'bk1', 'volumes:backup', NULL),
		('bp2', 'bk1', 'projects:read', NULL),
		('bp3', 'bk2', 'volumes:backup', '0'),
		('bp4', 'bk2', 'projects:read', NULL),
		('bp5', 'bk3', 'volumes:backup', '0'),
		('bp6', 'bk3', 'projects:read', 'other')`)
	require.NoError(t, err)
	state := func() (int, string, string, int) {
		var objects, keyGrants int
		var backups, volumesOnly string
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'project_backups') +
			(SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_project_backups_project_id')`).Scan(&objects))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'b1'`).Scan(&backups))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'b2'`).Scan(&volumesOnly))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_key_permissions WHERE api_key_id = 'bk1' AND permission = 'projects:backup'`).Scan(&keyGrants))
		return objects, backups, volumesOnly, keyGrants
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 120))
	objects, backups, volumesOnly, keyGrants := state()
	assert.Equal(t, 2, objects)
	assert.JSONEq(t, `["projects:list","projects:read","volumes:list","volumes:read","volumes:backup","projects:backup","projects:restore"]`, backups)
	assert.JSONEq(t, `["volumes:list","volumes:read","volumes:backup"]`, volumesOnly)
	assert.Equal(t, 1, keyGrants)
	var mixedScope string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT environment_id FROM api_key_permissions WHERE api_key_id = 'bk2' AND permission = 'projects:backup'`).Scan(&mixedScope))
	assert.Equal(t, "0", mixedScope)
	var otherGrants int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_key_permissions WHERE api_key_id = 'bk3' AND permission = 'projects:backup'`).Scan(&otherGrants))
	assert.Zero(t, otherGrants)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO project_backups (id, project_id, project_name, created_at) VALUES ('pb1', 'p1', 'web', CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	var status, volumes string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT status, volumes FROM project_backups WHERE id = 'pb1'`).Scan(&status, &volumes))
	assert.Equal(t, "running", status)
	assert.Equal(t, "[]", volumes)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 119))
	objects, backups, volumesOnly, keyGrants = state()
	assert.Zero(t, objects)
	assert.JSONEq(t, `["projects:list","projects:read","volumes:list","volumes:read","volumes:backup"]`, backups)
	assert.JSONEq(t, `["volumes:list","volumes:read","volumes:backup"]`, volumesOnly)
	assert.Zero(t, keyGrants)
}

func TestMigration120_GrantsProjectsRestore(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-project-restore.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 119))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('r1', 'Backups', '["projects:list","projects:read","volumes:list","volumes:read","volumes:backup"]'),
		('r2', 'Volumes only', '["volumes:list","volumes:read","volumes:backup"]')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES
		('k1', 'Global key', 'hash-k1', 'k1'),
		('k2', 'Mixed key', 'hash-k2', 'k2'),
		('k3', 'Other env key', 'hash-k3', 'k3')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
		('p1', 'k1', 'volumes:backup', NULL),
		('p2', 'k1', 'projects:read', NULL),
		('p3', 'k2', 'volumes:backup', '0'),
		('p4', 'k2', 'projects:read', NULL),
		('p5', 'k3', 'volumes:backup', '0'),
		('p6', 'k3', 'projects:read', 'other')`)
	require.NoError(t, err)
	role := func(id string) string {
		var permissions string
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = ?`, id).Scan(&permissions))
		return permissions
	}
	keyGrants := func() map[string]string {
		rows, queryErr := rawDB.QueryContext(ctx, `SELECT api_key_id, COALESCE(environment_id, '*') FROM api_key_permissions WHERE permission = 'projects:restore'`)
		require.NoError(t, queryErr)
		defer func() { require.NoError(t, rows.Close()) }()
		grants := map[string]string{}
		for rows.Next() {
			var keyID, environmentID string
			require.NoError(t, rows.Scan(&keyID, &environmentID))
			grants[keyID] = environmentID
		}
		require.NoError(t, rows.Err())
		return grants
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 120))
	assert.JSONEq(t, `["projects:list","projects:read","volumes:list","volumes:read","volumes:backup","projects:backup","projects:restore"]`, role("r1"))
	assert.JSONEq(t, `["volumes:list","volumes:read","volumes:backup"]`, role("r2"))
	assert.Equal(t, map[string]string{"k1": "*", "k2": "0"}, keyGrants())

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 119))
	assert.JSONEq(t, `["projects:list","projects:read","volumes:list","volumes:read","volumes:backup"]`, role("r1"))
	assert.JSONEq(t, `["volumes:list","volumes:read","volumes:backup"]`, role("r2"))
	assert.Empty(t, keyGrants())
}

func TestMigration122_MovesVolumePoliciesIntoBackupPolicies(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-backup-policies.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 120))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO project_backups (id, project_id, project_name, created_at) VALUES ('pb1', 'p1', 'web', CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO volume_backup_policies
		(id, volume_name, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled, s3_destination_id)
		VALUES ('vp1', 'data', 1, '0 3 * * *', 4, 1, 0, 1, 's3-1'), ('vp2', 'cache', 0, '0 2 * * *', 7, 0, 1, 0, NULL)`)
	require.NoError(t, err)
	tables := func() map[string]bool {
		rows, queryErr := rawDB.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('backup_policies', 'volume_backup_policies')`)
		require.NoError(t, queryErr)
		defer func() { require.NoError(t, rows.Close()) }()
		found := map[string]bool{}
		for rows.Next() {
			var name string
			require.NoError(t, rows.Scan(&name))
			found[name] = true
		}
		require.NoError(t, rows.Err())
		return found
	}
	projectColumns := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('project_backups') WHERE name IN ('policy_id', 'orphaned_at')`).Scan(&count))
		return count
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 122))
	assert.Equal(t, map[string]bool{"backup_policies": true}, tables())
	assert.Equal(t, 2, projectColumns())
	var policyID string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT policy_id FROM project_backups WHERE id = 'pb1'`).Scan(&policyID))
	assert.Empty(t, policyID, "existing backups are manual")
	var kind, subject, schedule, destination, options string
	var enabled, stopContainers, localEnabled, s3Enabled bool
	var retention int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT subject_kind, subject_id, enabled, schedule, retention_count, stop_containers,
		local_enabled, s3_enabled, s3_destination_id, options FROM backup_policies WHERE id = 'vp1'`).
		Scan(&kind, &subject, &enabled, &schedule, &retention, &stopContainers, &localEnabled, &s3Enabled, &destination, &options))
	assert.Equal(t, []any{"volume", "data", true, "0 3 * * *", 4, true, false, true, "s3-1", "{}"},
		[]any{kind, subject, enabled, schedule, retention, stopContainers, localEnabled, s3Enabled, destination, options})
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT s3_destination_id FROM backup_policies WHERE id = 'vp2'`).Scan(&destination))
	assert.Empty(t, destination)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO backup_policies (id, subject_kind, subject_id, schedule) VALUES ('pp1', 'project', 'p1', '0 2 * * *')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 120))
	assert.Equal(t, map[string]bool{"volume_backup_policies": true}, tables())
	assert.Zero(t, projectColumns())
	var volumes []string
	rows, err := rawDB.QueryContext(ctx, `SELECT id || ':' || volume_name || ':' || retention_count FROM volume_backup_policies ORDER BY id`)
	require.NoError(t, err)
	for rows.Next() {
		var row string
		require.NoError(t, rows.Scan(&row))
		volumes = append(volumes, row)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	assert.Equal(t, []string{"vp1:data:4", "vp2:cache:7"}, volumes)
	var backups int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_backups`).Scan(&backups))
	assert.Equal(t, 1, backups)
}

func TestMigration123_MovesSystemAndGlobalVolumeSchedulesIntoBackupPolicies(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-all-backup-policies.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 122))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO system_backup_policies
		(id, enabled, schedule, retention_count, local_enabled, s3_enabled, s3_destination_id)
		VALUES ('sp1', 1, '0 3 * * *', 5, 0, 1, 's3-1'), ('sp2', 0, '0 4 * * *', 7, 1, 0, NULL)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO settings (key, value, isInternal) VALUES ('systemVolumeBackupConfig',
		'{"policies":[{"id":"g1","enabled":true,"schedule":"0 2 * * *","retentionCount":3,"stopContainers":true,"localEnabled":true,
		"s3Enabled":false,"selectionMode":"allowlist","volumeNames":["data","logs"],"ignoreAnonymous":true},
		{"id":"g2","enabled":false,"schedule":"0 1 * * *","retentionCount":7,"stopContainers":false,"localEnabled":false,
		"s3Enabled":true,"s3DestinationId":"s3-2","selectionMode":"all","volumeNames":null,"ignoreAnonymous":false}]}', true)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO backup_policies (id, subject_kind, subject_id, schedule) VALUES ('vp1', 'volume', 'data', '0 2 * * *')`)
	require.NoError(t, err)
	type row struct {
		Kind, Subject, Schedule, Destination, Options string
		Retention                                     int
		Enabled, Stop, Local, S3                      bool
	}
	policy := func(id string) row {
		var r row
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT subject_kind, subject_id, schedule, s3_destination_id, enabled, stop_containers,
			local_enabled, s3_enabled, retention_count, options FROM backup_policies WHERE id = ?`, id).
			Scan(&r.Kind, &r.Subject, &r.Schedule, &r.Destination, &r.Enabled, &r.Stop, &r.Local, &r.S3, &r.Retention, &r.Options))
		return r
	}
	count := func(query string) int {
		var n int
		require.NoError(t, rawDB.QueryRowContext(ctx, query).Scan(&n))
		return n
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 123))
	assert.Zero(t, count(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'system_backup_policies'`))
	assert.Zero(t, count(`SELECT COUNT(*) FROM settings WHERE key = 'systemVolumeBackupConfig'`))
	sp1 := policy("sp1")
	assert.Equal(t, row{
		Kind:        "system",
		Schedule:    "0 3 * * *",
		Destination: "s3-1",
		Enabled:     true,
		S3:          true,
		Retention:   5,
		Options:     "{}",
	}, sp1)
	assert.Empty(t, policy("sp2").Destination)
	g1 := policy("g1")
	assert.JSONEq(t, `{"selectionMode":"allowlist","volumeNames":["data","logs"],"ignoreAnonymous":true}`, g1.Options)
	assert.Equal(t, row{
		Kind:      "volume",
		Schedule:  "0 2 * * *",
		Enabled:   true,
		Stop:      true,
		Local:     true,
		Retention: 3,
		Options:   g1.Options,
	}, g1)
	g2 := policy("g2")
	assert.JSONEq(t, `{"selectionMode":"all","volumeNames":null,"ignoreAnonymous":false}`, g2.Options)
	assert.Equal(t, "s3-2", g2.Destination)
	assert.Equal(t, 1, count(`SELECT COUNT(*) FROM backup_policies WHERE id = 'vp1' AND subject_id = 'data'`))
	var order string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT group_concat(id, ',') FROM (SELECT id FROM backup_policies
		WHERE subject_kind = 'volume' AND subject_id = '' ORDER BY created_at)`).Scan(&order))
	assert.Equal(t, "g1,g2", order, "global volume policies keep their saved order")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 122))
	var systemRows []string
	rows, err := rawDB.QueryContext(ctx, `SELECT id || ':' || enabled || ':' || retention_count || ':' || COALESCE(s3_destination_id, '-')
		FROM system_backup_policies ORDER BY id`)
	require.NoError(t, err)
	for rows.Next() {
		var value string
		require.NoError(t, rows.Scan(&value))
		systemRows = append(systemRows, value)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	assert.Equal(t, []string{"sp1:1:5:s3-1", "sp2:0:7:-"}, systemRows)
	var config string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'systemVolumeBackupConfig' AND isInternal`).Scan(&config))
	assert.JSONEq(t, `{"policies":[
		{"id":"g1","enabled":true,"schedule":"0 2 * * *","retentionCount":3,"stopContainers":true,"localEnabled":true,"s3Enabled":false,
		"s3DestinationId":"","selectionMode":"allowlist","volumeNames":["data","logs"],"ignoreAnonymous":true},
		{"id":"g2","enabled":false,"schedule":"0 1 * * *","retentionCount":7,"stopContainers":false,"localEnabled":false,"s3Enabled":true,
		"s3DestinationId":"s3-2","selectionMode":"all","volumeNames":null,"ignoreAnonymous":false}]}`, config)
	assert.Equal(t, 1, count(`SELECT COUNT(*) FROM backup_policies`), "only the per-volume policy stays")
}

func TestMigrateDatabase_BlocksFutureGooseVersionWithoutFlag(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-future.db")
	highestVersionVersions := sqliteMigrationVersions(t)
	highestVersion := highestVersionVersions[len(highestVersionVersions)-1]
	_, err := rawDB.ExecContext(ctx, `CREATE TABLE goose_db_version (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		version_id INTEGER NOT NULL,
		is_applied INTEGER NOT NULL,
		tstamp TIMESTAMP DEFAULT (datetime('now'))
	)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, true), (?, true)`, highestVersion+1)
	require.NoError(t, err)

	err = migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, latestMigrationVersion)
	require.Error(t, err)
	require.ErrorContains(t, err, "newer than this Arcane binary supports")
	assert.Equal(t, highestVersion+1, readGooseSQLiteVersion(t, dsn))
}

func TestMigrateDatabase_BlocksDowngradeWhenEmbeddedMigrationMissing(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-missing-down.db")
	highestVersionVersions := sqliteMigrationVersions(t)
	highestVersion := highestVersionVersions[len(highestVersionVersions)-1]
	_, err := rawDB.ExecContext(ctx, `CREATE TABLE goose_db_version (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		version_id INTEGER NOT NULL,
		is_applied INTEGER NOT NULL,
		tstamp TIMESTAMP DEFAULT (datetime('now'))
	)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, true), (?, true)`, highestVersion+1)
	require.NoError(t, err)

	err = migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, latestMigrationVersion)
	require.Error(t, err)
	require.ErrorContains(t, err, "ARCANE_ALLOW_DOWNGRADE=true is not sufficient")
	require.ErrorContains(t, err, "restore the database from a backup")
	require.ErrorContains(t, err, strconv.FormatInt(highestVersion+1, 10))
	assert.Equal(t, highestVersion+1, readGooseSQLiteVersion(t, dsn))
}

func downgradeTargetVersion(t *testing.T) int64 {
	t.Helper()

	allVersions := sqliteMigrationVersions(t)

	return allVersions[len(allVersions)-2]
}

func newSQLiteSQLDB(t *testing.T, dirPath, fileName string) (*stdsql.DB, string) {
	t.Helper()
	require.NoError(t, sqlite.RegisterFunctions())

	dsn := "file:" + filepath.Join(dirPath, fileName)
	db, err := stdsql.Open("sqlite", dsn)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
	})

	return db, dsn
}

func TestInitialize_RecordsGooseVersionOnFreshSQLite(t *testing.T) {
	ctx := t.Context()
	dsn := "file:" + filepath.Join(t.TempDir(), "arcane-goose-fresh.db")

	db, err := Initialize(ctx, dsn, MigrationOptions{})
	require.NoError(t, err)
	require.NotNil(t, db)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
	})

	highestVersions := sqliteMigrationVersions(t)
	highest := highestVersions[len(highestVersions)-1]
	assert.Equal(t, highest, readGooseSQLiteVersion(t, dsn))

	for _, phase := range []string{"fresh", "reopened"} {
		t.Run(phase+" pool enforces foreign keys", func(t *testing.T) {
			sqlDB, poolErr := db.DB.DB()
			require.NoError(t, poolErr)
			connections := make([]*stdsql.Conn, 0, sqliteWriteConns)
			for range sqliteWriteConns {
				conn, connErr := sqlDB.Conn(ctx)
				require.NoError(t, connErr)
				connections = append(connections, conn)
				t.Cleanup(func() { require.NoError(t, conn.Close()) })
			}
			for _, conn := range connections {
				var enabled int
				require.NoError(t, conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&enabled))
				require.Equal(t, 1, enabled)
				_, insertErr := conn.ExecContext(ctx, `INSERT INTO user_role_assignments (id, user_id, role_id)
					VALUES ('invalid', 'missing-user', 'missing-role')`)
				require.ErrorContains(t, insertErr, "FOREIGN KEY constraint failed")
			}
		})
		require.NoError(t, db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var queryOnly int
			require.NoError(t, tx.Raw("PRAGMA query_only").Scan(&queryOnly).Error)
			require.Equal(t, 1, queryOnly, "read-only transactions must use the deferred reader pool")
			return nil
		}, &stdsql.TxOptions{Isolation: stdsql.LevelRepeatableRead, ReadOnly: true}))
		if phase == "fresh" {
			require.NoError(t, db.Close())
			db, err = Initialize(ctx, dsn+"?_pragma=foreign_keys(0)", MigrationOptions{})
			require.NoError(t, err)
		}
	}

	for parent, deletedTables := range map[string][]string{
		"users":        {"users", "user_role_assignments", "api_keys", "api_key_permissions"},
		"api_keys":     {"api_keys", "api_key_permissions"},
		"environments": {"environments", "user_role_assignments", "api_keys", "api_key_permissions", "oidc_role_mappings"},
		"roles":        {"roles", "user_role_assignments", "oidc_role_mappings"},
	} {
		t.Run(parent+" deletion cascades", func(t *testing.T) {
			cascadeDB, cascadeErr := Initialize(ctx, "file:"+filepath.Join(t.TempDir(), "cascade.db"), MigrationOptions{})
			require.NoError(t, cascadeErr)
			t.Cleanup(func() { require.NoError(t, cascadeDB.Close()) })
			require.NoError(t, cascadeDB.Exec(`
				INSERT INTO users (id, username, password_hash, roles) VALUES
					('target', 'target', 'unused', '[]'), ('other', 'other', 'unused', '[]');
				INSERT INTO roles (id, name) VALUES ('target', 'Target'), ('other', 'Other');
				INSERT INTO environments (id, name, api_url) VALUES
					('target', 'Target', 'http://target'), ('other', 'Other', 'http://other');
				INSERT INTO api_keys (id, name, key_hash, key_prefix, user_id, environment_id) VALUES
					('target', 'Target', 'hash-target', 'arc_target', 'target', 'target'),
					('other', 'Other', 'hash-other', 'arc_other', 'other', 'other'),
					('system', 'System', 'hash-system', 'arc_system', NULL, NULL);
				UPDATE environments SET api_key_id = 'target' WHERE id = 'target';
				INSERT INTO user_role_assignments (id, user_id, role_id, environment_id) VALUES
					('target', 'target', 'target', 'target'), ('other', 'other', 'other', 'other');
				INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id) VALUES
					('target', 'target', 'containers:read', 'target'),
					('other', 'other', 'containers:read', 'other'),
					('system', 'system', 'containers:read', NULL);
				INSERT INTO oidc_role_mappings (id, claim_value, role_id, environment_id) VALUES
					('target', 'target', 'target', 'target'), ('other', 'other', 'other', 'other');
			`).Error)
			require.NoError(t, cascadeDB.Table(parent).Where("id = ?", "target").Delete(nil).Error)
			for _, table := range []string{
				"users", "api_keys", "environments", "roles",
				"user_role_assignments", "api_key_permissions", "oidc_role_mappings",
			} {
				var count int64
				require.NoError(t, cascadeDB.Table(table).Where("id = ?", "other").Count(&count).Error)
				require.EqualValues(t, 1, count, table)
			}
			for _, table := range deletedTables {
				var count int64
				require.NoError(t, cascadeDB.Table(table).Where("id = ?", "target").Count(&count).Error)
				require.Zero(t, count, table)
			}
			for _, table := range []string{"api_keys", "api_key_permissions"} {
				var count int64
				require.NoError(t, cascadeDB.Table(table).Where("id = ?", "system").Count(&count).Error)
				require.EqualValues(t, 1, count, table)
			}
			var violations int
			require.NoError(t, cascadeDB.Raw(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations).Error)
			require.Zero(t, violations)
		})
	}
}

func TestInitialize_CreatesQueryPerformanceIndexes(t *testing.T) {
	ctx := t.Context()
	dsn := "file:" + filepath.Join(t.TempDir(), "arcane-indexes.db")

	db, err := Initialize(ctx, dsn, MigrationOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
	})

	indexes := []string{
		"idx_environments_access_token_not_null",
		"idx_environments_enabled_true",
		"idx_api_keys_expires_at_not_null",
		"idx_api_keys_user_managed_by_created_at",
		"idx_git_repositories_enabled_url",
		"idx_git_repositories_auth_type",
		"idx_gitops_syncs_environment_auto_sync",
		"idx_gitops_syncs_auto_sync_true",
		"idx_gitops_syncs_environment_last_sync_status",
		"idx_gitops_syncs_environment_repository_id",
		"idx_gitops_syncs_environment_project_id",
		"idx_projects_path_unique",
		"idx_projects_dir_name_not_null",
		"idx_compose_templates_lookup_name",
		"idx_compose_templates_lookup_description",
		"idx_volume_backups_volume_name_created_at",
		"idx_image_builds_environment_created_at",
		"idx_image_builds_environment_status",
		"idx_events_environment_timestamp",
		"idx_events_environment_severity",
		"idx_events_environment_type_timestamp",
		"idx_image_updates_repository_tag",
		"idx_vulnerability_scans_status_total_count",
		"idx_vulnerability_ignores_env_created_at",
		"idx_vulnerability_ignores_env_vulnerability_id",
	}

	for _, indexName := range indexes {
		assertSQLiteIndexExists(t, db, indexName)
	}

	removedIndexes := []string{
		"idx_api_keys_user_id",
		"idx_events_environment_id",
		"idx_image_update_repository",
		"idx_image_update_tag",
		"idx_volume_backups_volume_name",
		"idx_vulnerability_ignores_env",
		"idx_vulnerability_ignores_vuln",
		"idx_vulnerability_scans_status",
	}

	for _, indexName := range removedIndexes {
		assertSQLiteIndexMissing(t, db, indexName)
	}
}

func assertSQLiteIndexExists(t *testing.T, db *DB, indexName string) {
	t.Helper()

	var result struct {
		Name string
	}

	err := db.Raw(
		"SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?",
		indexName,
	).Scan(&result).Error
	require.NoError(t, err)
	assert.Equal(t, indexName, result.Name)
}

func assertSQLiteIndexMissing(t *testing.T, db *DB, indexName string) {
	t.Helper()

	var count int64

	err := db.Raw(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?",
		indexName,
	).Scan(&count).Error
	require.NoError(t, err)
	assert.Zero(t, count, "expected index %s to be removed", indexName)
}

func readGooseSQLiteVersion(t *testing.T, dsn string) int64 {
	t.Helper()

	rawDB, err := stdsql.Open("sqlite", dsn)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, rawDB.Close())
	}()

	var version int64
	err = rawDB.QueryRow(`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = 1`).Scan(&version)
	require.NoError(t, err)
	return version
}

func TestSQLiteMigrations_DownUpRoundTrip(t *testing.T) {
	ctx := t.Context()
	rawDB, dsn := newSQLiteSQLDB(t, t.TempDir(), "arcane-roundtrip.db")
	rawDB.SetMaxOpenConns(1)
	versions := sqliteMigrationVersions(t)
	targets := append([]int64{}, versions...)
	for i := len(versions) - 2; i >= 0; i-- {
		targets = append(targets, versions[i])
	}
	targets = append(targets, versions...)
	for step, target := range targets {
		passed := t.Run(fmt.Sprintf("schema step %d version %d", step, target), func(t *testing.T) {
			_, pragmaErr := rawDB.ExecContext(ctx, `PRAGMA foreign_keys=ON; PRAGMA legacy_alter_table=OFF;`)
			require.NoError(t, pragmaErr)
			require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, target))
			var missing int
			require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema AS s
				JOIN pragma_foreign_key_list(s.name) AS fk WHERE s.type = 'table'
				AND NOT EXISTS (SELECT 1 FROM sqlite_schema AS parent WHERE parent.type = 'table' AND parent.name = fk."table")`).Scan(&missing))
			require.Zero(t, missing, "foreign keys must reference existing tables")
			require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&missing))
			require.Zero(t, missing)
		})
		require.True(t, passed)
	}
	assert.Equal(t, versions[len(versions)-1], readGooseSQLiteVersion(t, dsn))
}

func TestSQLiteDSN(t *testing.T) {
	for name, foreignKeys := range map[string]string{
		"missing":          "",
		"short alias":      "&_fk=0",
		"long alias":       "&_foreign_keys=off",
		"function syntax":  "&_pragma=foreign_keys(0)",
		"equals syntax":    "&_pragma=foreign_keys%3DOFF",
		"case and spaces":  "&_pragma=%20FoReIgN_KeYs%20%3D%200",
		"qualified pragma": "&_pragma=main.foreign_keys(0)",
		"quoted pragma":    "&_pragma=%22foreign_keys%22%3D0",
		"duplicates":       "&_pragma=foreign_keys(1)&_pragma=foreign_keys(1)",
		"conflicting":      "&_fk=0&_foreign_keys=1&_pragma=foreign_keys%3D1&_pragma=foreign_keys(0)",
	} {
		t.Run(name, func(t *testing.T) {
			original := "file:arcane.db?_pragma=synchronous(NORMAL)&_busy_timeout=2500&_txlock=immediate&cache=shared" + foreignKeys
			dsn, err := ParseSQLiteConnectionString(original)
			require.NoError(t, err)
			parsed, err := url.Parse(dsn)
			require.NoError(t, err)
			require.Equal(t, "immediate", parsed.Query().Get("_txlock"))
			require.Equal(t, "shared", parsed.Query().Get("cache"))
			require.ElementsMatch(t, []string{"foreign_keys(1)", "synchronous(NORMAL)", "busy_timeout(2500)", "journal_mode(WAL)", "cache_size(-2000)", "temp_store(MEMORY)"}, parsed.Query()["_pragma"])
			require.Empty(t, parsed.Query().Get("_fk"))
			require.Empty(t, parsed.Query().Get("_foreign_keys"))
			require.Empty(t, parsed.Query().Get("_busy_timeout"))
		})
	}
}

func TestSQLiteDSN_ConcurrencyDefaults(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		txlock  string
		pragmas []string
	}{
		{
			name:    "defaults added",
			input:   "file:arcane.db",
			pragmas: []string{"foreign_keys(1)", "busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)", "cache_size(-2000)", "temp_store(MEMORY)"},
			txlock:  "immediate",
		},
		{
			name:    "explicit values kept",
			input:   "file:arcane.db?_journal_mode=DELETE&_timeout=500&_txlock=deferred",
			pragmas: []string{"foreign_keys(1)", "busy_timeout(500)", "journal_mode(DELETE)", "synchronous(NORMAL)", "cache_size(-2000)", "temp_store(MEMORY)"},
			txlock:  "deferred",
		},
		{
			name:    "explicit pragmas kept",
			input:   "file:arcane.db?_pragma=journal_mode(TRUNCATE)&_pragma=busy_timeout(2000)",
			pragmas: []string{"foreign_keys(1)", "busy_timeout(2000)", "journal_mode(TRUNCATE)", "synchronous(NORMAL)", "cache_size(-2000)", "temp_store(MEMORY)"},
			txlock:  "immediate",
		},
		{
			name:    "read-only skips WAL and txlock",
			input:   "file:arcane.db?mode=ro",
			pragmas: []string{"foreign_keys(1)", "busy_timeout(10000)"},
		},
		{
			name:    "memory path skips WAL and txlock",
			input:   "file::memory:?cache=shared",
			pragmas: []string{"foreign_keys(1)", "busy_timeout(10000)"},
		},
		{
			name:    "memory mode skips WAL and txlock",
			input:   "file:arcane?mode=memory&cache=shared",
			pragmas: []string{"foreign_keys(1)", "busy_timeout(10000)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsn, err := ParseSQLiteConnectionString(tt.input)
			require.NoError(t, err)
			parsed, err := url.Parse(dsn)
			require.NoError(t, err)
			require.ElementsMatch(t, tt.pragmas, parsed.Query()["_pragma"])
			require.Equal(t, tt.txlock, parsed.Query().Get("_txlock"))
		})
	}
}

func TestConfigureSQLiteConnectionPool_AgentMode(t *testing.T) {
	tempDir := t.TempDir()
	dsn := "file:" + filepath.Join(tempDir, "agent-test.db") + "?_journal_mode=WAL"

	dbAgent, err := Initialize(t.Context(), dsn, MigrationOptions{AgentMode: true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbAgent.Close()) })
	assert.NotNil(t, dbAgent.reader)
	sqlDBAgent, err := dbAgent.DB.DB()
	require.NoError(t, err)
	assert.Equal(t, 1, sqlDBAgent.Stats().MaxOpenConnections)

	dbNormal, err := Initialize(t.Context(), dsn, MigrationOptions{AgentMode: false})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbNormal.Close()) })
	assert.NotNil(t, dbNormal.reader)
	sqlDBNormal, err := dbNormal.DB.DB()
	require.NoError(t, err)
	assert.Equal(t, sqliteWriteConns, sqlDBNormal.Stats().MaxOpenConnections)
}

func TestMigration00124_UserGroupsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-groups-migration.db")
	rawDB.SetMaxOpenConns(1)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 123))
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 124))
	_, err := rawDB.ExecContext(ctx, `PRAGMA foreign_keys=ON;`)
	require.NoError(t, err)

	for _, table := range []string{"groups", "group_members", "group_role_assignments"} {
		var name string
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name))
		assert.Equal(t, table, name)
	}

	_, err = rawDB.ExecContext(ctx, `INSERT INTO groups (id, name, description) VALUES ('grp-1', 'Platform', 'Platform team')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash) VALUES ('usr-1', 'alice', 'hash')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions, built_in) VALUES ('role-1', 'Custom', '[]', 0)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO group_members (id, group_id, user_id, source) VALUES ('gm-1', 'grp-1', 'usr-1', 'manual')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO group_role_assignments (id, group_id, role_id, source) VALUES ('gra-1', 'grp-1', 'role-1', 'manual')`)
	require.NoError(t, err)

	// Deleting a group cascades to its members and role assignments.
	_, err = rawDB.ExecContext(ctx, `DELETE FROM groups WHERE id = 'grp-1'`)
	require.NoError(t, err)
	for _, table := range []string{"group_members", "group_role_assignments"} {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count))
		assert.Zero(t, count, table)
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 123))
	for _, table := range []string{"groups", "group_members", "group_role_assignments"} {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count))
		assert.Zero(t, count, table)
	}
}

func TestMigration00125_ResourceRoleAssignmentsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-resource-rbac-migration.db")
	rawDB.SetMaxOpenConns(1)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 124))
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 125))
	_, err := rawDB.ExecContext(ctx, `PRAGMA foreign_keys=ON;`)
	require.NoError(t, err)

	_, err = rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash) VALUES ('usr-1', 'alice', 'hash')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO groups (id, name) VALUES ('grp-1', 'Team A')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions, built_in) VALUES ('role-1', 'Viewer', '[]', 0)`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO environments (id, name, api_url, status, enabled) VALUES ('env-1', 'Local', 'http://localhost', 'online', 1)`)
	require.NoError(t, err)

	// Two distinct resource-scoped assignments for the same user/role/env must be allowed.
	_, err = rawDB.ExecContext(ctx, `INSERT INTO user_role_assignments
		(id, user_id, role_id, environment_id, resource_type, resource_id, source)
		VALUES ('ura-1', 'usr-1', 'role-1', 'env-1', 'project', 'proj-a', 'manual')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO user_role_assignments
		(id, user_id, role_id, environment_id, resource_type, resource_id, source)
		VALUES ('ura-2', 'usr-1', 'role-1', 'env-1', 'project', 'proj-b', 'manual')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO group_role_assignments
		(id, group_id, role_id, environment_id, resource_type, resource_id, source)
		VALUES ('gra-1', 'grp-1', 'role-1', 'env-1', 'project', 'proj-a', 'manual')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 124))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_role_assignments`).Scan(&count))
	assert.Zero(t, count)
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_role_assignments`).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00126_GroupIdpMappingsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-group-idp-migration.db")
	rawDB.SetMaxOpenConns(1)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 125))
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 126))
	_, err := rawDB.ExecContext(ctx, `PRAGMA foreign_keys=ON;`)
	require.NoError(t, err)

	_, err = rawDB.ExecContext(ctx, `INSERT INTO groups (id, name) VALUES ('grp-1', 'Platform')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO group_idp_mappings (id, claim_value, group_id, source) VALUES ('gim-1', 'platform-eng', 'grp-1', 'manual')`)
	require.NoError(t, err)

	_, err = rawDB.ExecContext(ctx, `DELETE FROM groups WHERE id = 'grp-1'`)
	require.NoError(t, err)
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_idp_mappings`).Scan(&count))
	assert.Zero(t, count)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 125))
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'group_idp_mappings'`).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00127_ImagePatchesPatchedRefIndexUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-image-patches-index-migration.db")
	rawDB.SetMaxOpenConns(1)
	const countIndex = `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_image_patches_env_patched_ref'`

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 127))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countIndex).Scan(&count))
	assert.Equal(t, 1, count)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 126))
	require.NoError(t, rawDB.QueryRowContext(ctx, countIndex).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00128_SeedOperationTimeoutsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-operation-timeouts-migration.db")
	rawDB.SetMaxOpenConns(1)
	const seeded = `SELECT COUNT(*) FROM settings WHERE key LIKE '%OperationTimeout' AND key <> 'gitOperationTimeout' AND value = '120'`

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 127))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('dockerApiTimeout', '120')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 128))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, seeded).Scan(&count))
	assert.Equal(t, 6, count)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 127))
	require.NoError(t, rawDB.QueryRowContext(ctx, seeded).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00129_GitOpsRedeployPolicyUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-gitops-redeploy-policy.db")
	rawDB.SetMaxOpenConns(1)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 128))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO git_repositories (id, name, url, auth_type) VALUES ('r1', 'repo', 'https://example.com/repo.git', 'none')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO gitops_syncs (id, name, environment_id, repository_id, branch, compose_path, project_name, redeploy_after_sync) VALUES
		('s1', 'default-sync', '0', 'r1', 'main', 'compose.yaml', 'app1', 0),
		('s2', 'always-sync', '0', 'r1', 'main', 'compose.yaml', 'app2', 1)`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 129))
	var policy1, policy2 string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT redeploy_policy FROM gitops_syncs WHERE id = 's1'`).Scan(&policy1))
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT redeploy_policy FROM gitops_syncs WHERE id = 's2'`).Scan(&policy2))
	assert.Equal(t, "running", policy1)
	assert.Equal(t, "always", policy2)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 128))
	var hasCol int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('gitops_syncs') WHERE name = 'redeploy_policy'`).Scan(&hasCol))
	assert.Zero(t, hasCol)
}

func TestMigration00130_BackupRepositoryStatsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-backup-repository-stats.db")
	rawDB.SetMaxOpenConns(1)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 130))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO backup_repository_stats (id, snapshot_count, stored_bytes, raw_bytes, logical_bytes) VALUES ('volumes:local', 3, 10, 25, 90)`)
	require.NoError(t, err)
	var stored, raw int64
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT stored_bytes, raw_bytes FROM backup_repository_stats WHERE id = 'volumes:local'`).Scan(&stored, &raw))
	assert.Equal(t, int64(10), stored)
	assert.Equal(t, int64(25), raw)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 129))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'backup_repository_stats'`).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00133_PairedSwarmManagerUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-paired-manager.db")
	rawDB.SetMaxOpenConns(1)
	const column = `SELECT COUNT(*) FROM pragma_table_info('environments') WHERE name = 'paired_swarm_manager_id'`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 133))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 132))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00132_SwarmAgentManagerUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-swarm-agent.db")
	rawDB.SetMaxOpenConns(1)
	const column = `SELECT COUNT(*) FROM pragma_table_info('environments') WHERE name = 'swarm_manager_node_id'`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 132))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 131))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00131_MetricSamplesUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-metric-samples-migration.db")
	rawDB.SetMaxOpenConns(1)
	const countTables = `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('host_metric_samples', 'container_metric_samples')`

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 131))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countTables).Scan(&count))
	assert.Equal(t, 2, count)
	const insertHost = `INSERT INTO host_metric_samples (id, sampled_at) VALUES (?, 1700000000)`
	const insertContainer = `INSERT INTO container_metric_samples (id, container_id, sampled_at, project_id, cpu_percent) VALUES (?, ?, 1700000000, 'app', 12.5)`
	_, err := rawDB.ExecContext(ctx, insertHost, "h1")
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, insertHost, "h2")
	require.ErrorContains(t, err, "UNIQUE constraint failed")
	_, err = rawDB.ExecContext(ctx, insertContainer, "s1", "c1")
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, insertContainer, "s2", "c1")
	require.ErrorContains(t, err, "UNIQUE constraint failed")
	_, err = rawDB.ExecContext(ctx, insertContainer, "s3", "c2")
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 130))
	require.NoError(t, rawDB.QueryRowContext(ctx, countTables).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00137_ProjectRevisionsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-revisions.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 137))
	var columns string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT group_concat(name, ',' ORDER BY seqno) FROM pragma_index_info('idx_project_revisions_project_created')`).Scan(&columns))
	require.Equal(t, "project_id,created_at,id", columns)
	_, err := rawDB.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO projects (id, name, path, status) VALUES ('p', 'demo', '/demo', 'stopped')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO project_revisions (id, project_id, content, content_hash, created_by, source) VALUES ('r', 'p', 'services: {}', 'hash', 'admin', 'editor')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `DELETE FROM projects WHERE id = 'p'`)
	require.NoError(t, err)
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_revisions`).Scan(&count))
	assert.Zero(t, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 136))
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'project_revisions'`).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00136_PatchedImageIDUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-patch.db")
	rawDB.SetMaxOpenConns(1)
	const column = `SELECT COUNT(*) FROM pragma_table_info('image_patches') WHERE name = 'patched_image_id'`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 136))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 135))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration135_AddsProvidersAndGrantsFullAdmins(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-providers.db")
	schemaObjects := func() int {
		var count int
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master
			WHERE (type = 'table' AND name IN ('providers', 'provider_environments'))
				OR (type = 'index' AND name IN ('idx_providers_name', 'idx_provider_environments_env'))`).Scan(&count))
		return count
	}
	providerPermissions := slices.DeleteFunc(authz.AllPermissions(), func(permission string) bool {
		return !strings.HasPrefix(permission, "variables:providers:")
	})
	priorPermissions := slices.DeleteFunc(authz.AllPermissions(), func(permission string) bool {
		return strings.HasPrefix(permission, "variables:providers:") || strings.HasPrefix(permission, "plugins:")
	})
	require.Len(t, providerPermissions, 6)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 134))
	priorJSON, err := json.Marshal(priorPermissions)
	require.NoError(t, err)
	almostPermissions := append(slices.Clone(priorPermissions[1:]), "unknown:one")
	almostJSON, err := json.Marshal(almostPermissions)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('admin', 'Custom admin', ?),
		('almost', 'Almost admin', ?),
		('editor', 'Editor-like', '["variables:list","variables:read","variables:create"]')`, string(priorJSON), string(almostJSON))
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_hash, key_prefix) VALUES
		('ka', 'Admin key', 'hash-ka', 'ka'),
		('kn', 'Almost admin key', 'hash-kn', 'kn'),
		('kv', 'Variables key', 'hash-kv', 'kv')`)
	require.NoError(t, err)
	for i, permission := range priorPermissions {
		_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission) VALUES (?, 'ka', ?)`, fmt.Sprintf("ka%d", i), permission)
		require.NoError(t, err)
	}
	for i, permission := range almostPermissions {
		_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission) VALUES (?, 'kn', ?)`, fmt.Sprintf("kn%d", i), permission)
		require.NoError(t, err)
	}
	_, err = rawDB.ExecContext(ctx, `INSERT INTO api_key_permissions (id, api_key_id, permission) VALUES ('kv1', 'kv', 'variables:create')`)
	require.NoError(t, err)
	state := func() (admin, editor []string, adminKeyGrants, variablesKeyGrants int) {
		for id, target := range map[string]*[]string{"admin": &admin, "editor": &editor} {
			var raw string
			require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = ?`, id).Scan(&raw))
			require.NoError(t, json.Unmarshal([]byte(raw), target))
		}
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_key_permissions WHERE api_key_id = 'ka' AND permission LIKE 'variables:providers:%'`).Scan(&adminKeyGrants))
		require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_key_permissions WHERE api_key_id = 'kv' AND permission LIKE 'variables:providers:%'`).Scan(&variablesKeyGrants))
		return admin, editor, adminKeyGrants, variablesKeyGrants
	}

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 135))
	assert.Equal(t, 4, schemaObjects())
	admin, editor, adminKeyGrants, variablesKeyGrants := state()
	assert.ElementsMatch(t, slices.Concat(priorPermissions, providerPermissions), admin, "full admins keep global admin status")
	assert.NotContains(t, editor, "variables:providers:list")
	assert.Equal(t, 6, adminKeyGrants)
	assert.Zero(t, variablesKeyGrants)
	var almostRole string
	var almostKeyGrants int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT permissions FROM roles WHERE id = 'almost'`).Scan(&almostRole))
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_key_permissions WHERE api_key_id = 'kn' AND permission LIKE 'variables:providers:%'`).Scan(&almostKeyGrants))
	assert.NotContains(t, almostRole, "variables:providers:", "a role missing one prior permission is not a full admin")
	assert.Zero(t, almostKeyGrants, "an API key missing one prior permission is not a full admin")

	_, err = rawDB.ExecContext(ctx, `INSERT INTO providers (id, created_at, name, kind, definition) VALUES ('p1', CURRENT_TIMESTAMP, 'vault', 'http', '{}')`)
	require.NoError(t, err)
	var lastKeys string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT last_keys FROM providers WHERE id = 'p1'`).Scan(&lastKeys))
	assert.Equal(t, "[]", lastKeys)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO providers (id, created_at, name, kind, definition) VALUES ('p2', CURRENT_TIMESTAMP, 'vault', 'http', '{}')`)
	require.Error(t, err, "provider names are unique")
	_, err = rawDB.ExecContext(ctx, `INSERT INTO webhooks (id, name, token_hash, token_prefix, target_type, target_id) VALUES ('w1', 'refresh', 'h1', 'p1', 'provider', 'p1')`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 134))
	assert.Zero(t, schemaObjects())
	admin, _, adminKeyGrants, _ = state()
	assert.ElementsMatch(t, priorPermissions, admin)
	assert.Zero(t, adminKeyGrants)
	var webhooks int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM webhooks WHERE target_type = 'provider'`).Scan(&webhooks))
	assert.Zero(t, webhooks)
}

func TestMigration00138_GitCredentialsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-git-credentials.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 137))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO git_repositories (id,name,url,auth_type) VALUES ('repo','repo','https://example.org/repo','http')`)
	require.NoError(t, err)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 138))
	_, err = rawDB.ExecContext(ctx, `PRAGMA foreign_keys=ON;
		INSERT INTO git_credentials (id,name,host,auth_type,secret) VALUES ('c','test','example.org','http','encrypted');
		UPDATE git_repositories SET credential_id='c'`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `DELETE FROM git_credentials`)
	require.ErrorContains(t, err, "FOREIGN KEY")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 137))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM git_repositories WHERE id='repo'`).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('git_repositories') WHERE name='credential_id'`).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00134_HostTemperaturesUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-host-temperatures-migration.db")
	rawDB.SetMaxOpenConns(1)
	const countCols = `SELECT COUNT(*) FROM pragma_table_info('host_metric_samples') WHERE name IN ('cpu_temperature', 'memory_temperature', 'disk_temperature')`

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 134))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countCols).Scan(&count))
	assert.Equal(t, 3, count)

	_, err := rawDB.ExecContext(ctx, `INSERT INTO host_metric_samples (id, sampled_at, cpu_temperature, memory_temperature, disk_temperature) VALUES ('h1', 1700000000, 52.5, 38.0, 41.2)`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 133))
	require.NoError(t, rawDB.QueryRowContext(ctx, countCols).Scan(&count))
	assert.Zero(t, count)
}

func sqliteQueryPlan(t *testing.T, rawDB *stdsql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := rawDB.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		steps = append(steps, detail)
	}
	require.NoError(t, rows.Err())
	return strings.Join(steps, "\n")
}

func TestMigration00151_GitOpsAppliedEnvContentUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-gitops-applied-env.db")
	rawDB.SetMaxOpenConns(1)
	const column = `SELECT COUNT(*) FROM pragma_table_info('gitops_syncs') WHERE name = 'applied_env_content'`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 151))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 150))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00150_VulnerabilityScansPatchListUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-vulnerability-scans.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 150))

	const list = `SELECT id, image_name, fixable_count, total_count, scan_time FROM vulnerability_scans
		WHERE status = ? AND fixable_count > 0`
	plan := sqliteQueryPlan(t, rawDB, list, "completed")
	assert.Contains(t, plan, "USING COVERING INDEX idx_vulnerability_scans_status_total_count (status=?)")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 149))
	plan = sqliteQueryPlan(t, rawDB, list, "completed")
	assert.Contains(t, plan, "USING INDEX idx_vulnerability_scans_status_total_count (status=?)")
}

func TestMigration00149_CombinedGlobalGrantsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-plugin-permissions.db")
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 148))

	prior := slices.DeleteFunc(authz.AllPermissions(), func(permission string) bool {
		return strings.HasPrefix(permission, "plugins:")
	})
	permissions, err := json.Marshal(prior)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO roles (id, name, permissions) VALUES
		('full', 'Full', ?1),
		('first', 'Plugin User', json_array(json_extract(?1, '$[0]'))),
		('rest', 'Plugin User (rest)', json_remove(?1, '$[0]'))`, string(permissions))
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `
		INSERT INTO users (id, username, password_hash) VALUES
			('direct','direct',''), ('mixed','mixed',''), ('scoped','scoped',''), ('full','full','');
		INSERT INTO environments (id, name, api_url) VALUES ('e1','Remote','edge://remote');
		INSERT INTO groups (id, name) VALUES ('g','Shared');
		INSERT INTO group_members (id, group_id, user_id) VALUES ('m1','g','mixed'), ('m2','g','scoped');
		INSERT INTO group_role_assignments (id, group_id, role_id) VALUES ('g1','g','rest');
		INSERT INTO user_role_assignments (id, user_id, role_id, environment_id) VALUES
			('a','direct','first',NULL), ('b','direct','rest',NULL), ('c','mixed','first',NULL),
			('d','scoped','first','e1'), ('e','full','full',NULL);`)
	require.NoError(t, err)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 149))
	var recipients string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT group_concat(user_id ORDER BY user_id)
		FROM user_role_assignments WHERE role_id = ? AND environment_id IS NULL`, authz.BuiltInRolePluginUser).Scan(&recipients))
	assert.Equal(t, "direct,mixed", recipients)

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 148))
	var name string
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT group_concat(name ORDER BY name) FROM roles WHERE id IN ('first','rest')`).Scan(&name))
	assert.Equal(t, "Plugin User (first),Plugin User (rest)", name)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 149))
}

func TestMigration00148_ScimGroupsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-scim-groups.db")
	rawDB.SetMaxOpenConns(1)
	const column = `SELECT COUNT(*) FROM pragma_table_info('groups') WHERE name = 'scim_external_id'`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 148))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 147))
	require.NoError(t, rawDB.QueryRowContext(ctx, column).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00147_ScimUsersUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-scim-users.db")
	rawDB.SetMaxOpenConns(1)
	const schemaObjects = `SELECT
		(SELECT COUNT(*) FROM pragma_table_info('users') WHERE name IN ('scim_external_id', 'scim_email_type', 'scim_given_name', 'scim_family_name')) +
		(SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_users_scim_external_id')`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 147))
	require.NoError(t, rawDB.QueryRowContext(ctx, schemaObjects).Scan(&count))
	assert.Equal(t, 5, count)
	_, err := rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, scim_external_id) VALUES ('s1', 'alice', '', 'ext-1')`)
	require.NoError(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, scim_external_id) VALUES ('s2', 'bob', '', 'ext-1')`)
	require.NoError(t, err)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 146))
	require.NoError(t, rawDB.QueryRowContext(ctx, schemaObjects).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00146_VulnerabilityIgnoreMatchUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-vulnerability-ignores.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 146))

	const match = `SELECT 1 FROM vulnerability_ignores
		WHERE image_id = ? AND vulnerability_id = ? AND pkg_name = ? AND installed_version = ?`
	plan := sqliteQueryPlan(t, rawDB, match, "image", "CVE-1", "pkg", "1")
	assert.Contains(t, plan, "USING COVERING INDEX idx_vulnerability_ignores_image (image_id=? AND vulnerability_id=? AND pkg_name=? AND installed_version=?)")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 145))
	plan = sqliteQueryPlan(t, rawDB, match, "image", "CVE-1", "pkg", "1")
	assert.Contains(t, plan, "USING INDEX idx_vulnerability_ignores_image (image_id=?)")
}

func TestMigration00145_EventsEnvironmentTypeTimestampUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-recent-events.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 145))

	plan := sqliteQueryPlan(t, rawDB, `SELECT * FROM (
		SELECT * FROM events WHERE type = ? UNION ALL SELECT * FROM events WHERE type = ?
	) AS events WHERE environment_id = ? ORDER BY timestamp DESC, events.id ASC LIMIT 51`, "container.oom", "container.die", "0")
	assert.Contains(t, plan, "MERGE (UNION ALL)")
	assert.Equal(t, 2, strings.Count(plan, "USING INDEX idx_events_environment_type_timestamp"))
	assert.NotContains(t, plan, "TEMP B-TREE")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 144))
	const countIndex = `SELECT COUNT(*) FROM pragma_index_list('events') WHERE name = 'idx_events_environment_type_timestamp'`
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countIndex).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00144_EventsEnvironmentSeverityUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-events-environment-severity.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 144))

	plan := sqliteQueryPlan(t, rawDB, `SELECT severity, COUNT(*) AS count FROM events
		WHERE environment_id = ? GROUP BY severity`, "0")
	assert.Contains(t, plan, "USING COVERING INDEX idx_events_environment_severity")
	assert.NotContains(t, plan, "TEMP B-TREE")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 143))
	const countIndex = `SELECT COUNT(*) FROM pragma_index_list('events') WHERE name = 'idx_events_environment_severity'`
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countIndex).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00143_UsersLowerEmailUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-users-lower-email.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 143))

	plan := sqliteQueryPlan(t, rawDB, `SELECT id FROM users
		WHERE id <> ? AND (username = ? OR LOWER(email) = LOWER(?)) LIMIT 1`, "", "alice", "Alice@example.com")
	assert.Contains(t, plan, "idx_users_lower_email")
	assert.NotContains(t, plan, "SCAN users")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 142))
	const countIndex = `SELECT COUNT(*) FROM pragma_index_list('users') WHERE name = 'idx_users_lower_email'`
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countIndex).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00142_ActivityListOrderUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-activity-list-order.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 142))

	plan := sqliteQueryPlan(t, rawDB, `SELECT * FROM activities WHERE environment_id = ?
		ORDER BY CASE WHEN status IN ('queued', 'running') THEN 0 ELSE 1 END ASC,
			COALESCE(ended_at, created_at) DESC, id DESC
		LIMIT 50`, "0")
	assert.Contains(t, plan, "USING INDEX idx_activities_environment_list_order")
	assert.NotContains(t, plan, "TEMP B-TREE")

	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 141))
	const countIndex = `SELECT COUNT(*) FROM pragma_index_list('activities') WHERE name = 'idx_activities_environment_list_order'`
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, countIndex).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00141_GitOpsCommitMessageUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-gitops-commit-message.db")
	rawDB.SetMaxOpenConns(1)
	const columns = `SELECT COUNT(*) FROM pragma_table_info('gitops_syncs') WHERE name = 'commit_message'`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 141))
	require.NoError(t, rawDB.QueryRowContext(ctx, columns).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 140))
	require.NoError(t, rawDB.QueryRowContext(ctx, columns).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00140_GitOpsDriftUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "arcane-gitops-drift.db")
	rawDB.SetMaxOpenConns(1)
	const columns = `SELECT COUNT(*) FROM pragma_table_info('gitops_syncs') WHERE name IN ('managed_hashes', 'deployed_services', 'drift')`
	var count int
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 140))
	require.NoError(t, rawDB.QueryRowContext(ctx, columns).Scan(&count))
	assert.Equal(t, 3, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 139))
	require.NoError(t, rawDB.QueryRowContext(ctx, columns).Scan(&count))
	assert.Zero(t, count)
}

func TestMigration00139_WebhookTargetsUpDown(t *testing.T) {
	ctx := t.Context()
	rawDB, _ := newSQLiteSQLDB(t, t.TempDir(), "webhook-targets.db")
	rawDB.SetMaxOpenConns(1)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 137))
	_, err := rawDB.ExecContext(ctx, `INSERT INTO webhooks (id, name, token_hash, token_prefix, target_type, target_id) VALUES ('w', 'old', 'hash', 'prefix', 'project', 'p')`)
	require.NoError(t, err)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{}, 139))
	var count int
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM webhooks WHERE token_hash = 'hash' AND target_id = 'p'
		AND targets = '{"targetMode":"selected"}' AND user_id = '' AND api_key_id = ''`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, migrateDatabase(ctx, rawDB, dbProviderSQLite, MigrationOptions{AllowDowngrade: true}, 137))
	require.NoError(t, rawDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('webhooks') WHERE name IN ('targets', 'user_id', 'api_key_id')`).Scan(&count))
	assert.Zero(t, count)
}

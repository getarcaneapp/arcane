package authz

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestPermissionSetEnvScopedDoesNotLeak(t *testing.T) {
	ps := NewPermissionSet()
	ps.AddEnv("env-1", PermContainersStart)

	require.True(t, ps.Allows(PermContainersStart, "env-1"),
		"env perm should apply to its own env")

	require.False(t, ps.Allows(PermContainersStart, "env-2"),
		"env perm must not leak to another env")

	require.False(t, ps.Allows(PermContainersStart, ""),
		"env perm must not satisfy an org-level check")
}

func TestPermissionSetIsGlobalAdminRejectsUnknownPermissions(t *testing.T) {
	ps := NewPermissionSet()
	perms := AllPermissions()
	for i, perm := range perms {
		if i == 0 {
			continue
		}
		ps.AddGlobal(perm)
	}
	ps.AddGlobal("projects:made-up")

	require.False(t, ps.IsGlobalAdmin(),
		"global admin should reject injected unknown permissions")
}

func TestEnvironmentPermissionSetScopesToOwnEnvironment(t *testing.T) {
	ps := EnvironmentPermissionSet("env-A")

	require.True(t, ps.Allows(PermContainersStart, "env-A"),
		"environment token should allow env-scoped permissions for its own env")

	require.False(t, ps.Allows(PermContainersStart, "env-B"),
		"environment token must not allow env-scoped permissions for another env")

	require.False(t, ps.Allows(PermUsersList, ""),
		"environment token must not allow org-level permissions")

	require.False(t, ps.IsGlobalAdmin(),
		"environment token must not be global admin")

	empty := EnvironmentPermissionSet("")

	require.False(t, empty.Allows(PermContainersStart, "env-A"),
		"environment token with empty env id must deny env-scoped permissions")
}

func TestForwardedPermissionsMirrorCallerForTargetEnvironment(t *testing.T) {
	caller := NewPermissionSet()
	caller.AddGlobal(PermUsersList, PermContainersStart, "unknown:perm")
	caller.AddEnv("env-A", PermContainersUpdate, PermContainersStart, PermSettingsUpdate)
	caller.AddEnv("env-B", PermContainersDelete)

	forwarded := caller.ForwardedPermissions("env-A")
	require.Equal(t, []string{PermUsersList, PermContainersStart}, forwarded.Global)
	require.Equal(t, []string{PermContainersUpdate}, forwarded.Environment)

	agent := forwarded.PermissionSet("0")
	tests := []struct {
		name  string
		perm  string
		envID string
		want  bool
	}{
		{name: "global org permission", perm: PermUsersList, want: true},
		{name: "global env permission", perm: PermContainersStart, envID: "0", want: true},
		{name: "env permission on agent env", perm: PermContainersUpdate, envID: "0", want: true},
		{name: "env permission is not global", perm: PermContainersUpdate},
		{name: "other environment grant is dropped", perm: PermContainersDelete, envID: "0"},
		{name: "env-scoped org permission is dropped", perm: PermSettingsUpdate},
		{name: "unheld permission", perm: PermUsersCreate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, agent.Allows(tt.perm, tt.envID))
		})
	}
	require.False(t, agent.Sudo)
	require.False(t, agent.IsGlobalAdmin())
	require.NotContains(t, agent.Global, "unknown:perm")
}

func TestForwardedPermissionsDropUnknownAndMisscopedPermissions(t *testing.T) {
	agent := ForwardedPermissions{
		Global:      []string{"unknown:perm", PermUsersList},
		Environment: []string{"unknown:perm", PermUsersCreate, PermContainersStart},
	}.PermissionSet("0")

	require.Equal(t, map[string]struct{}{PermUsersList: {}}, agent.Global)
	require.Equal(t, map[string]struct{}{PermContainersStart: {}}, agent.PerEnv["0"])
	require.False(t, agent.Allows(PermUsersCreate, ""))
}

func TestForwardedPermissionsKeepGlobalAdminWithoutSudo(t *testing.T) {
	admin := NewPermissionSet()
	admin.AddGlobal(AllPermissions()...)
	agent := admin.ForwardedPermissions("env-A").PermissionSet("0")
	require.True(t, agent.IsGlobalAdmin())
	require.False(t, agent.Sudo)

	flagged := ForwardedPermissions{GlobalAdmin: true}.PermissionSet("0")
	require.True(t, flagged.IsGlobalAdmin())
	require.False(t, flagged.Sudo)

	envAdmin := NewPermissionSet()
	envAdmin.AddEnv("env-A", AllPermissions()...)
	envAgent := envAdmin.ForwardedPermissions("env-A").PermissionSet("0")
	require.False(t, envAgent.IsGlobalAdmin())
	require.True(t, envAgent.Allows(PermContainersStart, "0"))

	var none *PermissionSet
	empty := none.ForwardedPermissions("env-A").PermissionSet("0")
	require.False(t, empty.Allows(PermContainersList, "0"))
	require.False(t, empty.Sudo)
}

func TestEnvIDFromPath(t *testing.T) {
	cases := map[string]string{
		"/agents/abc-123/containers":     "abc-123",
		"/agents/abc-123/containers/foo": "abc-123",
		"/api/agents/abc-123/projects":   "abc-123",
		"/agents/abc-123":                "",
		"/users":                         "",
		"":                               "",
	}
	for input, want := range cases {
		{
			got := EnvIDFromPath(input)
			assert.Equal(t, want, got,
				"EnvIDFromPath(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestReadOnlyBuiltInRolesContainOnlyNonMutatingActions(t *testing.T) {
	actionKeys := make(map[string]string)
	for _, resource := range PermissionCatalog() {
		for _, action := range resource.Actions {
			actionKeys[action.Permission] = action.Key
		}
	}
	readOnlyKeys := []string{"list", "read", "logs"}

	for name, permissions := range map[string][]string{
		"Viewer":  BuiltInViewerPermissions(),
		"Monitor": BuiltInMonitorPermissions(),
	} {
		for _, p := range permissions {
			require.Contains(t, readOnlyKeys, actionKeys[p], "%s must not receive mutating permission %q", name, p)
		}
	}
}

func TestBuiltInRoleUpdatePermissions(t *testing.T) {
	deployer := BuiltInDeployerPermissions()
	require.NotContains(t, deployer, PermContainersUpdate)
	require.Contains(t, deployer, PermContainersAutoUpdate)
	require.Contains(t, deployer, PermImageUpdatesApply)

	require.Contains(t, BuiltInEditorPermissions(), PermImageUpdatesApply)
	require.Contains(t, BuiltInNoShellEditorPermissions(), PermImageUpdatesApply)
	require.NotContains(t, BuiltInNoShellEditorPermissions(), PermContainersExec)
	require.Len(t, BuiltInNoShellEditorPermissions(), len(BuiltInEditorPermissions())-1)

	for name, permissions := range builtInRoleSets() {
		require.NotContains(t, permissions, PermDiagnosticsProfile, "%s must not receive %q", name, PermDiagnosticsProfile)
	}
	require.True(t, IsOrgLevel(PermDiagnosticsProfile))
	require.True(t, IsEnvScoped(PermImageUpdatesApply))
}

func builtInRoleSets() map[string][]string {
	return map[string][]string{
		"Editor":          BuiltInEditorPermissions(),
		"No-Shell Editor": BuiltInNoShellEditorPermissions(),
		"Deployer":        BuiltInDeployerPermissions(),
		"Viewer":          BuiltInViewerPermissions(),
		"Monitor":         BuiltInMonitorPermissions(),
	}
}

func TestSystemBackupPermissionsAreAdminOnlyGlobalGrants(t *testing.T) {
	builtInRoles := map[string][]string{
		"Editor":          BuiltInEditorPermissions(),
		"No-Shell Editor": BuiltInNoShellEditorPermissions(),
		"Viewer":          BuiltInViewerPermissions(),
		"Monitor":         BuiltInMonitorPermissions(),
		"Deployer":        BuiltInDeployerPermissions(),
	}
	for _, permission := range []string{
		PermSystemBackupsList,
		PermSystemBackupsRead,
		PermSystemBackupsCreate,
		PermSystemBackupsUpdate,
		PermSystemBackupsDelete,
		PermSystemBackupsUpload,
		PermSystemBackupsRestore,
		PermSystemBackupsRecoveryKey,
	} {
		require.True(t, IsKnownPermission(permission), "system backup permission %q must be known", permission)
		require.True(t, IsOrgLevel(permission), "system backup permission %q must be global", permission)
		require.Contains(t, AllPermissions(), permission, "Admin must receive %q", permission)
		for name, permissions := range builtInRoles {
			require.NotContains(t, permissions, permission, "%s must not receive %q", name, permission)
		}
	}
}

func TestExpandPermissionsAddsTransitiveRequirementsInCatalogOrder(t *testing.T) {
	require.Equal(t, []string{
		PermContainersList,
		PermContainersRead,
		PermContainersCreate,
		PermImagesList,
		PermImagesRead,
		PermVolumesList,
		PermNetworksList,
	}, ExpandPermissions([]string{PermContainersCreate}))

	require.Equal(t, []string{
		PermSettingsRead,
		PermDiagnosticsRead,
		PermDiagnosticsProfile,
	}, ExpandPermissions([]string{PermDiagnosticsProfile, PermSettingsRead}))

	require.Equal(t, []string{
		PermSwarmRead,
		PermSwarmNodesList,
		PermSwarmNodesRead,
		PermSwarmNodesPromote,
		"unknown:permission",
	}, ExpandPermissions([]string{"unknown:permission", PermSwarmNodesPromote}))

	require.Empty(t, ExpandPermissions(nil))
}

func TestBuiltInRolesAreClosedUnderExpansion(t *testing.T) {
	for name, permissions := range map[string][]string{
		"Admin":           AllPermissions(),
		"Editor":          BuiltInEditorPermissions(),
		"No-Shell Editor": BuiltInNoShellEditorPermissions(),
		"Deployer":        BuiltInDeployerPermissions(),
		"Monitor":         BuiltInMonitorPermissions(),
		"Viewer":          BuiltInViewerPermissions(),
	} {
		require.ElementsMatch(t, permissions, ExpandPermissions(permissions), "%s must already include every required permission", name)
	}
}

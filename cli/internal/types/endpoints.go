package types

import (
	"fmt"
	"net/url"
)

const (
	VersionEndpoint    = "/api/version"
	AppVersionEndpoint = "/api/app/version"
)

func pathf(format string, args ...any) string {
	escaped := make([]any, len(args))
	for i, arg := range args {
		if s, ok := arg.(string); ok {
			escaped[i] = url.PathEscape(s)
		} else {
			escaped[i] = arg
		}
	}
	return fmt.Sprintf(format, escaped...)
}

func AuthLogout() string { return "/api/auth/logout" }

func AuthLogin() string { return "/api/auth/login" }

func AuthMFATOTP() string { return "/api/auth/mfa/totp" }

func AuthMFARecovery() string { return "/api/auth/mfa/recovery" }

func AuthSessions() string { return "/api/auth/sessions" }

func AuthMe() string { return "/api/auth/me" }

func AuthMeProfile() string { return "/api/auth/me/profile" }

func AuthMeAvatar() string { return "/api/auth/me/avatar" }

func AuthMeBackdrop() string { return "/api/auth/me/backdrop" }

func AuthMeMFA() string { return "/api/auth/me/mfa" }

func AuthMeMFAEnable() string { return "/api/auth/me/mfa/enable" }

func AuthMeMFADisable() string { return "/api/auth/me/mfa/disable" }

func AuthMeMFARecovery() string { return "/api/auth/me/mfa/recovery?action=regenerate" }

func AuthMePasskeys() string { return "/api/auth/me/passkeys" }

func AuthMePasskey(id string) string { return pathf("/api/auth/me/passkeys/%s", id) }

func AuthMePasskeyCapabilities() string { return "/api/auth/me/passkeys/capabilities" }

func AuthMePasswordStepUp() string { return "/api/auth/me/passkeys/reauth/password" }

func AuthPassword() string { return "/api/auth/password" }

func AuthRefresh() string { return "/api/auth/refresh" }

func AuthFederated() string { return "/api/auth/federated/token" }

func OIDCDeviceCode() string { return "/api/oidc/device/code" }

func OIDCDeviceToken() string { return "/api/oidc/device/token" }

func OIDCStatus() string { return "/api/oidc/status" }

func OIDCConfig() string { return "/api/oidc/config" }

func ApiKeys() string { return "/api/apikeys" }

func ApiKey(id string) string { return pathf("/api/apikeys/%s", id) }

func AuthMeApiKeys() string { return "/api/auth/me/apikeys" }

func AuthMeApiKey(id string) string { return pathf("/api/auth/me/apikeys/%s", id) }

func Users() string { return "/api/users" }

func User(id string) string { return pathf("/api/users/%s", id) }

func UserAvatar(id string) string { return pathf("/api/users/%s/avatar", id) }

func UserRoleAssignments(userID string) string {
	return pathf("/api/users/%s/roles", userID)
}

func Roles() string { return "/api/roles" }

func Role(id string) string { return pathf("/api/roles/%s", id) }

func RolesAvailablePermissions() string { return "/api/roles/permissions" }

func Groups() string { return "/api/groups" }

func Group(id string) string { return pathf("/api/groups/%s", id) }

func GroupMembers(id string) string { return pathf("/api/groups/%s/members", id) }

func GroupRoles(id string) string { return pathf("/api/groups/%s/roles", id) }

func GroupIdpMappings() string { return "/api/groups/idp-mappings" }

func GroupIdpMapping(id string) string { return pathf("/api/groups/idp-mappings/%s", id) }

func OidcRoleMappings() string { return "/api/oidc/mappings" }

func OidcRoleMapping(id string) string { return pathf("/api/oidc/mappings/%s", id) }

func FederatedCredentials() string { return "/api/federated/credentials" }

func FederatedCredential(id string) string { return pathf("/api/federated/credentials/%s", id) }

func ScimConfig() string { return "/api/scim/config" }

func ScimToken() string { return "/api/scim/token" }

func LdapSync() string { return "/api/ldap/sync" }

func Environments() string { return "/api/agents" }

func Environment(id string) string { return pathf("/api/agents/%s", id) }

func EnvironmentTest(envID string) string { return pathf("/api/agents/%s/test", envID) }

func EnvironmentTunnelRestart(envID string) string {
	return pathf("/api/agents/%s/tunnel/restart", envID)
}

func EnvironmentDeployment(envID string) string {
	return pathf("/api/agents/%s/deployment", envID)
}

func EnvironmentMTLSBundle(envID string) string {
	return pathf("/api/agents/%s/deployment/mtls/bundle", envID)
}

func EnvironmentMTLSFile(envID, name string) string {
	return pathf("/api/agents/%s/deployment/mtls/%s", envID, name)
}

func AgentMTLSCA() string { return "/api/agent/mtls/ca" }

func EnvironmentSync(envID string) string { return pathf("/api/agents/%s/sync", envID) }

func EnrollmentTokens() string { return "/api/enrollment-tokens" }

func EnrollmentToken(id string) string { return pathf("/api/enrollment-tokens/%s", id) }

func EnrollmentTokenSecret(id string) string { return pathf("/api/enrollment-tokens/%s/token", id) }

func EnvironmentVersion(envID string) string {
	return pathf("/api/agents/%s/version", envID)
}

func Containers(envID string) string { return pathf("/api/agents/%s/containers", envID) }

func Container(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s", envID, containerID)
}

func ContainerAction(envID, containerID, action string) string {
	return Container(envID, containerID) + "?" + url.Values{"action": {action}}.Encode()
}

func ContainerCommit(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/commit", envID, containerID)
}

func ContainerUpdate(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/update", envID, containerID)
}

func ContainerRedeploy(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/redeploy", envID, containerID)
}

func ContainerConfig(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/config", envID, containerID)
}

func ContainerAutoUpdate(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/autoupdate", envID, containerID)
}

func ContainerProcesses(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/processes", envID, containerID)
}

func ContainerMetrics(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/metrics", envID, containerID)
}

func ContainerLogsDownload(envID, containerID string) string {
	return pathf("/api/agents/%s/containers/%s/logs/download", envID, containerID)
}

func ContainerLogsStream(envID, containerID string) string {
	return pathf("/api/agents/%s/ws/containers/%s/logs", envID, containerID)
}

func ContainerExecStream(envID, containerID string) string {
	return pathf("/api/agents/%s/ws/containers/%s/exec", envID, containerID)
}

func ContainerAttachStream(envID, containerID string) string {
	return pathf("/api/agents/%s/ws/containers/%s/attach", envID, containerID)
}

func ContainersStatsStream(envID string) string {
	return pathf("/api/agents/%s/ws/containers/stats", envID)
}

func ContainersCounts(envID string) string {
	return pathf("/api/agents/%s/containers/counts", envID)
}

func ContainersCompose(envID string) string {
	return pathf("/api/agents/%s/containers/compose", envID)
}

func ContainersSwarmHostnames(envID string) string {
	return pathf("/api/agents/%s/containers/swarm-tasks/hostnames", envID)
}

func Images(envID string) string { return pathf("/api/agents/%s/images", envID) }

func Image(envID, imageID string) string {
	return pathf("/api/agents/%s/images/%s", envID, imageID)
}

func ImagesPull(envID string) string { return pathf("/api/agents/%s/images/pull", envID) }

func ImagesPrune(envID string) string { return pathf("/api/agents/%s/images/prune", envID) }

func ImagesCounts(envID string) string { return pathf("/api/agents/%s/images/counts", envID) }

func ImagesUpload(envID string) string { return pathf("/api/agents/%s/images/upload", envID) }

func ImagesSearch(envID string) string { return pathf("/api/agents/%s/images/search", envID) }

func ImageHistory(envID, name string) string {
	return pathf("/api/agents/%s/images/%s/history", envID, name)
}

func ImageTag(envID, name string) string {
	return pathf("/api/agents/%s/images/%s/tag", envID, name)
}

func ImageExport(envID, name string) string {
	return pathf("/api/agents/%s/images/%s/export", envID, name)
}

func ImageAttestations(envID, name string) string {
	return pathf("/api/agents/%s/images/%s/attestations", envID, name)
}

func ImagesBuild(envID string) string { return pathf("/api/agents/%s/images/build", envID) }

func ImageBuilds(envID string) string { return pathf("/api/agents/%s/images/builds", envID) }

func ImageBuild(envID, buildID string) string {
	return pathf("/api/agents/%s/images/builds/%s", envID, buildID)
}

func ImagePatch(envID, imageID string) string {
	return pathf("/api/agents/%s/images/%s/patch", envID, imageID)
}

func ImagePatches(envID string) string { return pathf("/api/agents/%s/images/patches", envID) }

func ImagePatchTargets(envID string) string {
	return pathf("/api/agents/%s/images/patches/targets", envID)
}

func BuildWorkspace(envID string) string { return pathf("/api/agents/%s/builds/workspace", envID) }

func BuildWorkspaceFile(envID string) string {
	return pathf("/api/agents/%s/builds/workspace/file", envID)
}

func BuildWorkspaceFileDownload(envID string) string {
	return pathf("/api/agents/%s/builds/workspace/file/download", envID)
}

func BuildWorkspaceUpload(envID string) string {
	return pathf("/api/agents/%s/builds/workspace/upload", envID)
}

func UploadSessions(envID, kind string) string {
	return pathf("/api/agents/%s/uploads/%s", envID, kind)
}

func UploadSession(envID, kind, uploadID string) string {
	return pathf("/api/agents/%s/uploads/%s/%s", envID, kind, uploadID)
}

func UploadSessionDownload(envID, kind, uploadID string) string {
	return pathf("/api/agents/%s/uploads/%s/%s/download", envID, kind, uploadID)
}

func UploadSessionChunk(envID, kind, uploadID string, index int) string {
	return pathf("/api/agents/%s/uploads/%s/%s/chunks/%d", envID, kind, uploadID, index)
}

func ImageUpdatesCheck(envID, imageRef string) string {
	return pathf("/api/agents/%s/images/updates/check", envID) + "?" + url.Values{"imageRef": {imageRef}}.Encode()
}

func ImageUpdatesCheckAction(envID, action string) string {
	return pathf("/api/agents/%s/images/updates/check", envID) + "?" + url.Values{"action": {action}}.Encode()
}

func ImageUpdatesCheckById(envID, imageID string) string {
	return pathf("/api/agents/%s/images/updates/check/%s", envID, imageID)
}

func ImageUpdatesSummary(envID string) string {
	return pathf("/api/agents/%s/images/updates/summary", envID)
}

func ImageUpdatesRefs(envID string) string {
	return pathf("/api/agents/%s/images/updates/refs", envID)
}

func ImageUpdatesReleaseNotes(envID string) string {
	return pathf("/api/agents/%s/images/updates/releasenotes", envID)
}

func Networks(envID string) string { return pathf("/api/agents/%s/networks", envID) }

func Network(envID, networkID string) string {
	return pathf("/api/agents/%s/networks/%s", envID, networkID)
}

func NetworksCounts(envID string) string {
	return pathf("/api/agents/%s/networks/counts", envID)
}

func NetworksPrune(envID string) string { return pathf("/api/agents/%s/networks/prune", envID) }

func NetworksTopology(envID string) string {
	return pathf("/api/agents/%s/networks/topology", envID)
}

func NetworkAction(envID, networkID, action string) string {
	return Network(envID, networkID) + "?" + url.Values{"action": {action}}.Encode()
}

func Volumes(envID string) string { return pathf("/api/agents/%s/volumes", envID) }

func Volume(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s", envID, volumeName)
}

func VolumesCounts(envID string) string { return pathf("/api/agents/%s/volumes/counts", envID) }

func VolumesPrune(envID string) string { return pathf("/api/agents/%s/volumes/prune", envID) }

func VolumesSizes(envID string) string { return pathf("/api/agents/%s/volumes/sizes", envID) }

func VolumeUsage(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/usage", envID, volumeName)
}

func VolumeExport(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/export", envID, volumeName)
}

func VolumeRename(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/rename", envID, volumeName)
}

func VolumeBackupPolicy(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/backups/policy", envID, volumeName)
}

func VolumeBackups(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/backups", envID, volumeName)
}

func VolumeBackup(envID, backupID string) string {
	return pathf("/api/agents/%s/volumes/backups/%s", envID, backupID)
}

func VolumeBackupAction(envID, volumeName, backupID, action string) string {
	return pathf("/api/agents/%s/volumes/%s/backups/%s", envID, volumeName, backupID) + "?" + url.Values{"action": {action}}.Encode()
}

func VolumeBackupUpload(envID, backupID string) string {
	return pathf("/api/agents/%s/volumes/backups/%s/upload", envID, backupID)
}

func VolumeBackupDownload(envID, backupID string) string {
	return pathf("/api/agents/%s/volumes/backups/%s/download", envID, backupID)
}

func VolumeBackupFiles(envID, backupID string) string {
	return pathf("/api/agents/%s/volumes/backups/%s/files", envID, backupID)
}

func VolumeBackupFilesBrowse(envID, backupID string) string {
	return pathf("/api/agents/%s/volumes/backups/%s/files/browse", envID, backupID)
}

func VolumeBackupFilesExists(envID, backupID string) string {
	return pathf("/api/agents/%s/volumes/backups/%s/files/exists", envID, backupID)
}

func VolumeBackupsDiscover(envID string) string {
	return pathf("/api/agents/%s/volumes/backups/discover", envID)
}

func VolumeBackupUploadRestore(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/backups/upload", envID, volumeName)
}

func VolumeWorkspace(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/workspace", envID, volumeName)
}

func VolumeWorkspaceFile(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/workspace/file", envID, volumeName)
}

func VolumeWorkspaceFileDownload(envID, volumeName string) string {
	return pathf("/api/agents/%s/volumes/%s/workspace/file/download", envID, volumeName)
}

func Projects(envID string) string { return pathf("/api/agents/%s/projects", envID) }

func Project(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s", envID, projectID)
}

func ProjectsCounts(envID string) string {
	return pathf("/api/agents/%s/projects/counts", envID)
}

func ProjectsDirectories(envID string) string {
	return pathf("/api/agents/%s/projects/directories", envID) + "?view=projects"
}

func ProjectsReferences(envID string) string {
	return pathf("/api/agents/%s/projects/references", envID)
}

func ProjectsTags(envID string) string { return pathf("/api/agents/%s/projects/tags", envID) }

func ProjectTags(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/tags", envID, projectID)
}

func ProjectAction(envID, projectID, action string, services []string) string {
	return Project(envID, projectID) + "?" + url.Values{"action": {action}, "services": services}.Encode()
}

func ProjectDeploy(envID, projectID, action string) string {
	return pathf("/api/agents/%s/projects/%s/deploy", envID, projectID) + "?" + url.Values{"action": {action}}.Encode()
}

func ProjectRuntime(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/runtime", envID, projectID)
}

func ProjectMetrics(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/metrics", envID, projectID)
}

func ProjectLogsStream(envID, projectID string) string {
	return pathf("/api/agents/%s/ws/projects/%s/logs", envID, projectID)
}

func ProjectCompose(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/compose", envID, projectID)
}

func ProjectUpdates(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/updates", envID, projectID)
}

func ProjectRevisions(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/revisions", envID, projectID)
}

func ProjectRevision(envID, projectID, revisionID string) string {
	return pathf("/api/agents/%s/projects/%s/revisions/%s", envID, projectID, revisionID)
}

func ProjectBuild(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/build", envID, projectID)
}

func ProjectJobRun(envID, projectID, job string) string {
	return pathf("/api/agents/%s/projects/%s/jobs/%s/run", envID, projectID, job)
}

func ProjectTransfer(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/transfer", envID, projectID)
}

func ProjectTransferPreflight(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/transfer/preflight", envID, projectID)
}

func ProjectTransferResources(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/transfer/resources", envID, projectID)
}

func ProjectBackupOptions(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/backup-options", envID, projectID)
}

func ProjectBackups(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/backups", envID, projectID)
}

func ProjectBackupPolicies(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/backups/policies", envID, projectID)
}

func ProjectBackup(envID, projectID, backupID string) string {
	return pathf("/api/agents/%s/projects/%s/backups/%s", envID, projectID, backupID)
}

func ProjectBackupRestore(envID, projectID, backupID string) string {
	return pathf("/api/agents/%s/projects/%s/backups/%s/restore", envID, projectID, backupID)
}

func ProjectBackupRestoreAsNew(envID, projectID, backupID string) string {
	return pathf("/api/agents/%s/projects/%s/backups/%s/restore-as-new", envID, projectID, backupID)
}

func ProjectExport(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/export", envID, projectID)
}

func ProjectImport(envID string) string {
	return pathf("/api/agents/%s/projects/import", envID)
}

func ProjectWorkspace(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/workspace", envID, projectID)
}

func ProjectWorkspaceFile(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/workspace/file", envID, projectID)
}

func ProjectWorkspaceFileDownload(envID, projectID string) string {
	return pathf("/api/agents/%s/projects/%s/workspace/file/download", envID, projectID)
}

func SystemPrune(envID string) string { return pathf("/api/agents/%s/system/prune", envID) }

func SystemDockerInfo(envID string) string {
	return pathf("/api/agents/%s/system/docker/info", envID)
}

func SystemDiskUsage(envID string) string {
	return pathf("/api/agents/%s/system/df", envID)
}

func SystemTemperatures(envID string) string {
	return pathf("/api/agents/%s/system/temperatures", envID)
}

func SystemMetrics(envID string) string {
	return pathf("/api/agents/%s/metrics/host", envID)
}

func ProjectMetricsBreakdown(envID string) string {
	return pathf("/api/agents/%s/metrics/projects", envID)
}

func SystemStatsStream(envID string) string {
	return pathf("/api/agents/%s/ws/system/stats", envID)
}

func SystemContainersAction(envID, action string) string {
	return pathf("/api/agents/%s/system/containers", envID) + "?" + url.Values{"action": {action}}.Encode()
}

func SystemConvert(envID string) string { return pathf("/api/agents/%s/system/convert", envID) }

func SystemUpgrade(envID string) string { return pathf("/api/agents/%s/system/upgrade", envID) }

func SystemUpgradeCheck(envID string) string {
	return pathf("/api/agents/%s/system/upgrade/check", envID)
}

func SystemUpgradeProgress(envID string) string {
	return pathf("/api/agents/%s/system/upgrade/progress", envID)
}

func SystemUpgradeJobs(envID string) string {
	return pathf("/api/agents/%s/system/upgrade/jobs", envID)
}

func SystemUpgradeJobCurrent(envID string) string {
	return pathf("/api/agents/%s/system/upgrade/jobs/current", envID)
}

func UpdaterStatus(envID string) string { return pathf("/api/agents/%s/updater/status", envID) }

func UpdaterRun(envID string) string { return pathf("/api/agents/%s/updater/run", envID) }

func UpdaterProjectCheck(envID, projectID string) string {
	return pathf("/api/agents/%s/updater/projects/%s/check", envID, projectID)
}

func UpdaterHistory(envID string) string {
	return pathf("/api/agents/%s/updater/history", envID)
}

func UpdaterOverview(envID string) string {
	return pathf("/api/agents/%s/updater/overview", envID)
}

func UpdaterPatches(envID string) string { return pathf("/api/agents/%s/updater/patches", envID) }

func UpdaterPatchAction(envID, deploymentID, action string) string {
	return pathf("/api/agents/%s/updater/patches/%s", envID, deploymentID) + "?" + url.Values{"action": {action}}.Encode()
}

func JobSchedules(envID string) string { return pathf("/api/agents/%s/jobs/schedules", envID) }

func Jobs(envID string) string { return pathf("/api/agents/%s/jobs", envID) }

func JobAction(envID, jobID, action string) string {
	return pathf("/api/agents/%s/jobs/%s", envID, jobID) + "?" + url.Values{"action": {action}}.Encode()
}

func JobRuns(envID, jobID string) string {
	return pathf("/api/agents/%s/jobs/%s/runs", envID, jobID)
}

func JobRun(envID, jobID, runID string) string {
	return pathf("/api/agents/%s/jobs/%s/runs/%s", envID, jobID, runID)
}

func JobRunAction(envID, jobID, runID, action string) string {
	return JobRun(envID, jobID, runID) + "?" + url.Values{"action": {action}}.Encode()
}

func Settings(envID string) string { return pathf("/api/agents/%s/settings", envID) }

func ManagerSettings() string { return "/api/settings" }

func AuthenticationSettings() string { return "/api/settings/authentication" }

func SettingsPublic(envID string) string {
	return pathf("/api/agents/%s/settings/public", envID)
}

func SettingsCategories() string { return "/api/settings/categories" }

func SettingsSearch() string { return "/api/settings/search" }

func NotificationsSettings() string {
	return "/api/notifications/settings"
}

func NotificationSettingsProvider(provider string) string {
	return pathf("/api/notifications/settings/%s", provider)
}

func NotificationSettingsProviderAction(provider, action string) string {
	return NotificationSettingsProvider(provider) + "?" + url.Values{"action": {action}}.Encode()
}

func NotificationsEmailTemplateDefault() string { return "/api/notifications/email/template/default" }

func NotificationsEmailTemplatePreview() string { return "/api/notifications/email/template/preview" }

func ApnsStatus() string { return "/api/apns/status" }

func ApnsDevice(id string) string { return pathf("/api/apns/devices/%s", id) }

func ApnsDeviceAction(id, action string) string {
	return ApnsDevice(id) + "?" + url.Values{"action": {action}}.Encode()
}

func ContainerRegistries() string { return "/api/registries" }

func ContainerRegistry(id string) string { return pathf("/api/registries/%s", id) }

func ContainerRegistryAction(id, action string) string {
	return ContainerRegistry(id) + "?" + url.Values{"action": {action}}.Encode()
}

func ContainerRegistriesPullUsage() string { return "/api/registries/usage" }

func ContainerRegistryRepositories(id string) string {
	return pathf("/api/registries/%s/repositories", id)
}

func ContainerRegistryTags(id string) string { return pathf("/api/registries/%s/tags", id) }

func ToolsImageVersions(envID string) string {
	return pathf("/api/agents/%s/registries/tools/versions", envID)
}

func RusticImageVersions(envID string) string {
	return pathf("/api/agents/%s/registries/rustic/versions", envID)
}

func Events() string { return "/api/events" }

func Event(id string) string { return pathf("/api/events/%s", id) }

func EventsEnvironment(envID string) string {
	return pathf("/api/events/agent/%s", envID)
}

func EventsStats() string { return "/api/events/stats" }

func EventsRecent(envID string) string { return pathf("/api/agents/%s/events", envID) }

func Stream() string { return "/api/stream" }

func Templates() string { return "/api/templates" }

func Template(id string) string { return pathf("/api/templates/%s", id) }

func TemplatesAll() string { return "/api/templates/all" }

func TemplatesDefault() string { return "/api/templates/default" }

func TemplatesRegistries() string { return "/api/templates/registries" }

func TemplateRegistry(id string) string {
	return pathf("/api/templates/registries/%s", id)
}

func TemplateContent(id string) string { return pathf("/api/templates/%s/content", id) }

func TemplateFetch() string { return "/api/templates/fetch" }

func TemplateAction(id, action string) string {
	return pathf("/api/templates/%s", id) + "?" + url.Values{"action": {action}}.Encode()
}

func Variables() string { return "/api/variables" }

func Variable(id string) string { return pathf("/api/variables/%s", id) }

func VariablesSync() string { return "/api/variables/sync" }

func VariableProviders() string { return "/api/variables/providers" }

func VariableProvider(id string) string { return pathf("/api/variables/providers/%s", id) }

func VariableProviderRefresh(id string) string {
	return pathf("/api/variables/providers/%s/refresh", id)
}

func VariableProvidersTest() string { return "/api/variables/providers/test" }

func VariableProvidersValidate() string { return "/api/variables/providers/validate" }

func VariableProviderPresets() string { return "/api/variables/providers/presets" }

func Backups() string { return "/api/backups" }

func Backup(envID, id string) string {
	return pathf("/api/agents/%s/backups/%s", envID, id)
}

func BackupFilesBrowse(envID, id string) string {
	return pathf("/api/agents/%s/backups/%s/files/browse", envID, id)
}

func BackupsHistory() string { return "/api/backups/history" }

func AgentBackupsHistory(envID string) string {
	return pathf("/api/agents/%s/backups/history", envID)
}

func AgentBackupsStats(envID string) string {
	return pathf("/api/agents/%s/backups/stats", envID)
}

func AgentBackupsStatsRefresh(envID string) string {
	return pathf("/api/agents/%s/backups/stats/refresh", envID)
}

func BackupsOptions() string { return "/api/backups/options" }

func BackupsVolumesConfig() string { return "/api/backups/volumes/config" }

func BackupsVolumesOptions() string { return "/api/backups/volumes/options" }

func BackupsVolumesRun() string { return "/api/backups/volumes/run" }

func BackupsPolicies() string { return "/api/backups/policies" }

func BackupsRecoveryKey() string { return "/api/backups/recovery/key" }

func BackupsRecoveryKeyGenerate() string { return "/api/backups/recovery/key?action=generate" }

func BackupsRecoveryKeyVerify() string { return "/api/backups/recovery/key/verify" }

func BackupsDiscover() string { return "/api/backups/discover" }

func BackupsProjectsConfig() string { return "/api/backups/projects/config" }

func BackupsProjectsOptions() string { return "/api/backups/projects/options" }

func BackupsProjectsDiscover() string { return "/api/backups/projects/discover" }

func BackupsProjectsRun() string { return "/api/backups/projects/run" }

func BackupUpload(envID, id string) string {
	return pathf("/api/agents/%s/backups/%s/upload", envID, id)
}

func BackupAction(envID, id, action string) string {
	return Backup(envID, id) + "?" + url.Values{"action": {action}}.Encode()
}

func BackupsDestinations() string { return "/api/backups/s3" }

func BackupsDestinationOptions() string { return "/api/backups/s3/options" }

func BackupsDestination(id string) string {
	return pathf("/api/backups/s3/%s", id)
}

func BackupsDestinationTest() string { return "/api/backups/s3/test" }

func BackupsDestinationAuthorize() string { return "/api/backups/s3/authorize" }

func BackupsDestinationAction(id, action string) string {
	return BackupsDestination(id) + "?" + url.Values{"action": {action}}.Encode()
}

func BackupsDestinationInUse(id string) string {
	return pathf("/api/backups/s3/%s/usage", id)
}

func ImageVulnerabilitiesScan(envID, imageID string) string {
	return pathf("/api/agents/%s/images/%s/vulnerabilities/scan", envID, imageID)
}

func ImageVulnerabilitiesSummary(envID, imageID string) string {
	return pathf("/api/agents/%s/images/%s/vulnerabilities/summary", envID, imageID)
}

func ImageVulnerabilitiesList(envID, imageID string) string {
	return pathf("/api/agents/%s/images/%s/vulnerabilities/list", envID, imageID)
}

func ImageVulnerabilities(envID, imageID string) string {
	return pathf("/api/agents/%s/images/%s/vulnerabilities", envID, imageID)
}

func ImagesVulnerabilitySummaries(envID string) string {
	return pathf("/api/agents/%s/images/vulnerabilities/summaries", envID)
}

func VulnerabilitiesScannerStatus(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/scanner", envID)
}

func VulnerabilitiesSummary(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/summary", envID)
}

func VulnerabilitiesAll(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/all", envID)
}

func VulnerabilitiesIgnored(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/ignored", envID)
}

func VulnerabilityIgnored(envID, ignoreID string) string {
	return pathf("/api/agents/%s/vulnerabilities/ignored/%s", envID, ignoreID)
}

func VulnerabilitiesIgnoredBulk(envID, action string) string {
	return pathf("/api/agents/%s/vulnerabilities/ignored/bulk", envID) + "?" + url.Values{"action": {action}}.Encode()
}

func VulnerabilitiesExport(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/export", envID)
}

func VulnerabilitiesImages(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/images", envID)
}

func VulnerabilitiesOverview(envID string) string {
	return pathf("/api/agents/%s/vulnerabilities/overview", envID)
}

func Activities(envID string) string { return pathf("/api/agents/%s/activities", envID) }

func Activity(envID, activityID string) string {
	return pathf("/api/agents/%s/activities/%s", envID, activityID)
}

func ActivityAction(envID, activityID, action string) string {
	return Activity(envID, activityID) + "?" + url.Values{"action": {action}}.Encode()
}

func ActivitiesHistory(envID string) string {
	return pathf("/api/agents/%s/activities/history", envID)
}

func Search() string { return "/api/search" }

func Ports(envID string) string { return pathf("/api/agents/%s/ports", envID) }

func Health() string { return "/api/health" }

func HealthReady() string { return "/api/health/ready" }

func DiagnosticsActors(envID string) string {
	return pathf("/api/agents/%s/diagnostics/actors", envID)
}

func DiagnosticsGoroutines(envID string) string {
	return pathf("/api/agents/%s/diagnostics/goroutines", envID)
}

func DiagnosticsRuntimeStream() string { return "/api/diagnostics/stream" }

func DiagnosticsStream(kind string) string { return pathf("/api/diagnostics/%s/stream", kind) }

func DiagnosticsCommandLine(envID string) string {
	return pathf("/api/agents/%s/debug/pprof/cmdline", envID)
}

func DiagnosticsProfile(envID, name string) string {
	return pathf("/api/agents/%s/debug/pprof/%s", envID, name)
}

func Plugins(envID string) string { return pathf("/api/agents/%s/plugins", envID) }

func PluginPage(envID, pluginID string) string {
	return pathf("/api/agents/%s/plugins/%s/page", envID, pluginID)
}

func PluginCall(envID, pluginID, method string) string {
	return pathf("/api/agents/%s/plugins/%s/api/%s", envID, pluginID, method)
}

func PluginsStore() string { return "/api/plugins/store" }

func PluginsStoreItem(pluginID string) string { return pathf("/api/plugins/store/%s", pluginID) }

func PluginsStoreInstall(pluginID string) string {
	return pathf("/api/plugins/store/%s/install", pluginID)
}

func PluginsRegistries() string { return "/api/plugins/store/registries" }

func PluginsSignIn() string { return "/api/plugins/signin" }

func AppLogo() string { return "/api/app/images/logo" }

func AppLogoVariant(variant string) string { return pathf("/api/app/images/logo/%s", variant) }

func AppFavicon() string { return "/api/app/images/favicon" }

func AppProfileImage() string { return "/api/app/images/profile" }

func AppPWA() string { return "/api/app/images/pwa" }

func AppPWAIcon(filename string) string { return pathf("/api/app/images/pwa/%s", filename) }

func Webhooks(envID string) string { return pathf("/api/agents/%s/webhooks", envID) }

func Webhook(envID, webhookID string) string {
	return pathf("/api/agents/%s/webhooks/%s", envID, webhookID)
}

func WebhookTrigger(token string) string { return pathf("/api/webhooks/trigger/%s", token) }

func PodmanStatus(envID string) string { return pathf("/api/agents/%s/podman/status", envID) }

func PodmanInfo(envID string) string { return pathf("/api/agents/%s/podman/info", envID) }

func PodmanAutoUpdate(envID string) string {
	return pathf("/api/agents/%s/podman/autoupdate", envID)
}

func PodmanPods(envID string) string { return pathf("/api/agents/%s/podman/pods", envID) }

func PodmanPod(envID, podID string) string {
	return pathf("/api/agents/%s/podman/pods/%s", envID, podID)
}

func PodmanPodTop(envID, podID string) string {
	return pathf("/api/agents/%s/podman/pods/%s/top", envID, podID)
}

func PodmanPodsPrune(envID string) string {
	return pathf("/api/agents/%s/podman/pods/prune", envID)
}

func PodmanPodsStats(envID string) string {
	return pathf("/api/agents/%s/podman/pods/stats", envID)
}

func PodmanPodAction(envID, podID, action string) string {
	return PodmanPod(envID, podID) + "?" + url.Values{"action": {action}}.Encode()
}

func PodmanQuadlets(envID string) string {
	return pathf("/api/agents/%s/podman/quadlets", envID)
}

func PodmanQuadlet(envID, name string) string {
	return pathf("/api/agents/%s/podman/quadlets/%s", envID, name)
}

func PodmanQuadletFile(envID, name string) string {
	return pathf("/api/agents/%s/podman/quadlets/%s/file", envID, name)
}

func PodmanQuadletJournal(envID, name string) string {
	return pathf("/api/agents/%s/podman/quadlets/%s/journal", envID, name)
}

func PodmanQuadletPreview(envID string) string {
	return pathf("/api/agents/%s/podman/quadlets/tools/preview", envID)
}

func PodmanQuadletAction(envID, name, action string) string {
	return PodmanQuadlet(envID, name) + "?" + url.Values{"action": {action}}.Encode()
}

func PodmanKube(envID, action string) string {
	return pathf("/api/agents/%s/podman/kube/%s", envID, action)
}

func PodmanSecrets(envID string) string { return pathf("/api/agents/%s/podman/secrets", envID) }

func PodmanSecret(envID, secretID string) string {
	return pathf("/api/agents/%s/podman/secrets/%s", envID, secretID)
}

func SwarmStatus(envID string) string {
	return pathf("/api/agents/%s/swarm/status", envID)
}

func SwarmInfo(envID string) string {
	return pathf("/api/agents/%s/swarm/info", envID)
}

func SwarmInit(envID string) string { return pathf("/api/agents/%s/swarm/init", envID) }

func SwarmJoin(envID string) string { return pathf("/api/agents/%s/swarm/join", envID) }

func SwarmLeave(envID string) string { return pathf("/api/agents/%s/swarm/leave", envID) }

func SwarmUnlock(envID string) string { return pathf("/api/agents/%s/swarm/unlock", envID) }

func SwarmSpec(envID string) string {
	return pathf("/api/agents/%s/swarm/spec", envID)
}

func SwarmUnlockKey(envID string) string {
	return pathf("/api/agents/%s/swarm/unlock/key", envID)
}

func SwarmJoinTokens(envID string) string {
	return pathf("/api/agents/%s/swarm/join/tokens", envID)
}

func SwarmJoinTokensAction(envID, action string) string {
	return SwarmJoinTokens(envID) + "?" + url.Values{"action": {action}}.Encode()
}

func SwarmJoinCandidates(envID string) string {
	return pathf("/api/agents/%s/swarm/join/candidates", envID)
}

func SwarmJoinAgents(envID string) string {
	return pathf("/api/agents/%s/swarm/join/agents", envID)
}

func SwarmNodes(envID string) string {
	return pathf("/api/agents/%s/swarm/nodes", envID)
}

func SwarmNode(envID, nodeID string) string {
	return pathf("/api/agents/%s/swarm/nodes/%s", envID, nodeID)
}

func SwarmNodeAction(envID, nodeID, action string) string {
	return SwarmNode(envID, nodeID) + "?" + url.Values{"action": {action}}.Encode()
}

func SwarmNodeTasks(envID, nodeID string) string {
	return pathf("/api/agents/%s/swarm/nodes/%s/tasks", envID, nodeID)
}

func SwarmNodeAgentBinding(envID, nodeID string) string {
	return pathf("/api/agents/%s/swarm/nodes/%s/agent/binding", envID, nodeID)
}

func SwarmNodeAgentDeployment(envID, nodeID string) string {
	return pathf("/api/agents/%s/swarm/nodes/%s/agent/deployment", envID, nodeID)
}

func SwarmNodeAgentsReconcile(envID string) string {
	return pathf("/api/agents/%s/swarm/nodes/agents/reconcile", envID)
}

func SwarmServices(envID string) string {
	return pathf("/api/agents/%s/swarm/services", envID)
}

func SwarmService(envID, serviceID string) string {
	return pathf("/api/agents/%s/swarm/services/%s", envID, serviceID)
}

func SwarmServiceAction(envID, serviceID, action string) string {
	return SwarmService(envID, serviceID) + "?" + url.Values{"action": {action}}.Encode()
}

func SwarmServiceTasks(envID, serviceID string) string {
	return pathf("/api/agents/%s/swarm/services/%s/tasks", envID, serviceID)
}

func SwarmServiceLogsStream(envID, serviceID string) string {
	return pathf("/api/agents/%s/ws/swarm/services/%s/logs", envID, serviceID)
}

func SwarmTasks(envID string) string {
	return pathf("/api/agents/%s/swarm/tasks", envID)
}

func SwarmStacks(envID string) string {
	return pathf("/api/agents/%s/swarm/stacks", envID)
}

func SwarmStack(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s", envID, name)
}

func SwarmStackUp(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s/up", envID, name)
}

func SwarmStackDown(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s/down", envID, name)
}

func SwarmStackForceUpdate(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s/force-update", envID, name)
}

func SwarmStackServices(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s/services", envID, name)
}

func SwarmStackTasks(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s/tasks", envID, name)
}

func SwarmStackSource(envID, name string) string {
	return pathf("/api/agents/%s/swarm/stacks/%s/source", envID, name)
}

func SwarmStackRender(envID string) string {
	return pathf("/api/agents/%s/swarm/stacks/config/render", envID)
}

func SwarmConfigs(envID string) string {
	return pathf("/api/agents/%s/swarm/configs", envID)
}

func SwarmConfig(envID, configID string) string {
	return pathf("/api/agents/%s/swarm/configs/%s", envID, configID)
}

func SwarmSecrets(envID string) string {
	return pathf("/api/agents/%s/swarm/secrets", envID)
}

func SwarmSecret(envID, secretID string) string {
	return pathf("/api/agents/%s/swarm/secrets/%s", envID, secretID)
}

func GitOpsSyncs(envID string) string { return pathf("/api/agents/%s/gitops/syncs", envID) }

func GitOpsSync(envID, syncID string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s", envID, syncID)
}

func GitOpsSyncStatus(envID, syncID string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s/status", envID, syncID)
}

func GitOpsSyncAction(envID, syncID, action string) string {
	return GitOpsSync(envID, syncID) + "?" + url.Values{"action": {action}}.Encode()
}

func GitOpsSyncFiles(envID, syncID string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s/files", envID, syncID)
}

func GitOpsSyncBackupPreview(envID, syncID string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s/backup/preview", envID, syncID)
}

func GitOpsSyncBackupHistory(envID, syncID string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s/backup/history", envID, syncID)
}

func GitOpsSyncBackupRevision(envID, syncID, commit string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s/backup/history/%s", envID, syncID, commit)
}

func GitOpsSyncBackupResolve(envID, syncID string) string {
	return pathf("/api/agents/%s/gitops/syncs/%s/backup/resolve", envID, syncID)
}

func GitOpsSyncsImport(envID string) string {
	return pathf("/api/agents/%s/gitops/syncs/import", envID)
}

func GitCredentials() string { return "/api/gitops/credentials" }

func GitCredential(id string) string { return pathf("/api/gitops/credentials/%s", id) }

func GitCredentialPublicKey(id string) string {
	return pathf("/api/gitops/credentials/%s/public-key", id)
}

func GitRepositories() string { return "/api/gitops/repositories" }

func GitRepository(id string) string { return pathf("/api/gitops/repositories/%s", id) }

func GitRepositoryAction(id, action string) string {
	return GitRepository(id) + "?" + url.Values{"action": {action}}.Encode()
}

func GitRepositoryBranches(id string) string {
	return pathf("/api/gitops/repositories/%s/branches", id)
}

func GitRepositoryFiles(id string) string {
	return pathf("/api/gitops/repositories/%s/files", id)
}

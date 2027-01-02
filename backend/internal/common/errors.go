package common

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/containerd/errdefs"

	mobyClient "github.com/moby/moby/client"
)

type (
	classified struct {
		kind error
		err  error
	}
)

const (
	// ConfigurationErrorCodeEnvFileUnreadable is the ConfigurationError code reported
	// alongside ErrProjectEnvUnreadable.
	ConfigurationErrorCodeEnvFileUnreadable = "env_file_unreadable"
)

//nolint:staticcheck // Preserve existing API error messages.
var (
	ErrBadRequest                        = errors.New("kind: bad request")
	ErrValidation                        = errors.New("kind: validation failed")
	ErrUnauthorized                      = errors.New("kind: unauthorized")
	ErrForbidden                         = errors.New("kind: forbidden")
	ErrNotFound                          = errors.New("kind: not found")
	ErrConflict                          = errors.New("kind: conflict")
	ErrTimeout                           = errors.New("kind: timeout")
	ErrUnavailable                       = errors.New("kind: service unavailable")
	ErrInsufficientStorage               = errors.New("kind: insufficient storage")
	ErrFeatureDisabled                   = Classify(ErrForbidden, errors.New("feature disabled"))
	ErrDotSegmentReference               = fmt.Errorf("reference must not contain '.' or '..' segments: %w", errdefs.ErrNotFound)
	ErrInvalidToken                      = errors.New("invalid token")
	ErrExpiredToken                      = errors.New("token expired")
	ErrTokenVersionMismatch              = errors.New("token version mismatch")
	ErrUserNotFound                      = errors.New("user not found")
	ErrUserDisabled                      = Classify(ErrForbidden, errors.New("user account is disabled"))
	ErrAmbiguousUserEmail                = Classify(ErrConflict, errors.New("multiple accounts share this email"))
	ErrTokenValidation                   = Classify(ErrUnauthorized, errors.New("Invalid token claims"))
	ErrSessionRevoked                    = Classify(ErrUnauthorized, errors.New("Session has been revoked"))
	ErrSwarmSelfUpgrade                  = Classify(ErrConflict, errors.New("cannot self-update a Docker Swarm service. Redeploy the stack or use docker service update --image on a manager node"))
	ErrRestartRequested                  = fmt.Errorf("restart requested: %w", context.Canceled)
	ErrUpgradeInProgress                 = Classify(ErrConflict, errors.New("an upgrade is already in progress"))
	ErrUpgradeJobInProgress              = Classify(ErrConflict, errors.New("an upgrade job is already in progress"))
	ErrUpdaterNoContainersMatched        = Classify(ErrBadRequest, errors.New("no compose-managed containers matched the requested resources"))
	ErrTemplateNotFound                  = Classify(ErrNotFound, errors.New("Template not found"))
	ErrInvalidEnvKey                     = Classify(ErrValidation, errors.New("Invalid environment key"))
	ErrGlobalVariableNotFound            = Classify(ErrNotFound, errors.New("Global variable not found"))
	ErrApnsDisabled                      = Classify(ErrForbidden, errors.New("Mobile push notifications are disabled"))
	ErrApnsDeviceNotFound                = Classify(ErrNotFound, errors.New("Mobile push device not found"))
	ErrApnsDeviceConflict                = Classify(ErrConflict, errors.New("Mobile push device is already registered"))
	ErrApnsRelay                         = Classify(ErrUnavailable, errors.New("Push relay request failed"))
	ErrApnsRepairRequired                = Classify(ErrConflict, errors.New("Legacy mobile push channel requires rotation: disable and re-enable mobile push, then pair devices again"))
	ErrGlobalVariableConflict            = Classify(ErrConflict, errors.New("Global variable already exists"))
	ErrGlobalVariableUnknownEnvironment  = Classify(ErrValidation, errors.New("One or more agents do not exist"))
	ErrGlobalVariableScopeRequired       = Classify(ErrValidation, errors.New("At least one agent is required when a variable is not scoped to all agents"))
	ErrGlobalVariableSecretValueRequired = Classify(ErrValidation, errors.New("A new value is required when making a secret variable readable"))
	ErrImageUntagged                     = Classify(ErrBadRequest, errors.New("image has no tag; only tagged images can be patched"))
	ErrImageLastTag                      = Classify(ErrConflict, errors.New("cannot remove the last tag of an image because that deletes the image; remove the image instead"))
	ErrImageLocalOnly                    = Classify(ErrBadRequest, errors.New("locally built image has no registry source to patch from; rebuild it to update its packages"))
	ErrPatchRequiresContainerdImageStore = Classify(
		ErrBadRequest,
		errors.New(
			"image patching requires Docker's containerd image store; enable the containerd-snapshotter feature in daemon.json and restart Docker",
		),
	)
	ErrPatchScanReportUnavailable         = Classify(ErrNotFound, errors.New("no stored scan report is available for this scan; re-scan the image or patch without a report"))
	ErrPatchScanImageMismatch             = Classify(ErrBadRequest, errors.New("the selected scan does not belong to this image"))
	ErrContainerComposeManaged            = Classify(ErrConflict, errors.New("container is managed by a compose project; edit it via the project editor"))
	ErrContainerQuadletManaged            = Classify(ErrConflict, errors.New("container is managed by a Podman quadlet; manage it through its systemd unit"))
	ErrContainerNameTaken                 = Classify(ErrConflict, errors.New("a container with this name already exists"))
	ErrContainerAutoUpdateLabelControlled = Classify(
		ErrConflict,
		errors.New("Automatic updates for this container are set by its com.getarcaneapp.arcane.updater label. Change the label to change this setting."),
	)
	ErrInvalidBackupSelection                  = Classify(ErrBadRequest, errors.New("invalid backup file selection"))
	ErrSwarmNotEnabled                         = Classify(ErrBadRequest, errors.New("Swarm mode is not enabled"))
	ErrSwarmLocked                             = Classify(ErrConflict, errors.New("the swarm on this node is locked; unlock it with its unlock key, or force the node to leave"))
	ErrPodmanNotDetected                       = Classify(ErrBadRequest, errors.New("Podman was not detected on this agent"))
	ErrPodmanAPIUnavailable                    = Classify(ErrUnavailable, errors.New("the Podman libpod API is unreachable"))
	ErrDockerDiskUsageDisabled                 = Classify(ErrFeatureDisabled, errors.New("Docker disk usage is disabled (ARCANE_DOCKER_DISK_USAGE_ENABLED)"))
	ErrContainerStatsDisabled                  = Classify(ErrFeatureDisabled, errors.New("container statistics are disabled (ARCANE_CONTAINER_STATS_ENABLED)"))
	ErrLocalDockerDisabled                     = Classify(ErrUnavailable, errors.New("local Docker is disabled on this manager (ARCANE_LOCAL_DOCKER_ENABLED=false)"))
	ErrSwarmManagerRequired                    = Classify(ErrForbidden, errors.New("Swarm manager access required"))
	ErrRoleNotFound                            = Classify(ErrNotFound, errors.New("Role not found"))
	ErrRoleBuiltIn                             = Classify(ErrForbidden, errors.New("Built-in role cannot be modified"))
	ErrRoleNameTaken                           = Classify(ErrConflict, errors.New("Role name already in use"))
	ErrGroupNotFound                           = Classify(ErrNotFound, errors.New("Group not found"))
	ErrGroupNameTaken                          = Classify(ErrConflict, errors.New("Group name already in use"))
	ErrGroupIdpMappingNotFound                 = Classify(ErrNotFound, errors.New("Group IdP mapping not found"))
	ErrGroupIdpMappingExists                   = Classify(ErrConflict, errors.New("Group IdP mapping already exists"))
	ErrGroupIdpMappingEnvManaged               = Classify(ErrConflict, errors.New("Group IdP mapping is environment-managed and cannot be deleted"))
	ErrRoleUsedByFederatedCredential           = Classify(ErrConflict, errors.New("Role is used by a federated credential"))
	ErrUnknownPermission                       = Classify(ErrValidation, errors.New("Unknown permission"))
	ErrRolePermissionEscalation                = Classify(ErrForbidden, errors.New("cannot grant a permission you do not hold"))
	ErrInvalidRoleAssignment                   = Classify(ErrBadRequest, errors.New("invalid role assignment"))
	ErrFederatedCredentialNotFound             = Classify(ErrNotFound, errors.New("federated credential not found"))
	ErrFederatedCredentialInvalid              = Classify(ErrValidation, errors.New("invalid federated credential"))
	ErrFederatedCredentialInvalidRequest       = Classify(ErrBadRequest, errors.New("invalid federated token exchange request"))
	ErrFederatedCredentialInvalidGrant         = Classify(ErrUnauthorized, errors.New("invalid federated token grant"))
	ErrFederatedCredentialPermissionEscalation = Classify(ErrForbidden, errors.New("cannot map a federated credential to a role you do not hold"))
	ErrOidcMappingNotFound                     = Classify(ErrNotFound, errors.New("OIDC role mapping not found"))
	ErrOidcMappingEnvManaged                   = Classify(ErrConflict, errors.New("OIDC role mapping is managed by ARCANE_OIDC_ROLE_MAPPINGS and cannot be edited at runtime"))
	ErrNoGlobalAdminRemains                    = Classify(ErrConflict, errors.New("At least one user must retain a global Admin role assignment"))
	ErrProjectNotFound                         = Classify(ErrNotFound, errors.New("Project not found"))
	ErrContainerRegistryNotFound               = Classify(ErrNotFound, errors.New("Container registry not found"))
	ErrContainerRegistryConflict               = Classify(ErrConflict, errors.New("Container registry changed; reload it and try again"))
	ErrProjectArchived                         = Classify(ErrConflict, errors.New("project is archived and must be unarchived before this action"))
	ErrProjectExternal                         = Classify(ErrConflict, errors.New("external compose project is not managed by Arcane"))
	ErrProjectLocked                           = Classify(ErrConflict, errors.New("another operation on this project is still running"))
	ErrProjectMustBeStopped                    = Classify(ErrConflict, errors.New("project must be stopped before archiving"))
	ErrProjectWorkspaceConflict                = Classify(ErrConflict, errors.New("Project workspace changed; refresh it and try again"))
	ErrProjectWorkspaceForbidden               = Classify(ErrForbidden, errors.New("Forbidden project workspace path"))
	ErrProjectWorkspaceBadRequest              = Classify(ErrBadRequest, errors.New("Invalid project workspace request"))
	ErrProjectWorkspaceNotFound                = Classify(ErrNotFound, errors.New("Project workspace file not found"))
	ErrVolumeWorkspaceHelperUnavailable        = Classify(ErrUnavailable, errors.New("Volume workspace could not verify ACFS. Check the logs and the selected Arcane tools image version."))
	ErrVolumeWorkspaceConflict                 = Classify(ErrConflict, errors.New("Volume workspace changed; refresh it and try again"))
	ErrVolumeWorkspaceForbidden                = Classify(ErrForbidden, errors.New("Forbidden volume workspace path"))
	ErrVolumeWorkspaceBadRequest               = Classify(ErrBadRequest, errors.New("Invalid volume workspace request"))
	ErrVolumeWorkspaceNotFound                 = Classify(ErrNotFound, errors.New("Volume workspace file not found"))
	ErrVolumeRenameInvalid                     = Classify(ErrBadRequest, errors.New("source and target volume names must be non-empty and different"))
	ErrVolumeRenameProtected                   = Classify(ErrBadRequest, errors.New("Arcane's internal volumes cannot be renamed"))
	ErrVolumeDeleteProtected                   = Classify(ErrBadRequest, errors.New("Arcane's backup volume cannot be removed"))
	ErrVolumeBackupNoSnapshot                  = Classify(ErrBadRequest, errors.New("volume backup has no Rustic snapshot"))
	ErrVolumeBackupNotDownloadable             = Classify(ErrBadRequest, errors.New("only local volume backups can be downloaded"))
	ErrVolumeBackupNotUploadable               = Classify(ErrBadRequest, errors.New("only successful local volume backups can be uploaded"))
	ErrVolumeBackupAlreadyUploaded             = Classify(ErrConflict, errors.New("volume backup has already been uploaded"))
	ErrVolumeBackupWrongVolume                 = Classify(ErrBadRequest, errors.New("backup does not belong to volume"))
	ErrVolumeBackupPolicyNotFound              = Classify(ErrNotFound, errors.New("volume backup policy not found"))
	ErrSystemBackupNotRestorable               = Classify(ErrBadRequest, errors.New("only successful system backups can be restored"))
	ErrSystemBackupNotUploadable               = Classify(ErrBadRequest, errors.New("only successful local system backups can be uploaded"))
	ErrSystemBackupAlreadyUploaded             = Classify(ErrConflict, errors.New("system backup has already been uploaded"))
	ErrProjectComposeFileNotFound              = Classify(ErrNotFound, errors.New("Project compose file not found"))
	ErrComposeFileNotFound                     = Classify(ErrNotFound, errors.New("no compose file found"))
	ErrComposeFileEnvInvalid                   = Classify(ErrValidation, errors.New("invalid COMPOSE_FILE selection"))
	ErrProjectEnvUnreadable                    = Classify(ErrValidation, errors.New("project env file is not readable"))
	ErrEnvironmentInvalidProxyTarget           = Classify(ErrBadRequest, errors.New("Invalid proxy target URL"))
	ErrUnsafeRemoteURL                         = Classify(ErrBadRequest, errors.New("Remote URL is not allowed"))
	ErrImageScanInProgress                     = Classify(ErrConflict, errors.New("an image update check is already in progress"))
	ErrVulnerabilityScanNotFound               = Classify(ErrNotFound, errors.New("Vulnerability scan not found"))
	ErrInvalidNotificationPayloadTemplate      = Classify(ErrValidation, errors.New("invalid generic webhook payload template"))
	ErrInvalidNotificationEmailTemplate        = Classify(ErrValidation, errors.New("invalid email template"))
	ErrRedeployAfterSyncFailed                 = errors.New("redeploy failed")
	ErrSelfRedeployBlocked                     = errors.New("arcane cannot redeploy itself; use the Updates page instead")
	ErrGitOpsSyncProjectBindingBroken          = errors.New("GitOps sync project binding broken")
	ErrProjectRollbackFailed                   = errors.New("project file rollback failed")
	ErrUploadSessionNotFound                   = Classify(ErrNotFound, errors.New("Upload session not found"))
	ErrUploadSessionIncomplete                 = Classify(ErrConflict, errors.New("Upload session is incomplete"))
	ErrUploadKindMismatch                      = Classify(ErrBadRequest, errors.New("Upload session kind does not match this endpoint"))
	ErrUploadChunkInvalid                      = Classify(ErrValidation, errors.New("Invalid upload chunk"))
	ErrUploadSessionInvalid                    = Classify(ErrValidation, errors.New("Invalid upload session request"))
)

// Classify gives err a stable semantic identity without changing its message.
func Classify(kind, err error) error {
	if err == nil {
		return nil
	}
	if kind == nil {
		return err
	}
	return &classified{kind: kind, err: err}
}

func ClassifyDockerError(err error) error {
	switch {
	case errdefs.IsNotFound(err):
		return Classify(ErrNotFound, err)
	case errdefs.IsConflict(err):
		return Classify(ErrConflict, err)
	case errdefs.IsInvalidArgument(err):
		return Classify(ErrBadRequest, err)
	case errdefs.IsPermissionDenied(err):
		return Classify(ErrForbidden, err)
	case errdefs.IsUnavailable(err), mobyClient.IsErrConnectionFailed(err):
		return Classify(ErrUnavailable, err)
	case errors.Is(err, context.DeadlineExceeded):
		return Classify(ErrTimeout, err)
	default:
		return err
	}
}

func (e *classified) Error() string { return e.err.Error() }

func (e *classified) Unwrap() error { return e.err }

func (e *classified) Is(target error) bool { return errors.Is(e.kind, target) }

func HasDotSegment(value string) bool {
	for segment := range strings.SplitSeq(value, "/") {
		switch strings.TrimSpace(segment) {
		case ".", "..":
			return true
		}
	}
	return false
}

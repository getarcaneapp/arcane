package gitops

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/patternmatcher"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

func validateDeploySource(sync projectInternal.GitOpsSync) error {
	invalid := func(field, message string) error {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: field, Err: errors.New(message)})
	}
	if composePath := path.Clean(filepath.ToSlash(strings.TrimSpace(sync.ComposePath))); composePath == ".." || strings.HasPrefix(composePath, "../") {
		return invalid("composePath", "Compose path must stay inside the repository.")
	}
	overridePath := strings.TrimSpace(sync.ComposeOverridePath)
	cleanedOverride := path.Clean(filepath.ToSlash(overridePath))
	switch {
	case overridePath == "":
	case len(overridePath) > 512:
		return invalid("composeOverridePath", "Override path must be 512 characters or fewer.")
	case path.IsAbs(cleanedOverride) || cleanedOverride == ".." || strings.HasPrefix(cleanedOverride, "../"):
		return invalid("composeOverridePath", "Override path must be relative to the repository root.")
	case !slices.Contains([]string{".yml", ".yaml"}, strings.ToLower(path.Ext(cleanedOverride))):
		return invalid("composeOverridePath", "Override file must be a .yml or .yaml file.")
	case cleanedOverride == path.Clean(filepath.ToSlash(sync.ComposePath)):
		return invalid("composeOverridePath", "Override file must differ from the compose file.")
	}
	if _, err := projects.ParseProjectEnvContent(kit.FromPtr(sync.EnvContent), nil); err != nil {
		return invalid("envContent", err.Error())
	}
	return nil
}

func parseSyncLimit(raw string, defaultValue int) int {
	v := kit.ParseOrDefault(raw, defaultValue, strconv.Atoi)
	return kit.Ternary(v < 0, defaultValue, v)
}

func nullableTrimmedString(p *string) *string {
	trimmed := strings.TrimSpace(kit.FromPtr(p))
	return kit.Ternary(trimmed == "", nil, &trimmed)
}

func validateSyncLimits(maxFiles *int, maxTotalSize, maxBinarySize *int64) error {
	if kit.FromPtr(maxFiles) < 0 {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "maxSyncFiles", Err: errors.New("maxSyncFiles must be non-negative")})
	}
	if kit.FromPtr(maxTotalSize) < 0 {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "maxSyncTotalSize", Err: errors.New("maxSyncTotalSize must be non-negative")})
	}
	if kit.FromPtr(maxBinarySize) < 0 {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "maxSyncBinarySize", Err: errors.New("maxSyncBinarySize must be non-negative")})
	}
	return nil
}

func hasPreDeployConfig(submitted map[string]bool) bool {
	return slices.ContainsFunc([]string{
		"preDeployScriptPath",
		"preDeployRunnerImage",
		"preDeployEnv",
		"preDeployExtraMounts",
		"preDeployTimeoutSec",
		"preDeployNetworkMode",
	}, func(field string) bool {
		return submitted[field]
	})
}

func resolveRedeployPolicy(req types.GitOpsSync, submitted map[string]bool, existing string) (string, error) {
	rawPolicy := strings.TrimSpace(req.RedeployPolicy)
	if rawPolicy != "" {
		if !slices.Contains([]string{
			types.GitOpsRedeployPolicyRunning,
			types.GitOpsRedeployPolicyAlways,
			types.GitOpsRedeployPolicyNever,
		}, rawPolicy) {
			return "", common.Classify(common.ErrValidation, &types.FieldError{
				Field: "redeployPolicy",
				Err:   fmt.Errorf("unsupported redeploy policy %q", req.RedeployPolicy),
			})
		}
		if submitted["redeployAfterSync"] && req.RedeployAfterSync != (rawPolicy == types.GitOpsRedeployPolicyAlways) {
			return "", common.Classify(common.ErrValidation, &types.FieldError{
				Field: "redeployPolicy",
				Err:   errors.New("redeployPolicy conflicts with redeployAfterSync"),
			})
		}
		return rawPolicy, nil
	}
	if submitted["redeployAfterSync"] {
		if req.RedeployAfterSync {
			return types.GitOpsRedeployPolicyAlways, nil
		}
		if existing == types.GitOpsRedeployPolicyNever {
			return types.GitOpsRedeployPolicyNever, nil
		}
		return types.GitOpsRedeployPolicyRunning, nil
	}
	if submitted["redeployPolicy"] {
		return types.GitOpsRedeployPolicyRunning, nil
	}
	if req.RedeployAfterSync {
		return types.GitOpsRedeployPolicyAlways, nil
	}
	return cmp.Or(existing, types.GitOpsRedeployPolicyRunning), nil
}

func validateRedeployPolicyForTarget(targetType, policy string) error {
	if targetType == "swarm_stack" && policy == types.GitOpsRedeployPolicyNever {
		return common.Classify(common.ErrValidation, &types.FieldError{
			Field: "redeployPolicy",
			Err:   errors.New("files-only redeploy policy is not supported for swarm stack syncs"),
		})
	}
	return nil
}

func hasBackupDisallowedRedeployPolicy(req types.GitOpsSync, submitted map[string]bool) bool {
	return submitted["redeployPolicy"] && req.RedeployPolicy != "" && req.RedeployPolicy != types.GitOpsRedeployPolicyRunning
}

func hasDiscoverOptions(submitted map[string]bool) bool {
	return submitted["discoverPath"] || submitted["discoverInclude"] || submitted["discoverExclude"] || submitted["discoverPrune"]
}

func hasSingleStackOptions(submitted map[string]bool) bool {
	return submitted["composePath"] || submitted["composeOverridePath"] || submitted["projectName"]
}

func normalizeDiscoverOptions(req *types.GitOpsSync) error {
	invalid := func(field string, err error) error {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: field, Err: err})
	}
	req.DiscoverPath = strings.TrimSpace(req.DiscoverPath)
	if req.DiscoverPath == "." {
		req.DiscoverPath = ""
	}
	if req.DiscoverPath != "" {
		cleaned, err := kit.NormalizeRelativePath(req.DiscoverPath)
		if err != nil {
			return invalid("discoverPath", fmt.Errorf("invalid discovery path: %w", err))
		}
		req.DiscoverPath = cleaned
	}
	for field, patterns := range map[string]*[]string{"discoverInclude": &req.DiscoverInclude, "discoverExclude": &req.DiscoverExclude} {
		*patterns = kit.Unique(kit.TrimNonEmpty(*patterns))
		if _, err := patternmatcher.New(*patterns); err != nil {
			return invalid(field, fmt.Errorf("invalid discovery pattern: %w", err))
		}
	}
	return nil
}

func validateUpdateMode(syncRecord *projectInternal.GitOpsSync, change SyncUpdate) error {
	switch {
	case syncRecord.ParentSyncID != nil:
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "parentSyncId", Err: errDiscoveredReadOnly})
	case syncRecord.Mode != types.GitOpsSyncModeDiscover && hasDiscoverOptions(change.Submitted):
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errDiscoverOptions})
	case syncRecord.Mode == types.GitOpsSyncModeDiscover && hasSingleStackOptions(change.Submitted):
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errDiscoverSingleStack})
	case !slices.Contains(projectInternal.GitOpsPushModes, syncRecord.Mode) && (change.Submitted["backupPaths"] || change.Submitted["backupOnSave"] || change.Request.CommitMessage != ""):
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errors.New("backup options cannot be set on a deployment sync")})
	case syncRecord.Mode == types.GitOpsSyncModeBackup &&
		(change.Request.TargetType != "" && change.Request.TargetType != "project" ||
			change.Submitted["composePath"] ||
			change.Submitted["composeOverridePath"] ||
			change.Submitted["envContent"] ||
			change.Submitted["projectName"] ||
			change.Request.SyncDirectory ||
			change.Request.PullImageAfterSync ||
			change.Request.RedeployAfterSync ||
			hasBackupDisallowedRedeployPolicy(change.Request, change.Submitted) ||
			hasPreDeployConfig(change.Submitted)):
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errors.New("deployment options cannot be set on a backup sync")})
	case syncRecord.Mode == types.GitOpsSyncModeBidirectional &&
		(change.Request.TargetType != "" && change.Request.TargetType != "project" ||
			change.Submitted["composePath"] && change.Request.ComposePath != syncRecord.ComposePath ||
			change.Submitted["projectName"] && change.Request.ProjectName != syncRecord.ProjectName):
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errors.New("the project, target, and compose path of a bidirectional sync cannot be changed")})
	case syncRecord.Mode == types.GitOpsSyncModeBidirectional && change.Submitted["composeOverridePath"] && strings.TrimSpace(change.Request.ComposeOverridePath) != "":
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "composeOverridePath", Err: errBidirectionalOverride})
	case syncRecord.Mode == types.GitOpsSyncModeBidirectional && change.Submitted["maxSyncBinarySize"] && change.Request.MaxSyncBinarySize != 0:
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "maxSyncBinarySize", Err: errBidirectionalBinaryLimit})
	}
	return nil
}

func applyRedeployPolicyUpdate(syncRecord *projectInternal.GitOpsSync, req types.GitOpsSync, submitted map[string]bool, updates map[string]any) (bool, error) {
	targetType := kit.Ternary(submitted["targetType"], req.TargetType, syncRecord.TargetType)
	if !submitted["redeployPolicy"] && !submitted["redeployAfterSync"] {
		return false, validateRedeployPolicyForTarget(targetType, syncRecord.EffectiveRedeployPolicy())
	}
	policy, err := resolveRedeployPolicy(req, submitted, syncRecord.EffectiveRedeployPolicy())
	if err != nil {
		return false, err
	}
	if targetErr := validateRedeployPolicyForTarget(targetType, policy); targetErr != nil {
		return false, targetErr
	}
	updates["redeploy_policy"] = policy
	updates["redeploy_after_sync"] = policy == types.GitOpsRedeployPolicyAlways
	if policy == types.GitOpsRedeployPolicyNever && syncRecord.PendingRedeploy {
		updates["pending_redeploy"] = false
	}
	return policy != syncRecord.EffectiveRedeployPolicy(), nil
}

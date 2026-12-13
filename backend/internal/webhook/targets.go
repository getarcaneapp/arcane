package webhook

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/common"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

var errTargetScope = common.Classify(common.ErrValidation, errors.New("invalid webhook target mode, resource IDs or GitOps filters"))

func normalizeTargets(input types.Webhook) (string, types.WebhookTargets, error) {
	id := strings.TrimSpace(input.TargetID)
	cfg := input.WebhookTargets
	cfg.Branch = strings.TrimSpace(cfg.Branch)
	cfg.RepositoryID = strings.TrimSpace(cfg.RepositoryID)
	if input.TargetType != WebhookTargetTypeGitOps && (cfg.RepositoryID != "" || cfg.Branch != "" || cfg.SkipDisabled || cfg.ChangedFilesOnly) {
		return "", cfg, errTargetScope
	}
	if input.TargetType != WebhookTargetTypeProject && input.TargetType != WebhookTargetTypeGitOps {
		if cfg.TargetMode != "" || len(cfg.ResourceIDs) != 0 {
			return "", cfg, errTargetScope
		}
		if input.TargetType == WebhookTargetTypeUpdater {
			return "", cfg, nil
		}
		if id == "" {
			return "", cfg, ErrWebhookMissingTarget
		}
		return id, cfg, nil
	}
	cfg.TargetMode = cmp.Or(cfg.TargetMode, targetSelected)
	if (cfg.TargetMode == targetRepository) != (cfg.RepositoryID != "") {
		return "", cfg, errTargetScope
	}
	switch cfg.TargetMode {
	case targetAll, targetRepository:
		if id != "" || len(cfg.ResourceIDs) > 0 {
			return "", cfg, errTargetScope
		}
	case targetSelected:
		if len(cfg.ResourceIDs) == 0 {
			if id == "" {
				return "", cfg, ErrWebhookMissingTarget
			}
			cfg.ResourceIDs = []string{id}
		}
		for i, raw := range cfg.ResourceIDs {
			value := strings.TrimSpace(raw)
			if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\") {
				return "", cfg, errTargetScope
			}
			cfg.ResourceIDs[i] = value
		}
		slices.Sort(cfg.ResourceIDs)
		cfg.ResourceIDs = slices.Compact(cfg.ResourceIDs)
		if id != "" && (len(cfg.ResourceIDs) != 1 || cfg.ResourceIDs[0] != id) {
			return "", cfg, errTargetScope
		}
		if len(cfg.ResourceIDs) == 1 {
			// Project transfer retargets the single ID without rewriting the selector.
			id, cfg.ResourceIDs = cfg.ResourceIDs[0], nil
		}
	default:
		return "", cfg, errTargetScope
	}
	return id, cfg, nil
}

func (wh *Webhook) targetConfig() types.WebhookTargets {
	cfg := wh.Targets
	if wh.TargetID != "" && (wh.TargetType == WebhookTargetTypeProject || wh.TargetType == WebhookTargetTypeGitOps) {
		cfg.TargetMode = targetSelected
		cfg.ResourceIDs = []string{wh.TargetID}
	}
	return cfg
}

func (s *WebhookService) authorizeTargets(ctx context.Context, ps *authz.PermissionSet, wh *Webhook) error {
	if ps == nil {
		return ErrWebhookForbidden
	}
	cfg := wh.targetConfig()
	if cfg.TargetMode != targetSelected {
		if err := authorizeWebhookAction(ps, wh.TargetType, wh.ActionType, wh.EnvironmentID); err != nil || cfg.TargetMode == "" {
			return err
		}
	} else {
		for _, perm := range webhookActionPermissions[wh.TargetType][wh.ActionType] {
			if !ps.AllowsRoute(perm, wh.EnvironmentID) {
				return ErrWebhookForbidden
			}
		}
	}
	if cfg.TargetMode == targetSelected && wh.TargetType == WebhookTargetTypeProject {
		for _, id := range cfg.ResourceIDs {
			if err := wh.authorizeTarget(ps, remoteWebhookTarget{ID: id}); err != nil {
				return err
			}
		}
		return nil
	}
	if cfg.TargetMode == targetRepository {
		var count int64
		if err := s.db.WithContext(ctx).Model(&gitrepoInternal.GitRepository{}).Where("id = ?", cfg.RepositoryID).Count(&count).Error; err != nil {
			return fmt.Errorf("check git repository: %w", err)
		}
		if count == 0 {
			return common.Classify(common.ErrNotFound, errors.New("git repository not found"))
		}
	}
	targets, err := s.listTargets(ctx, wh, cfg.ResourceIDs)
	if err != nil {
		return err
	}
	if cfg.TargetMode == targetSelected && len(targets) != len(cfg.ResourceIDs) {
		return common.Classify(common.ErrNotFound, errors.New("webhook target not found in this environment"))
	}
	for _, target := range targets {
		if authErr := wh.authorizeTarget(ps, target); authErr != nil {
			return authErr
		}
	}
	return nil
}

func (wh *Webhook) authorizeTarget(ps *authz.PermissionSet, target remoteWebhookTarget) error {
	for _, perm := range webhookActionPermissions[wh.TargetType][wh.ActionType] {
		if wh.TargetType == WebhookTargetTypeProject {
			if !ps.AllowsResource(perm, wh.EnvironmentID, authz.ResourceTypeProject, target.ID) {
				return ErrWebhookForbidden
			}
		} else if !middleware.GitOpsSyncPermitted(ps, middleware.GitOpsSyncAccessInput{
			EnvID:      wh.EnvironmentID,
			Permission: perm,
			SyncID:     target.ID,
			ProjectID:  target.ProjectID,
		}) {
			return ErrWebhookForbidden
		}
	}
	for _, perm := range authz.GitOpsSyncModeConditions.Required("mode", target.Mode) {
		if !ps.Allows(perm, wh.EnvironmentID) {
			return ErrWebhookForbidden
		}
	}
	return nil
}

func (s *WebhookService) listTargets(ctx context.Context, wh *Webhook, ids []string) ([]remoteWebhookTarget, error) {
	var targets []remoteWebhookTarget
	envID := cmp.Or(wh.EnvironmentID, types.LocalDockerEnvironmentID)
	if envID != types.LocalDockerEnvironmentID {
		path := remoteWebhookTargetListPaths[wh.TargetType]
		if wh.TargetType == WebhookTargetTypeGitOps && len(ids) == 1 {
			var out types.ApiResponse[remoteWebhookTarget]
			path = "/api/agents/" + types.LocalDockerEnvironmentID + "/gitops/syncs/" + url.PathEscape(ids[0])
			if err := s.environmentService.ProxyJSONRequest(ctx, envID, http.MethodGet, path, nil, &out); err != nil {
				return nil, fmt.Errorf("load remote sync: %w", err)
			}
			targets = []remoteWebhookTarget{out.Data}
		} else {
			var out types.ApiResponse[[]remoteWebhookTarget]
			if err := s.environmentService.ProxyJSONRequest(ctx, envID, http.MethodGet, path, nil, &out); err != nil {
				return nil, fmt.Errorf("list remote webhook targets: %w", err)
			}
			targets = out.Data
		}
	} else {
		q := s.db.WithContext(ctx).Order("id")
		if len(ids) > 0 {
			q = q.Where("id IN ?", ids)
		}
		if wh.TargetType == WebhookTargetTypeProject {
			q = q.Model(&projectInternal.Project{}).Select("id", "name")
		} else {
			q = q.Table(projectInternal.GitOpsSync{}.TableName()).Where("environment_id = ?", envID)
			if wh.Targets.SkipDisabled {
				q = q.Preload("Repository", func(tx *gorm.DB) *gorm.DB { return tx.Select("id", "enabled") })
			}
		}
		if err := q.Find(&targets).Error; err != nil {
			return nil, fmt.Errorf("load webhook targets: %w", err)
		}
	}
	return slices.DeleteFunc(targets, func(target remoteWebhookTarget) bool {
		return target.ID == "" || (len(ids) > 0 && !slices.Contains(ids, target.ID)) ||
			(wh.Targets.RepositoryID != "" && target.RepositoryID != wh.Targets.RepositoryID)
	}), nil
}

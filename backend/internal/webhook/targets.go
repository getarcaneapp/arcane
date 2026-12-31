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

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

var errTargetScope = common.Classify(common.ErrValidation, errors.New("invalid webhook target mode, resource IDs or GitOps filters"))

func normalizeTargets(input types.Webhook) (string, types.WebhookTargets, error) {
	id := strings.TrimSpace(input.TargetID)
	branch, repositoryID := strings.TrimSpace(input.Branch), strings.TrimSpace(input.RepositoryID)
	if input.TargetType != WebhookTargetTypeGitOps && (repositoryID != "" || branch != "" || input.SkipDisabled || input.ChangedFilesOnly) {
		return "", types.WebhookTargets{}, errTargetScope
	}
	if input.TargetType != WebhookTargetTypeProject && input.TargetType != WebhookTargetTypeGitOps {
		if input.TargetMode != "" || len(input.ResourceIDs) != 0 {
			return "", types.WebhookTargets{}, errTargetScope
		}
		if input.TargetType == WebhookTargetTypeUpdater {
			return "", types.WebhookTargets{}, nil
		}
		if id == "" {
			return "", types.WebhookTargets{}, ErrWebhookMissingTarget
		}
		return id, types.WebhookTargets{}, nil
	}
	mode := cmp.Or(input.TargetMode, targetSelected)
	if (mode == targetRepository) != (repositoryID != "") {
		return "", types.WebhookTargets{}, errTargetScope
	}
	var ids []string
	switch mode {
	case targetAll, targetRepository:
		if id != "" || len(input.ResourceIDs) > 0 {
			return "", types.WebhookTargets{}, errTargetScope
		}
	case targetSelected:
		if len(input.ResourceIDs) == 0 {
			if id == "" {
				return "", types.WebhookTargets{}, ErrWebhookMissingTarget
			}
			ids = []string{id}
		} else {
			ids = slices.Clone(input.ResourceIDs)
		}
		for i, raw := range ids {
			value := strings.TrimSpace(raw)
			if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\") {
				return "", types.WebhookTargets{}, errTargetScope
			}
			ids[i] = value
		}
		slices.Sort(ids)
		ids = slices.Compact(ids)
		if id != "" && (len(ids) != 1 || ids[0] != id) {
			return "", types.WebhookTargets{}, errTargetScope
		}
		// Project transfer retargets the single ID without rewriting the selector.
		if len(ids) == 1 {
			id, ids = ids[0], nil
		}
	default:
		return "", types.WebhookTargets{}, errTargetScope
	}
	return id, types.WebhookTargets{ //exhaustruct:enforce
		TargetMode:       mode,
		ResourceIDs:      ids,
		RepositoryID:     repositoryID,
		Branch:           branch,
		SkipDisabled:     input.SkipDisabled,
		ChangedFilesOnly: input.ChangedFilesOnly,
	}, nil
}

func (wh *Webhook) targetConfig() types.WebhookTargets {
	if wh.TargetID == "" || (wh.TargetType != WebhookTargetTypeProject && wh.TargetType != WebhookTargetTypeGitOps) {
		return wh.Targets
	}
	return types.WebhookTargets{ //exhaustruct:enforce
		TargetMode:       targetSelected,
		ResourceIDs:      []string{wh.TargetID},
		RepositoryID:     wh.Targets.RepositoryID,
		Branch:           wh.Targets.Branch,
		SkipDisabled:     wh.Targets.SkipDisabled,
		ChangedFilesOnly: wh.Targets.ChangedFilesOnly,
	}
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
		exists, err := s.db.WebhookRepositoryExists(ctx, cfg.RepositoryID)
		if err != nil {
			return fmt.Errorf("check git repository: %w", err)
		}
		if !exists {
			return common.Classify(common.ErrNotFound, errors.New("git repository not found"))
		}
	}
	targets, err := s.listTargets(ctx, wh, cfg.ResourceIDs)
	if err != nil {
		return err
	}
	if cfg.TargetMode == targetSelected && len(targets) != len(cfg.ResourceIDs) {
		return common.Classify(common.ErrNotFound, errors.New("webhook target not found on this agent"))
	}
	for _, target := range targets {
		if cfg.TargetMode != targetSelected && target.ParentSyncID != nil {
			continue
		}
		if authErr := wh.authorizeTarget(ps, target); authErr != nil {
			return authErr
		}
	}
	return nil
}

func (s *WebhookService) authorizeExecution(ctx context.Context, wh *Webhook, target remoteWebhookTarget) error {
	if wh.UserID == "" {
		// Pre-migration tokens only grant their original, fixed target.
		if wh.Targets.TargetMode != "" && (wh.Targets.TargetMode != targetSelected || wh.TargetID != target.ID) {
			return ErrWebhookForbidden
		}
		return nil
	}
	var ps *authz.PermissionSet
	if envID, ok := strings.CutPrefix(wh.UserID, "environment:"); ok {
		if envID == "" || envID != wh.EnvironmentID || wh.ApiKeyID == "" {
			return ErrWebhookForbidden
		}
		env, err := s.environmentService.GetEnvironmentByID(ctx, envID)
		if err != nil {
			return err
		}
		token := kit.FromPtr(env.AccessToken)
		if !env.Enabled || token == "" || kit.SHA256Hex(token) != wh.ApiKeyID {
			return ErrWebhookForbidden
		}
		ps = authz.EnvironmentPermissionSet(envID)
	} else {
		var err error
		ps, err = s.roles.ResolveExecutionPermissions(ctx, wh.UserID, wh.ApiKeyID)
		if err != nil {
			return err
		}
	}
	if wh.Targets.TargetMode == "" {
		return authorizeWebhookAction(ps, wh.TargetType, wh.ActionType, wh.EnvironmentID)
	}
	return wh.authorizeTarget(ps, target)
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
	filter := kit.Ternary(len(ids) > 0, database.IDs(ids), nil)
	envID := cmp.Or(wh.EnvironmentID, types.LocalDockerEnvironmentID)
	switch {
	case envID != types.LocalDockerEnvironmentID:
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
	case wh.TargetType == WebhookTargetTypeProject:
		projects, err := s.db.ListWebhookProjects(ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("load webhook targets: %w", err)
		}
		targets = make([]remoteWebhookTarget, len(projects))
		for i, project := range projects {
			targets[i] = remoteWebhookTarget{ID: project.ID, Name: project.Name}
		}
	default:
		syncs, err := s.db.ListWebhookSyncs(ctx, database.ListWebhookSyncsParams{
			EnvironmentID:  envID,
			Ids:            filter,
			WithRepository: wh.Targets.SkipDisabled,
		})
		if err != nil {
			return nil, fmt.Errorf("load webhook targets: %w", err)
		}
		targets = make([]remoteWebhookTarget, len(syncs))
		for i, sync := range syncs {
			targets[i] = remoteWebhookTarget{
				ID:           sync.ID,
				Name:         sync.Name,
				ProjectID:    sync.ProjectID,
				ParentSyncID: sync.ParentSyncID,
				RepositoryID: sync.RepositoryID,
				Branch:       sync.Branch,
				Mode:         sync.Mode,
				AutoSync:     sync.AutoSync,
			}
			if sync.RepositoryEnabled != nil {
				targets[i].Repository = &types.GitRepository{ID: sync.RepositoryID, Enabled: *sync.RepositoryEnabled}
			}
		}
	}
	return slices.DeleteFunc(targets, func(target remoteWebhookTarget) bool {
		return target.ID == "" || (len(ids) > 0 && !slices.Contains(ids, target.ID)) ||
			(wh.Targets.RepositoryID != "" && target.RepositoryID != wh.Targets.RepositoryID)
	}), nil
}

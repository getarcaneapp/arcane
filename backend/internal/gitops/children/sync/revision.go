package sync

import (
	"context"
	"net/url"
	"path"
	"slices"
	"strings"

	goGit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"

	kit "kit.getarcane.app"

	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

// Compare both sides of renames. Missing history (including a shallow boundary) means run normally.
func unaffected(ctx context.Context, repo *goGit.Repository, current *object.Commit, sync *projectInternal.GitOpsSync) bool {
	previous, ok := plumbing.FromHex(kit.FromPtr(sync.LastSyncCommit))
	if !ok || sync.PendingRedeploy || kit.FromPtr(sync.LastSyncStatus) != "success" {
		return false
	}
	if previous == current.Hash {
		return true
	}
	// The stacks of a discovery sync each compare their own files.
	if sync.Mode == types.GitOpsSyncModeDiscover {
		return false
	}
	base, err := repo.CommitObject(previous)
	if err != nil {
		return false
	}
	before, err := base.Tree()
	if err != nil {
		return false
	}
	after, err := current.Tree()
	if err != nil {
		return false
	}
	changes, err := object.DiffTreeWithOptions(ctx, before, after, nil)
	if err != nil {
		return false
	}
	dir := path.Dir(sync.ComposePath)
	for _, change := range changes {
		for _, name := range []string{change.From.Name, change.To.Name} {
			if name == "" {
				continue
			}
			if name == path.Clean(sync.ComposePath) || name == path.Clean(sync.ComposeOverridePath) || name == path.Join(dir, ".env") {
				return false
			}
			if sync.SyncDirectory && (dir == "." || strings.HasPrefix(name, dir+"/")) {
				return false
			}
			if sync.ComposeOverridePath == "" && path.Dir(name) == dir && slices.Contains(projects.ComposeOverrideFileCandidates, path.Base(name)) {
				return false
			}
		}
	}
	return true
}

// RedeploysUnchanged reports whether a direct run (button or webhook) redeploys without a Git change, to refresh a mutable image tag.
func RedeploysUnchanged(ctx context.Context, sync *projectInternal.GitOpsSync) bool {
	run, hasRun := jobcontext.Run(ctx)
	return sync.EffectiveRedeployPolicy() == types.GitOpsRedeployPolicyAlways && (!hasRun || run.Trigger == "manual" || (run.JobID == "" && run.Trigger == ""))
}

func (source *preparedSyncSource) deployment(sync *projectInternal.GitOpsSync, result *types.NotificationDispatchDeployment) *types.NotificationDispatchDeployment {
	if result == nil || sync.Repository == nil {
		return nil
	}
	var link string
	raw := sync.Repository.URL
	if !strings.Contains(raw, "://") {
		if _, hostPath, ok := strings.Cut(raw, "@"); ok {
			raw = strings.Replace(hostPath, ":", "/", 1)
		}
		raw = "https://" + raw
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" && source.commitHash != "" {
		route := "commit"
		switch {
		case sync.Repository.Provider == "gitlab" || u.Hostname() == "gitlab.com":
			route = "-/commit"
		case sync.Repository.Provider == "bitbucket" || u.Hostname() == "bitbucket.org":
			route = "commits"
		}
		web := url.URL{
			Scheme: kit.Ternary(u.Scheme == "http", "http", "https"),
			Host:   u.Host,
			Path:   strings.TrimSuffix(u.Path, ".git"),
		}
		link = web.JoinPath(route, source.commitHash).String()
	}
	return &types.NotificationDispatchDeployment{ //exhaustruct:enforce
		Project:         result.Project,
		Source:          "Git Sync",
		ChangedServices: result.ChangedServices,
		Elapsed:         result.Elapsed,
		Failure:         result.Failure,
		Revision: &types.DeploymentRevision{ //exhaustruct:enforce
			Repository:     sync.Repository.Name,
			Branch:         sync.Branch,
			PreviousCommit: kit.FromPtr(sync.LastSyncCommit),
			Commit:         source.commitHash,
			Message:        source.commitMessage,
			Link:           link,
		},
	}
}

package plugin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

const localRemoval = "local"

func (s *Service) uninstall(ctx context.Context, in uninstallInput) ([]types.EnvironmentSyncStatus, error) {
	s.fleetMu.Lock()
	defer s.fleetMu.Unlock()
	id := in.PluginID
	if !plugin.ValidID.MatchString(id) {
		return nil, errUnavailable
	}
	item := s.lookup(id)
	if item.info.Distributed != in.Distributed || (in.Distributed && in.EnvironmentID != types.LocalDockerEnvironmentID) {
		return nil, common.Classify(common.ErrConflict, errors.New("distribution changed, review the plugin on the manager"))
	}
	if !in.Distributed {
		var err error
		switch {
		case in.EnvironmentID != types.LocalDockerEnvironmentID:
			err = s.removeRemote(ctx, in.EnvironmentID, id, localRemoval)
		case item.info.ID == "":
			return nil, errUnavailable
		default:
			err = s.removeLocal(ctx, id, []string{localRemoval}, pendingRemoval{})
		}
		if err != nil {
			return nil, err
		}
		return []types.EnvironmentSyncStatus{{EnvironmentID: in.EnvironmentID, Status: "synced"}}, nil
	}
	agents, listErr := s.deps.Environments.ListEnabledRemoteEnvironmentIDs(ctx)
	if listErr != nil {
		return nil, listErr
	}
	environments, listErr := s.deps.Environments.ListVisibleEnvironments(ctx)
	if listErr != nil {
		return nil, listErr
	}
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return nil, err
	}
	// An offline agent may still have an earlier release of this plugin.
	prior := doc.PendingRemovals[id]
	digest := strings.Join(append([]string{item.digest}, doc.Plugins[id].Replaces...), ",")
	if item.digest == "" {
		// Agents need the digest to recognize their copies.
		return nil, common.Classify(common.ErrConflict, errors.New("cannot read the plugin files on the manager, restore them and restart Arcane before uninstalling"))
	}
	previous := make(map[string]string)
	pendingAgents := slices.Clone(agents)
	for _, env := range environments {
		if env.ID != types.LocalDockerEnvironmentID && !slices.Contains(agents, env.ID) {
			pendingAgents = append(pendingAgents, env.ID)
		}
	}
	for _, agent := range prior.Agents {
		if !slices.Contains(pendingAgents, agent) {
			pendingAgents = append(pendingAgents, agent)
		}
		if old := prior.digestFor(agent); old != digest {
			previous[agent] = old
		}
	}
	removal := pendingRemoval{Digest: digest, Agents: pendingAgents, Previous: previous}
	if removeErr := s.removeLocal(ctx, id, []string{localRemoval}, removal); removeErr != nil {
		return nil, removeErr
	}
	return s.syncAgents(ctx, agents, func(envID string) error {
		return s.removeRemote(ctx, envID, id, removal.digestFor(envID))
	}), nil
}

func (s *Service) removeRemote(ctx context.Context, envID, id, digest string) error {
	if !plugin.ValidID.MatchString(id) || digest == "" {
		return errUnavailable
	}
	path := agentPlugins + "/" + id + "?digest=" + url.QueryEscape(digest)
	if err := s.deps.Environments.ProxyJSONRequest(ctx, envID, http.MethodDelete, path, nil, nil); err != nil {
		if statusErr, ok := errors.AsType[*agent.StatusError](err); !ok || statusErr.StatusCode != http.StatusConflict {
			return err
		}
	}
	if digest == localRemoval {
		return nil
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	return updateConfig(func(doc *document[yaml.Node]) {
		pending := doc.PendingRemovals[id]
		if pending.digestFor(envID) != digest {
			return
		}
		remaining := slices.DeleteFunc(pending.Agents, func(agent string) bool { return agent == envID })
		if len(remaining) == 0 {
			delete(doc.PendingRemovals, id)
		} else {
			delete(pending.Previous, envID)
			doc.PendingRemovals[id] = pendingRemoval{Digest: pending.Digest, Agents: remaining, Previous: pending.Previous}
		}
	})
}

func (s *Service) removeLocal(ctx context.Context, id string, digests []string, pending pendingRemoval) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if !plugin.ValidID.MatchString(id) {
		return errUnavailable
	}
	item := s.lookup(id)
	if item.info.ID == "" {
		return nil
	}
	// A delayed fleet removal must never delete a different package installed under the same ID.
	if !slices.Contains(digests, localRemoval) {
		_, statErr := os.Lstat(filepath.Join(directory, id))
		missing := errors.Is(statErr, fs.ErrNotExist)
		b, err := s.localBundle(id)
		switch {
		case missing, errors.Is(err, fs.ErrPermission):
			// Missing or unreadable files must not keep the loaded package running.
		case err != nil && b.fullDigest == "":
			return err
		case !slices.Contains(digests, b.digest()):
			return errDifferentPackage
		}
		// Without a directory or a loaded package, only settings are left to remove.
		if !slices.Contains(digests, item.digest) && (!missing || item.digest != "") {
			return errDifferentPackage
		}
	}
	if s.manager {
		if _, _, err := readConfig[yaml.Node](); err != nil {
			return err
		}
		if err := s.syncRoles(ctx, id, map[string][]string{}, false); err != nil {
			return fmt.Errorf("remove plugin roles: %w", err)
		}
	}
	if err := updateConfig(func(doc *document[yaml.Node]) {
		delete(doc.Plugins, id)
		if doc.SignInProvider == id {
			doc.SignInProvider = ""
		}
		if len(pending.Agents) > 0 {
			if doc.PendingRemovals == nil {
				doc.PendingRemovals = make(map[string]pendingRemoval)
			}
			doc.PendingRemovals[id] = pending
		}
	}); err != nil {
		return fmt.Errorf("save plugin settings: %w", err)
	}
	if s.manager {
		if err := s.deps.KV.Delete(ctx, rolesPrefix+id); err != nil {
			return fmt.Errorf("remove plugin role records: %w", err)
		}
	}
	if active := s.deps.Config.SignInProvider.Load(); active != nil && *active == id {
		s.deps.Config.SignInProvider.Store(nil)
	}
	s.mu.Lock()
	delete(s.plugins, id)
	s.mu.Unlock()
	delete(s.uploads, id)
	s.stopPlugin(ctx, item)
	if s.manager && len(item.rbac.Permissions) > 0 {
		s.deps.Roles.UnregisterPluginPermissions(id)
	}
	s.storageMu.Lock()
	stored, err := s.deps.KV.ListByPrefix(ctx, "plugin:"+id+":")
	for _, entry := range stored {
		err = errors.Join(err, s.deps.KV.Delete(ctx, entry.Key))
	}
	s.storageMu.Unlock()
	if err == nil {
		err = removeFiles(ctx, id)
	}
	if err != nil {
		s.mu.Lock()
		s.plugins[id] = installed{info: types.PluginInfo{ID: id, Name: id, Distributed: item.info.Distributed}, digest: item.digest}
		s.mu.Unlock()
		return fmt.Errorf("remove plugin files and stored data: %w", err)
	}
	return nil
}

// removeFiles moves the directory aside first, so a partial deletion cannot block a retry or a new install.
func removeFiles(ctx context.Context, id string) error {
	trash, err := os.MkdirTemp(directory, ".removed-*")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if renameErr := os.Rename(filepath.Join(directory, id), filepath.Join(trash, id)); renameErr != nil && !errors.Is(renameErr, fs.ErrNotExist) {
		_ = os.Remove(trash)
		return renameErr
	}
	if removeErr := os.RemoveAll(trash); removeErr != nil {
		slog.WarnContext(ctx, "Plugin files left behind after uninstall", "pluginId", id, "path", trash, "error", removeErr)
	}
	return nil
}

package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v4"

	"getarcane.dev/arcane/v3/internal/common"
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
			err = s.removeLocal(ctx, id, localRemoval, pendingRemoval{})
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
	var pkg delivery
	if err := json.Unmarshal(item.delivery, &pkg); err != nil {
		return nil, err
	}
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return nil, err
	}
	// An offline agent may still have an earlier release of this plugin.
	prior := doc.PendingRemovals[id]
	digest := fmt.Sprintf("%x", sha256.Sum256(pkg.Archive))
	previous := make(map[string]string)
	pendingAgents := slices.Clone(agents)
	for _, agent := range prior.Agents {
		if !slices.Contains(agents, agent) {
			pendingAgents = append(pendingAgents, agent)
		}
		if old := prior.digestFor(agent); old != digest {
			previous[agent] = old
		}
	}
	removal := pendingRemoval{Digest: digest, Agents: pendingAgents, Previous: previous}
	if removeErr := s.removeLocal(ctx, id, localRemoval, removal); removeErr != nil {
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
		return err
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

func (s *Service) removeLocal(ctx context.Context, id, digest string, pending pendingRemoval) error {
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
	if digest != localRemoval {
		b, err := localBundle(id)
		if err != nil {
			return err
		}
		archive, err := b.files.Archive()
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", sha256.Sum256(archive)) != digest {
			return common.Classify(common.ErrConflict, errors.New("agent has a different package with this ID"))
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
	if active := s.deps.Config.SignInProvider.Load(); active != nil && *active == id {
		s.deps.Config.SignInProvider.Store(nil)
	}
	s.mu.Lock()
	delete(s.plugins, id)
	s.mu.Unlock()
	s.stopPlugin(ctx, item)
	if s.manager && len(item.rbac.Permissions) > 0 {
		s.deps.Roles.UnregisterPluginPermissions(id)
	}
	if err := os.RemoveAll(filepath.Join(directory, id)); err != nil {
		s.mu.Lock()
		s.plugins[id] = installed{info: types.PluginInfo{ID: id, Name: id}}
		s.mu.Unlock()
		return fmt.Errorf("remove plugin files: %w", err)
	}
	return nil
}

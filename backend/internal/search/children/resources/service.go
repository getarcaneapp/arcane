package resources

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	// kind is one searchable resource type, served by its existing list route.
	kind struct {
		parse      func(jsontext.Value) (page, error)
		name       string
		path       string // list route below /api, or below /api/agents/{ids} unless global
		permission string
		sort       string
		global     bool // lives in the manager, not in an environment
		runtime    bool // swarm or podman only: environments without it are not failures
		clustered  bool // every manager of a swarm lists the same resources
		unfiltered bool // the list route has no search
	}

	page struct {
		results  []types.ResourceSearchResult
		failures []types.EnvironmentFailure
	}

	request struct {
		Scope        *httpx.EnvironmentScope
		Permissions  *authz.PermissionSet
		Query        string
		Environments []string
		Types        []string
		Limit        int
	}

	named struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		EnvironmentID string `json:"environmentId"`
	}

	namedWithStatus struct {
		named

		Status string `json:"status"`
	}

	namedWithDriver struct {
		named

		Driver string `json:"driver"`
	}
)

const (
	apiPrefix     = "/api"
	searchTimeout = 20 * time.Second
)

var kinds = []kind{
	{name: "container", path: "/containers", permission: authz.PermContainersList, sort: "name", parse: rows(func(row struct {
		ID            string   `json:"id"`
		State         string   `json:"state"`
		EnvironmentID string   `json:"environmentId"`
		Names         []string `json:"names"`
	},
	) types.ResourceSearchResult {
		name := row.ID
		if len(row.Names) > 0 {
			name = row.Names[0]
		}
		return types.ResourceSearchResult{ID: row.ID, Name: name, Detail: row.State, EnvironmentID: row.EnvironmentID}
	})},
	{name: "project", path: "/projects", permission: authz.PermProjectsList, sort: "name", parse: rows(namedStatus)},
	{name: "image", path: "/images", permission: authz.PermImagesList, sort: "repo", parse: rows(func(row struct {
		ID            string `json:"id"`
		Repo          string `json:"repo"`
		Tag           string `json:"tag"`
		EnvironmentID string `json:"environmentId"`
	},
	) types.ResourceSearchResult {
		name := ""
		if row.Repo != "" && row.Repo != "<none>" {
			name = row.Repo + ":" + row.Tag
		}
		return types.ResourceSearchResult{ID: row.ID, Name: name, EnvironmentID: row.EnvironmentID}
	})},
	{name: "image-build", path: "/images/builds", permission: authz.PermImagesList, sort: "createdAt", parse: rows(func(row struct {
		ID            string   `json:"id"`
		ContextDir    string   `json:"contextDir"`
		Status        string   `json:"status"`
		EnvironmentID string   `json:"environmentId"`
		Tags          []string `json:"tags"`
	},
	) types.ResourceSearchResult {
		name := row.ContextDir
		if len(row.Tags) > 0 {
			name = row.Tags[0]
		}
		return types.ResourceSearchResult{ID: row.ID, Name: name, Detail: row.Status, EnvironmentID: row.EnvironmentID}
	})},
	{name: "volume", path: "/volumes", permission: authz.PermVolumesList, sort: "name", parse: rows(namedDriver)},
	{name: "network", path: "/networks", permission: authz.PermNetworksList, sort: "name", parse: rows(namedDriver)},
	{name: "backup", path: "/backups/history", permission: authz.PermVolumesRead, sort: "createdAt", parse: rows(func(row struct {
		ID              string `json:"id"`
		Status          string `json:"status"`
		ResourceType    string `json:"resourceType"`
		ResourceName    string `json:"resourceName"`
		ResourceID      string `json:"resourceId"`
		CreatedAt       string `json:"createdAt"`
		EnvironmentID   string `json:"environmentId"`
		ResourceMissing bool   `json:"resourceMissing"`
	},
	) types.ResourceSearchResult {
		// A volume backup carries no resource ID; its volume is addressed by name.
		return types.ResourceSearchResult{
			ID:            row.ID,
			Name:          row.ResourceName,
			Detail:        row.Status,
			EnvironmentID: row.EnvironmentID,
			TargetType:    row.ResourceType,
			TargetID:      kit.Ternary(row.ResourceMissing, "", cmp.Or(row.ResourceID, row.ResourceName)),
			CreatedAt:     row.CreatedAt,
		}
	})},
	{name: "gitops-sync", path: "/gitops/syncs", permission: authz.PermGitOpsList, sort: "name", parse: rows(namedOnly)},
	{name: "webhook", path: "/webhooks", permission: authz.PermWebhooksList, parse: rows(namedOnly)},
	{name: "swarm-service", path: "/swarm/services", permission: authz.PermSwarmServicesList, sort: "name", runtime: true, clustered: true, parse: rows(namedOnly)},
	{name: "swarm-stack", path: "/swarm/stacks", permission: authz.PermSwarmStacksList, sort: "name", runtime: true, clustered: true, parse: rows(namedOnly)},
	{name: "swarm-node", path: "/swarm/nodes", permission: authz.PermSwarmNodesList, sort: "hostname", runtime: true, clustered: true, parse: rows(func(row struct {
		ID            string `json:"id"`
		Hostname      string `json:"hostname"`
		Role          string `json:"role"`
		EnvironmentID string `json:"environmentId"`
	},
	) types.ResourceSearchResult {
		return types.ResourceSearchResult{ID: row.ID, Name: row.Hostname, Detail: row.Role, EnvironmentID: row.EnvironmentID}
	})},
	{name: "swarm-config", path: "/swarm/configs", permission: authz.PermSwarmConfigsList, sort: "name", runtime: true, clustered: true, parse: rows(swarmKv)},
	{name: "swarm-secret", path: "/swarm/secrets", permission: authz.PermSwarmSecretsList, sort: "name", runtime: true, clustered: true, parse: rows(swarmKv)},
	{name: "podman-pod", path: "/podman/pods", permission: authz.PermPodmanPodsList, sort: "name", runtime: true, parse: rows(namedStatus)},
	{name: "podman-quadlet", path: "/podman/quadlets", permission: authz.PermPodmanQuadletsList, sort: "name", runtime: true, parse: rows(func(row namedWithStatus) types.ResourceSearchResult {
		return types.ResourceSearchResult{ID: row.Name, Name: row.Name, Detail: row.Status, EnvironmentID: row.EnvironmentID}
	})},
	{name: "podman-secret", path: "/podman/secrets", permission: authz.PermPodmanSecretsList, sort: "name", runtime: true, parse: rows(func(row struct {
		ID   string `json:"id"`
		Spec struct {
			Name string `json:"name"`
		} `json:"spec"`
		EnvironmentID string `json:"environmentId"`
	},
	) types.ResourceSearchResult {
		return types.ResourceSearchResult{ID: row.ID, Name: row.Spec.Name, EnvironmentID: row.EnvironmentID}
	})},
	{name: "template", path: "/templates", permission: authz.PermTemplatesList, global: true, parse: rows(namedOnly)},
	{name: "registry", path: "/registries", permission: authz.PermRegistriesList, global: true, parse: rows(func(row struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	},
	) types.ResourceSearchResult {
		return types.ResourceSearchResult{ID: row.ID, Name: row.URL}
	})},
	{name: "git-repository", path: "/gitops/repositories", permission: authz.PermGitReposList, global: true, parse: rows(namedOnly)},
	{name: "variable", path: "/variables", permission: authz.PermVariablesList, global: true, unfiltered: true, parse: rows(func(row struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	},
	) types.ResourceSearchResult {
		return types.ResourceSearchResult{ID: row.ID, Name: row.Key}
	})},
	{name: "agent", path: "/agents", permission: authz.PermEnvironmentsList, global: true, parse: rows(namedStatus)},
	{name: "s3-destination", path: "/backups/s3", permission: authz.PermS3DestinationsList, global: true, parse: rows(namedOnly)},
	{name: "user", path: "/users", permission: authz.PermUsersList, global: true, parse: rows(func(row struct {
		DisplayName *string `json:"displayName"`
		ID          string  `json:"id"`
		Username    string  `json:"username"`
	},
	) types.ResourceSearchResult {
		return types.ResourceSearchResult{ID: row.ID, Name: row.Username, Detail: kit.FromPtr(row.DisplayName)}
	})},
	{name: "group", path: "/groups", permission: authz.PermGroupsList, global: true, parse: rows(namedOnly)},
	{name: "role", path: "/roles", permission: authz.PermRolesList, global: true, parse: rows(namedOnly)},
	{name: "api-key", path: "/apikeys", permission: authz.PermApiKeysList, global: true, parse: rows(namedOnly)},
}

func namedOnly(row named) types.ResourceSearchResult {
	return types.ResourceSearchResult{ID: row.ID, Name: row.Name, EnvironmentID: row.EnvironmentID}
}

func namedStatus(row namedWithStatus) types.ResourceSearchResult {
	return types.ResourceSearchResult{ID: row.ID, Name: row.Name, Detail: row.Status, EnvironmentID: row.EnvironmentID}
}

func namedDriver(row namedWithDriver) types.ResourceSearchResult {
	return types.ResourceSearchResult{ID: row.ID, Name: row.Name, Detail: row.Driver, EnvironmentID: row.EnvironmentID}
}

func swarmKv(row struct {
	ID   string `json:"id"`
	Spec struct {
		Name string `json:"Name"`
	} `json:"spec"`
	EnvironmentID string `json:"environmentId"`
},
) types.ResourceSearchResult {
	return types.ResourceSearchResult{ID: row.ID, Name: row.Spec.Name, EnvironmentID: row.EnvironmentID}
}

func rows[T any](toResult func(T) types.ResourceSearchResult) func(jsontext.Value) (page, error) {
	return func(body jsontext.Value) (page, error) {
		var list struct {
			Data               []T                        `json:"data"`
			FailedEnvironments []types.EnvironmentFailure `json:"failedEnvironments"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return page{}, fmt.Errorf("invalid response: %w", err)
		}
		results := make([]types.ResourceSearchResult, 0, len(list.Data))
		for _, row := range list.Data {
			results = append(results, toResult(row))
		}
		return page{results: results, failures: list.FailedEnvironments}, nil
	}
}

// search runs each permitted kind's list route in-process as the caller, so every route keeps
// its own permission checks, resource filtering and environment fan-out.
func search(ctx context.Context, req request) ([]types.ResourceSearchResult, []types.EnvironmentFailure) {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()

	pages := make([]page, len(kinds))
	var group errgroup.Group
	group.SetLimit(httpx.EnvironmentConcurrency)
	for i, k := range kinds {
		if len(req.Types) > 0 && !slices.Contains(req.Types, k.name) {
			continue
		}
		group.Go(func() error {
			pages[i] = searchKind(ctx, req, k)
			return nil
		})
	}
	_ = group.Wait()

	var results []types.ResourceSearchResult
	var failures []types.EnvironmentFailure
	for _, found := range pages {
		results = append(results, found.results...)
		for _, failure := range found.failures {
			if !slices.ContainsFunc(failures, func(known types.EnvironmentFailure) bool {
				return known.Environment.ID == failure.Environment.ID
			}) {
				failures = append(failures, failure)
			}
		}
	}
	return results, failures
}

func searchKind(ctx context.Context, req request, k kind) page {
	var environments []string
	if k.global {
		if !req.Permissions.Allows(k.permission, "") {
			return page{}
		}
	} else {
		for _, id := range req.Environments {
			if req.Permissions.AllowsRoute(k.permission, id) {
				environments = append(environments, id)
			}
		}
		if len(environments) == 0 {
			return page{}
		}
	}

	found, err := listKind(ctx, req, k, environments)
	switch {
	case k.runtime:
		return page{results: found.results}
	case err != nil && k.global:
		slog.WarnContext(ctx, "resource search could not list a resource type", "type", k.name, "error", err)
		return page{}
	case err != nil:
		failures := make([]types.EnvironmentFailure, 0, len(environments))
		for _, id := range environments {
			failures = append(failures, types.EnvironmentFailure{
				Environment: types.EnvironmentRef{ID: id, Name: id},
				Message:     err.Error(),
			})
		}
		return page{failures: failures}
	}
	return found
}

func listKind(ctx context.Context, req request, k kind, environments []string) (found page, err error) {
	defer concurrency.RecoverToError(&err, "resource search worker", "type", k.name)

	query := url.Values{}
	if !k.unfiltered {
		query = url.Values{"search": {req.Query}, "start": {"0"}, "limit": {strconv.Itoa(req.Limit)}}
	}
	if k.sort != "" {
		// Aggregated lists only limit each environment's response when a sort is given.
		query.Set("sort", k.sort)
		query.Set("order", kit.Ternary(k.sort == "createdAt", "desc", "asc"))
	}
	path := apiPrefix + k.path
	if !k.global {
		escaped := make([]string, 0, len(environments))
		for _, id := range environments {
			escaped = append(escaped, url.PathEscape(id))
		}
		path = apiPrefix + "/agents/" + strings.Join(escaped, ",") + k.path
	}
	target, err := url.Parse(path + "?" + query.Encode())
	if err != nil {
		return page{}, fmt.Errorf("invalid search path: %w", err)
	}

	body, err := httpx.DispatchRequest[jsontext.Value](ctx, req.Scope, target)
	if err != nil {
		return page{}, err
	}
	listed, err := k.parse(body)
	if err != nil {
		return page{}, err
	}

	// A single-environment list does not tag its rows.
	untagged := ""
	if !k.global {
		untagged = environments[0]
	}
	needle := strings.ToLower(req.Query)
	seen := map[string]struct{}{}
	results := make([]types.ResourceSearchResult, 0, min(len(listed.results), req.Limit))
	for _, result := range listed.results {
		_, duplicate := seen[result.ID]
		seen[result.ID] = struct{}{}
		if len(results) == req.Limit || k.clustered && duplicate ||
			k.unfiltered && !strings.Contains(strings.ToLower(result.Name), needle) {
			continue
		}
		results = append(results, types.ResourceSearchResult{ //exhaustruct:enforce
			Type:          k.name,
			ID:            result.ID,
			Name:          result.Name,
			Detail:        result.Detail,
			EnvironmentID: cmp.Or(result.EnvironmentID, untagged),
			TargetType:    result.TargetType,
			TargetID:      result.TargetID,
			CreatedAt:     result.CreatedAt,
		})
	}
	return page{results: results, failures: listed.failures}, nil
}

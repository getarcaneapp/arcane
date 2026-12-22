package swarm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/types/v3"
)

type (
	staleManagedResource struct {
		ID   string
		Name string
	}
)

const (
	// Swarm tears tasks down asynchronously, so a config, secret, or network can
	// stay referenced for a short window after the owning services are removed.
	staleSwarmResourceRemoveAttempts = 5
)

var staleSwarmResourceRemoveBackoff = concurrency.Backoff{Base: 500 * time.Millisecond}

func cleanupStackResources(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	stackName string,
	configMetaByKey map[string]resourceMeta,
	secretMetaByKey map[string]resourceMeta,
) error {
	for _, target := range []struct {
		meta    map[string]resourceMeta
		adapter fileResourceAdapter
	}{
		{meta: configMetaByKey, adapter: configFileResourceAdapter(dockerClient)},
		{meta: secretMetaByKey, adapter: secretFileResourceAdapter(dockerClient)},
	} {
		desiredNames := make(map[string]struct{}, len(target.meta))
		for _, meta := range target.meta {
			desiredNames[meta.Name] = struct{}{}
		}
		if err := cleanupStaleManagedResources(ctx, stackName, desiredNames, target.adapter, true, true); err != nil {
			return err
		}
	}

	return nil
}

func collectStaleManagedResources[T any](items []T, convert func(T) staleManagedResource) []staleManagedResource {
	resources := make([]staleManagedResource, 0, len(items))
	for _, item := range items {
		resources = append(resources, convert(item))
	}
	return resources
}

func cleanupStaleManagedResources(
	ctx context.Context,
	stackName string,
	desiredNames map[string]struct{},
	adapter fileResourceAdapter,
	managedOnly bool,
	tolerateInUse bool,
) error {
	resourceTypeLabels := []string{""}
	if managedOnly {
		resourceTypeLabels = []string{resourceTypeLabel, legacyResourceTypeLabel}
	}

	var resources []staleManagedResource
	seenResourceIDs := make(map[string]struct{})
	for _, typeLabel := range resourceTypeLabels {
		filters := make(mobyClient.Filters)
		filters.Add("label", fmt.Sprintf("%s=%s", types.SwarmStackNamespaceLabel, stackName))
		if typeLabel != "" {
			filters.Add("label", typeLabel+"="+adapter.ResourceType)
		}

		listedResources, err := adapter.List(ctx, filters)
		if err != nil {
			return err
		}
		for _, resource := range listedResources {
			if _, seen := seenResourceIDs[resource.ID]; seen {
				continue
			}
			seenResourceIDs[resource.ID] = struct{}{}
			resources = append(resources, resource)
		}
	}

	for _, resource := range resources {
		if _, ok := desiredNames[resource.Name]; ok {
			continue
		}
		if err := removeStaleSwarmResource(ctx, tolerateInUse, func(ctx context.Context) error {
			return adapter.Remove(ctx, resource.ID)
		}); err != nil {
			return fmt.Errorf("failed to remove stale stack %s %s: %w", adapter.ResourceType, resource.Name, err)
		}
	}

	return nil
}

func removeStaleSwarmResource(ctx context.Context, tolerateInUse bool, remove func(context.Context) error) error {
	attempts := kit.Ternary(tolerateInUse, 1, staleSwarmResourceRemoveAttempts)

	var err error
	for attempt := range attempts {
		err = remove(ctx)
		if err == nil || cerrdefs.IsNotFound(err) {
			return nil
		}
		if !isStaleSwarmResourceStillInUse(err) {
			return err
		}
		if attempt == attempts-1 {
			break
		}
		if sleepErr := staleSwarmResourceRemoveBackoff.Sleep(ctx, attempt); sleepErr != nil {
			return errors.Join(sleepErr, err)
		}
	}

	return kit.Ternary(tolerateInUse, nil, err)
}

func RemoveStackResources(ctx context.Context, dockerClient *mobyClient.Client, stackName string) error {
	stackName = strings.TrimSpace(stackName)
	if stackName == "" {
		return invalidStackError(errors.New("stack name is required"))
	}

	emptyDesiredSet := map[string]struct{}{}
	if err := cleanupStaleManagedResources(ctx, stackName, emptyDesiredSet, configFileResourceAdapter(dockerClient), false, false); err != nil {
		return err
	}
	if err := cleanupStaleManagedResources(ctx, stackName, emptyDesiredSet, secretFileResourceAdapter(dockerClient), false, false); err != nil {
		return err
	}

	filters := make(mobyClient.Filters).Add("label", fmt.Sprintf("%s=%s", types.SwarmStackNamespaceLabel, stackName))
	networksResult, err := dockerClient.NetworkList(ctx, mobyClient.NetworkListOptions{Filters: filters})
	if err != nil {
		return fmt.Errorf("failed to list stack networks: %w", err)
	}
	networks := networksResult.Items
	slices.SortFunc(networks, func(a, b mobyNetwork.Summary) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, stackNetwork := range networks {
		if stackNetwork.Ingress {
			continue
		}
		if removeStaleSwarmResourceErr := removeStaleSwarmResource(ctx, false, func(ctx context.Context) error {
			_, networkRemoveErr := dockerClient.NetworkRemove(ctx, stackNetwork.ID, mobyClient.NetworkRemoveOptions{})
			return networkRemoveErr
		}); removeStaleSwarmResourceErr != nil {
			return fmt.Errorf("failed to remove stack network %s: %w", stackNetwork.Name, removeStaleSwarmResourceErr)
		}
	}

	return nil
}

func isStaleSwarmResourceStillInUse(err error) bool {
	if cerrdefs.IsConflict(err) {
		return true
	}

	message := strings.ToLower(err.Error())
	return strings.Contains(message, "in use")
}

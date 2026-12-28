package swarm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	cerrdefs "github.com/containerd/errdefs"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
)

type (
	resourceMeta struct {
		ID   string
		Name string
	}

	managedFileResourceSpec struct {
		Labels         map[string]string
		DriverOpts     map[string]string
		Name           string
		Driver         string
		TemplateDriver string
		Data           []byte
	}

	plannedFileResource struct {
		Meta       resourceMeta
		BaseName   string
		Hash       string
		Missing    string
		Config     composeTypes.FileObjectConfig
		Labels     map[string]string
		Data       []byte
		IsExternal bool
	}

	fileResourceAdapter struct {
		Inspect      func(context.Context, string) (resourceMeta, error)
		Create       func(context.Context, managedFileResourceSpec) (resourceMeta, error)
		List         func(context.Context, mobyClient.Filters) ([]staleManagedResource, error)
		Remove       func(context.Context, string) error
		ResourceType string
	}
)

func planResourceNames[T any](resources map[string]T, ns namespace, nameOf func(T) string) map[string]string {
	result := make(map[string]string, len(resources))
	for key, config := range resources {
		result[key] = ns.Resolve(key, nameOf(config))
	}
	return result
}

func planManagedFileResources[T composeTypes.ConfigObjConfig | composeTypes.SecretConfig](
	ctx context.Context,
	resources map[string]T,
	ns namespace,
	workingDir string,
	environment composeTypes.Mapping,
	resourceType string,
	allowMissing bool,
) (map[string]plannedFileResource, error) {
	result := make(map[string]plannedFileResource, len(resources))
	for _, key := range slices.Sorted(maps.Keys(resources)) {
		resource := composeTypes.FileObjectConfig(resources[key])
		baseName := ns.Resolve(key, resource.Name)
		if resource.External {
			result[key] = plannedFileResource{
				Meta:       resourceMeta{Name: baseName},
				BaseName:   baseName,
				Config:     resource,
				Labels:     resource.Labels,
				IsExternal: true,
			}
			continue
		}
		if resourceType == "config" && resource.Driver != "" {
			return nil, fmt.Errorf("config driver %q is not supported by the Docker swarm API", resource.Driver)
		}

		var data []byte
		if resource.Driver == "" {
			resolvedData, err := resolveFileObjectContent(ctx, resource, workingDir, environment)
			if allowMissing && errors.Is(err, fs.ErrNotExist) {
				result[key] = plannedFileResource{
					Meta:     resourceMeta{Name: baseName},
					BaseName: baseName,
					Config:   resource,
					Labels:   resource.Labels,
					Missing: fmt.Sprintf("%s %s: %s is not saved with the stack; a deploy needs it and adds a hash of its content to the name",
						resourceType, baseName, strings.TrimPrefix(resource.File, workingDir+"/")),
				}
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("failed to load %s %s: %w", resourceType, baseName, err)
			}
			data = resolvedData
		}
		hash := hashManagedFileResource(resource, data)
		result[key] = plannedFileResource{
			Meta:     resourceMeta{Name: managedResourceName(baseName, hash)},
			BaseName: baseName,
			Hash:     hash,
			Config:   resource,
			Labels:   resource.Labels,
			Data:     data,
		}
	}
	return result, nil
}

func ensureSwarmNetworks(ctx context.Context, dockerClient *mobyClient.Client, project *composeTypes.Project, ns namespace, stackLabels map[string]string) (map[string]string, error) {
	result := planResourceNames(project.Networks, ns, func(c composeTypes.NetworkConfig) string { return c.Name })
	for _, key := range slices.Sorted(maps.Keys(project.Networks)) {
		cfg := project.Networks[key]
		networkName := result[key]

		if cfg.External {
			if networkName == "bridge" || networkName == "host" || networkName == "none" {
				continue
			}
			inspected, err := dockerClient.NetworkInspect(ctx, networkName, mobyClient.NetworkInspectOptions{Scope: "swarm"})
			if err != nil {
				return nil, invalidStackError(fmt.Errorf("external network %s is unavailable: %w", networkName, err))
			}
			if inspected.Network.Scope != "swarm" {
				return nil, invalidStackError(fmt.Errorf("external network %q has scope %q, expected swarm", networkName, inspected.Network.Scope))
			}
			continue
		}

		_, err := dockerClient.NetworkInspect(ctx, networkName, mobyClient.NetworkInspectOptions{Scope: "swarm"})
		if err == nil {
			continue
		}
		if !cerrdefs.IsNotFound(err) {
			return nil, fmt.Errorf("failed to inspect network %s: %w", networkName, err)
		}

		driver := cmp.Or(strings.TrimSpace(cfg.Driver), "overlay")

		labels := mergeLabels(cfg.Labels, stackLabels)
		createOpts := mobyClient.NetworkCreateOptions{
			Driver:     driver,
			Scope:      "swarm",
			EnableIPv4: cfg.EnableIPv4,
			EnableIPv6: cfg.EnableIPv6,
			Internal:   cfg.Internal,
			Attachable: cfg.Attachable,
			Options:    cfg.DriverOpts,
			Labels:     labels,
			IPAM:       convertIPAM(cfg.Ipam),
		}

		if _, networkCreateErr := dockerClient.NetworkCreate(ctx, networkName, createOpts); networkCreateErr != nil {
			return nil, fmt.Errorf("failed to create network %s: %w", networkName, networkCreateErr)
		}
	}

	return result, nil
}

func ensureSwarmVolumes(ctx context.Context, dockerClient *mobyClient.Client, project *composeTypes.Project, ns namespace, stackLabels map[string]string) error {
	volumeNameByKey := planResourceNames(project.Volumes, ns, func(c composeTypes.VolumeConfig) string { return c.Name })
	for _, key := range slices.Sorted(maps.Keys(project.Volumes)) {
		cfg := project.Volumes[key]
		if cfg.External {
			continue
		}
		if cfg.Driver == "" && len(cfg.DriverOpts) == 0 {
			continue
		}

		name := volumeNameByKey[key]

		// If the volume already exists, leave it as-is to avoid disrupting
		// running services that may be attached to it.
		if _, err := dockerClient.VolumeInspect(ctx, name, mobyClient.VolumeInspectOptions{}); err == nil {
			continue
		} else if !cerrdefs.IsNotFound(err) {
			return fmt.Errorf("failed to inspect volume %s: %w", name, err)
		}

		driver := cmp.Or(cfg.Driver, "local")
		labels := mergeLabels(cfg.Labels, stackLabels)
		if _, err := dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{
			Name:       name,
			Driver:     driver,
			DriverOpts: cfg.DriverOpts,
			Labels:     labels,
		}); err != nil {
			return fmt.Errorf("failed to create volume %s: %w", name, err)
		}
	}
	return nil
}

func configFileResourceAdapter(dockerClient *mobyClient.Client) fileResourceAdapter {
	return fileResourceAdapter{
		ResourceType: "config",
		Inspect: func(ctx context.Context, name string) (resourceMeta, error) {
			configResult, err := dockerClient.ConfigInspect(ctx, name, mobyClient.ConfigInspectOptions{})
			if err != nil {
				return resourceMeta{}, err
			}
			config := configResult.Config
			return resourceMeta{ID: config.ID, Name: config.Spec.Name}, nil
		},
		Create: func(ctx context.Context, resource managedFileResourceSpec) (resourceMeta, error) {
			spec := mobySwarm.ConfigSpec{
				Name:       resource.Name,
				Labels:     resource.Labels,
				Data:       resource.Data,
				Templating: kit.Ternary(resource.TemplateDriver != "", &mobySwarm.Driver{Name: resource.TemplateDriver}, nil),
			}
			response, err := dockerClient.ConfigCreate(ctx, mobyClient.ConfigCreateOptions{Spec: spec})
			if err != nil {
				return resourceMeta{}, fmt.Errorf("failed to create config %s: %w", resource.Name, err)
			}
			return resourceMeta{ID: response.ID, Name: resource.Name}, nil
		},
		List: func(ctx context.Context, filters mobyClient.Filters) ([]staleManagedResource, error) {
			configsResult, err := dockerClient.ConfigList(ctx, mobyClient.ConfigListOptions{Filters: filters})
			if err != nil {
				return nil, fmt.Errorf("failed to list stack configs: %w", err)
			}
			return collectStaleManagedResources(configsResult.Items, func(cfg mobySwarm.Config) staleManagedResource {
				return staleManagedResource{ID: cfg.ID, Name: cfg.Spec.Name}
			}), nil
		},
		Remove: func(ctx context.Context, id string) error {
			_, err := dockerClient.ConfigRemove(ctx, id, mobyClient.ConfigRemoveOptions{})
			return err
		},
	}
}

func secretFileResourceAdapter(dockerClient *mobyClient.Client) fileResourceAdapter {
	return fileResourceAdapter{
		ResourceType: "secret",
		Inspect: func(ctx context.Context, name string) (resourceMeta, error) {
			secretResult, err := dockerClient.SecretInspect(ctx, name, mobyClient.SecretInspectOptions{})
			if err != nil {
				return resourceMeta{}, err
			}
			secret := secretResult.Secret
			return resourceMeta{ID: secret.ID, Name: secret.Spec.Name}, nil
		},
		Create: func(ctx context.Context, resource managedFileResourceSpec) (resourceMeta, error) {
			spec := mobySwarm.SecretSpec{
				Name:       resource.Name,
				Labels:     resource.Labels,
				Data:       resource.Data,
				Driver:     kit.Ternary(resource.Driver != "", &mobySwarm.Driver{Name: resource.Driver, Options: resource.DriverOpts}, nil),
				Templating: kit.Ternary(resource.TemplateDriver != "", &mobySwarm.Driver{Name: resource.TemplateDriver}, nil),
			}
			response, err := dockerClient.SecretCreate(ctx, mobyClient.SecretCreateOptions{Spec: spec})
			if err != nil {
				return resourceMeta{}, fmt.Errorf("failed to create secret %s: %w", resource.Name, err)
			}
			return resourceMeta{ID: response.ID, Name: resource.Name}, nil
		},
		List: func(ctx context.Context, filters mobyClient.Filters) ([]staleManagedResource, error) {
			secretsResult, err := dockerClient.SecretList(ctx, mobyClient.SecretListOptions{Filters: filters})
			if err != nil {
				return nil, fmt.Errorf("failed to list stack secrets: %w", err)
			}
			return collectStaleManagedResources(secretsResult.Items, func(secret mobySwarm.Secret) staleManagedResource {
				return staleManagedResource{ID: secret.ID, Name: secret.Spec.Name}
			}), nil
		},
		Remove: func(ctx context.Context, id string) error {
			_, err := dockerClient.SecretRemove(ctx, id, mobyClient.SecretRemoveOptions{})
			return err
		},
	}
}

func ensurePlannedFileResources(
	ctx context.Context,
	plans map[string]plannedFileResource,
	stackLabels map[string]string,
	adapter fileResourceAdapter,
) (map[string]resourceMeta, error) {
	result := make(map[string]resourceMeta, len(plans))
	for _, key := range slices.Sorted(maps.Keys(plans)) {
		plan := plans[key]
		if plan.IsExternal {
			meta, err := adapter.Inspect(ctx, plan.Meta.Name)
			if err != nil {
				return nil, invalidStackError(fmt.Errorf("external %s %s is unavailable: %w", adapter.ResourceType,
					plan.Meta.Name, err),
				)
			}
			result[key] = meta
			continue
		}

		meta, err := ensureManagedFileResource(ctx, plan, stackLabels, adapter)
		if err != nil {
			return nil, err
		}
		result[key] = meta
	}
	return result, nil
}

func ensureManagedFileResource(
	ctx context.Context,
	plan plannedFileResource,
	stackLabels map[string]string,
	adapter fileResourceAdapter,
) (resourceMeta, error) {
	if meta, err := adapter.Inspect(ctx, plan.Meta.Name); err == nil {
		return meta, nil
	} else if !cerrdefs.IsNotFound(err) {
		return resourceMeta{}, fmt.Errorf("failed to inspect %s %s: %w", adapter.ResourceType, plan.Meta.Name, err)
	}

	resourceLabels := mergeLabels(plan.Labels, stackLabels)
	resourceLabels[resourceTypeLabel] = adapter.ResourceType
	resourceLabels[resourceNameLabel] = plan.BaseName
	resourceLabels[resourceHashLabel] = plan.Hash
	return adapter.Create(ctx, managedFileResourceSpec{
		Name:           plan.Meta.Name,
		Labels:         resourceLabels,
		Data:           plan.Data,
		Driver:         plan.Config.Driver,
		DriverOpts:     plan.Config.DriverOpts,
		TemplateDriver: plan.Config.TemplateDriver,
	})
}

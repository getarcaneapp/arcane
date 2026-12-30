package swarm

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/distribution/reference"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	StackDeployOptions struct {
		RegistryAuthForImage func(context.Context, string) (string, error)
		PathMapper           *projects.PathMapper
		Name                 string
		ComposeContent       string
		OverrideContent      string
		EnvContent           string
		ResolveImage         string
		WorkingDir           string
		ProjectsDirectory    string
		WithRegistryAuth     bool
		Prune                bool
	}
)

func DeployStack(ctx context.Context, dockerClient *mobyClient.Client, opts StackDeployOptions) (*composeTypes.Project, error) {
	stackName := strings.TrimSpace(opts.Name)
	if err := ValidateStackName(stackName); err != nil {
		return nil, invalidStackError(err)
	}
	ns := namespace{name: stackName}
	resolveMode, err := NormalizeResolveImageMode(opts.ResolveImage)
	if err != nil {
		return nil, invalidStackError(err)
	}

	project, err := projects.LoadComposeProjectFromContent(ctx, types.ComposeContentOptions{
		ProjectName:       stackName,
		ComposeContent:    opts.ComposeContent,
		OverrideContent:   opts.OverrideContent,
		EnvContent:        opts.EnvContent,
		WorkingDir:        opts.WorkingDir,
		PathMapper:        opts.PathMapper,
		ProjectsDirectory: opts.ProjectsDirectory,
	})
	if err != nil {
		return nil, invalidStackError(err)
	}
	project.Name = cmp.Or(project.Name, stackName)

	stackLabels := map[string]string{types.SwarmStackNamespaceLabel: stackName}

	networkNameByKey, err := ensureSwarmNetworks(ctx, dockerClient, project, ns, stackLabels)
	if err != nil {
		return nil, err
	}

	if ensureSwarmVolumesErr := ensureSwarmVolumes(ctx, dockerClient, project, ns, stackLabels); ensureSwarmVolumesErr != nil {
		return nil, ensureSwarmVolumesErr
	}

	configPlans, err := planManagedFileResources(ctx, project.Configs, ns, project.WorkingDir, project.Environment, "config", false)
	if err != nil {
		return nil, invalidStackError(err)
	}
	configMetaByKey, err := ensurePlannedFileResources(
		ctx,
		configPlans,
		stackLabels,
		configFileResourceAdapter(dockerClient),
	)
	if err != nil {
		return nil, err
	}

	secretPlans, err := planManagedFileResources(ctx, project.Secrets, ns, project.WorkingDir, project.Environment, "secret", false)
	if err != nil {
		return nil, invalidStackError(err)
	}
	secretMetaByKey, err := ensurePlannedFileResources(
		ctx,
		secretPlans,
		stackLabels,
		secretFileResourceAdapter(dockerClient),
	)
	if err != nil {
		return nil, err
	}

	existingServices, err := listStackServices(ctx, dockerClient, stackName)
	if err != nil {
		return nil, err
	}

	desiredServices, err := reconcileStackServices(
		ctx,
		dockerClient,
		project,
		ns,
		stackLabels,
		networkNameByKey,
		configMetaByKey,
		secretMetaByKey,
		existingServices,
		opts,
		resolveMode,
	)
	if err != nil {
		return nil, err
	}

	if opts.Prune {
		for _, name := range slices.Sorted(maps.Keys(existingServices)) {
			svc := existingServices[name]
			if _, ok := desiredServices[name]; ok {
				continue
			}
			if _, serviceRemoveErr := dockerClient.ServiceRemove(ctx, svc.ID, mobyClient.ServiceRemoveOptions{}); serviceRemoveErr != nil {
				return nil, fmt.Errorf("failed to remove swarm service %s: %w", name, serviceRemoveErr)
			}
		}
	}

	if cleanupStackResourcesErr := cleanupStackResources(ctx, dockerClient, stackName, configMetaByKey, secretMetaByKey); cleanupStackResourcesErr != nil {
		return nil, cleanupStackResourcesErr
	}

	return project, nil
}

func reconcileStackServices(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	project *composeTypes.Project,
	ns namespace,
	stackLabels map[string]string,
	networkNameByKey map[string]string,
	configMetaByKey map[string]resourceMeta,
	secretMetaByKey map[string]resourceMeta,
	existingServices map[string]mobySwarm.Service,
	opts StackDeployOptions,
	resolveMode string,
) (map[string]struct{}, error) {
	desiredServices := map[string]struct{}{}

	for _, key := range slices.Sorted(maps.Keys(project.Services)) {
		service := project.Services[key]
		service.Name = cmp.Or(service.Name, key)
		spec, err := buildServiceSpec(service, ns, stackLabels, networkNameByKey, configMetaByKey, secretMetaByKey, project.Volumes)
		if err != nil {
			return nil, invalidStackError(fmt.Errorf("service %s: %w", service.Name, err))
		}
		desiredServices[spec.Name] = struct{}{}

		if existing, ok := existingServices[spec.Name]; ok {
			if updateSwarmServiceErr := updateSwarmService(ctx, dockerClient, existing, spec, opts.WithRegistryAuth, opts.RegistryAuthForImage, resolveMode); updateSwarmServiceErr != nil {
				return nil, updateSwarmServiceErr
			}
			continue
		}

		if createSwarmServiceErr := createSwarmService(ctx, dockerClient, spec, opts.WithRegistryAuth, opts.RegistryAuthForImage, resolveMode); createSwarmServiceErr != nil {
			return nil, createSwarmServiceErr
		}
	}

	return desiredServices, nil
}

func listStackServices(ctx context.Context, dockerClient *mobyClient.Client, stackName string) (map[string]mobySwarm.Service, error) {
	filter := make(mobyClient.Filters).Add("label", fmt.Sprintf("%s=%s", types.SwarmStackNamespaceLabel, stackName))
	servicesResult, err := dockerClient.ServiceList(ctx, mobyClient.ServiceListOptions{Filters: filter})
	if err != nil {
		return nil, fmt.Errorf("failed to list swarm services: %w", err)
	}
	services := servicesResult.Items

	byName := make(map[string]mobySwarm.Service, len(services))
	for _, service := range services {
		byName[service.Spec.Name] = service
	}
	return byName, nil
}

func createSwarmService(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	spec mobySwarm.ServiceSpec,
	withRegistryAuth bool,
	registryAuthForImage func(context.Context, string) (string, error),
	resolveMode string,
) error {
	encodedRegistryAuth, err := resolveRegistryAuthForSpec(ctx, spec, withRegistryAuth, registryAuthForImage)
	if err != nil {
		return err
	}
	queryRegistry := encodedRegistryAuth != "" || (resolveMode == resolveImageAlways || resolveMode == resolveImageChanged)
	opts := mobyClient.ServiceCreateOptions{
		Spec:                spec,
		QueryRegistry:       queryRegistry,
		EncodedRegistryAuth: encodedRegistryAuth,
	}
	if _, serviceCreateErr := dockerClient.ServiceCreate(ctx, opts); serviceCreateErr != nil {
		return fmt.Errorf("failed to create swarm service %s: %w", spec.Name, serviceCreateErr)
	}
	return nil
}

func updateSwarmService(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	existing mobySwarm.Service,
	spec mobySwarm.ServiceSpec,
	withRegistryAuth bool,
	registryAuthForImage func(context.Context, string) (string, error),
	resolveMode string,
) error {
	encodedRegistryAuth, err := resolveRegistryAuthForSpec(ctx, spec, withRegistryAuth, registryAuthForImage)
	if err != nil {
		return err
	}
	queryRegistry := encodedRegistryAuth != "" || shouldQueryRegistryOnUpdate(resolveMode, existing, spec)
	if !queryRegistry {
		preserveExistingResolvedImage(&spec, existing)
	}
	// Do not force task rescheduling on no-op updates.
	spec.TaskTemplate.ForceUpdate = existing.Spec.TaskTemplate.ForceUpdate

	opts := mobyClient.ServiceUpdateOptions{
		Version:             existing.Version,
		Spec:                spec,
		QueryRegistry:       queryRegistry,
		EncodedRegistryAuth: encodedRegistryAuth,
		RegistryAuthFrom:    kit.Ternary(encodedRegistryAuth != "", mobySwarm.RegistryAuthFromSpec, mobySwarm.RegistryAuthFromPreviousSpec),
	}

	if _, serviceUpdateErr := dockerClient.ServiceUpdate(ctx, existing.ID, opts); serviceUpdateErr != nil {
		if strings.Contains(serviceUpdateErr.Error(), "service does not have a previous spec") {
			opts.RegistryAuthFrom = ""
			if _, retryErr := dockerClient.ServiceUpdate(ctx, existing.ID, opts); retryErr != nil {
				return fmt.Errorf("failed to update swarm service %s: %w", spec.Name, retryErr)
			}
			return nil
		}
		return fmt.Errorf("failed to update swarm service %s: %w", spec.Name, serviceUpdateErr)
	}
	return nil
}

func NormalizeResolveImageMode(value string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(value))
	if mode == "" {
		return resolveImageAlways, nil
	}
	switch mode {
	case resolveImageAlways, resolveImageChanged, resolveImageNever:
		return mode, nil
	default:
		return "", fmt.Errorf("invalid resolve image mode %q: expected always, changed, or never", value)
	}
}

func shouldQueryRegistryOnUpdate(resolveMode string, existing mobySwarm.Service, desired mobySwarm.ServiceSpec) bool {
	switch resolveMode {
	case resolveImageAlways:
		return true
	case resolveImageChanged:
		desiredImage := stripImageDigest(kit.FromPtr(desired.TaskTemplate.ContainerSpec).Image)
		existingImage := stripImageDigest(kit.FromPtr(existing.Spec.TaskTemplate.ContainerSpec).Image)
		return desiredImage != "" && desiredImage != existingImage
	default:
		return false
	}
}

func preserveExistingResolvedImage(spec *mobySwarm.ServiceSpec, existing mobySwarm.Service) {
	if spec.TaskTemplate.ContainerSpec == nil || existing.Spec.TaskTemplate.ContainerSpec == nil {
		return
	}
	if stripImageDigest(spec.TaskTemplate.ContainerSpec.Image) != stripImageDigest(existing.Spec.TaskTemplate.ContainerSpec.Image) {
		return
	}
	spec.TaskTemplate.ContainerSpec.Image = existing.Spec.TaskTemplate.ContainerSpec.Image

	// The registry query that pinned the image also set its platforms: keep them with it.
	existingPlacement := existing.Spec.TaskTemplate.Placement
	if existingPlacement == nil || len(existingPlacement.Platforms) == 0 {
		return
	}
	placement := kit.FromPtr(spec.TaskTemplate.Placement)
	spec.TaskTemplate.Placement = &mobySwarm.Placement{ //exhaustruct:enforce
		Constraints: placement.Constraints,
		Preferences: placement.Preferences,
		MaxReplicas: placement.MaxReplicas,
		Platforms:   existingPlacement.Platforms,
	}
}

func stripImageDigest(image string) string {
	image, _, _ = strings.Cut(strings.TrimSpace(image), "@")
	return image
}

// TagOnlyImage drops the pinned digest from a tagged reference, because the
// Docker client only re-resolves a tag that has no digest. Digest-only
// references stay pinned.
func TagOnlyImage(image string) string {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return image
	}
	tagged, ok := named.(reference.Tagged)
	if !ok {
		return image
	}
	withTag, err := reference.WithTag(reference.TrimNamed(named), tagged.Tag())
	if err != nil {
		return image
	}
	return reference.FamiliarString(withTag)
}

func resolveRegistryAuthForSpec(
	ctx context.Context,
	spec mobySwarm.ServiceSpec,
	withRegistryAuth bool,
	registryAuthForImage func(context.Context, string) (string, error),
) (string, error) {
	if !withRegistryAuth || registryAuthForImage == nil {
		return "", nil
	}

	image := kit.FromPtr(spec.TaskTemplate.ContainerSpec).Image
	if strings.TrimSpace(image) == "" {
		return "", nil
	}

	encodedRegistryAuth, err := registryAuthForImage(ctx, image)
	if err != nil {
		return "", fmt.Errorf("failed to resolve registry auth for image %s: %w", image, err)
	}

	return encodedRegistryAuth, nil
}

package swarm

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	composeTypes "github.com/compose-spec/compose-go/v2/types"

	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	StackRenderOptions struct {
		PathMapper      *projects.PathMapper
		Name            string
		ComposeContent  string
		OverrideContent string
		EnvContent      string
		WorkingDir      string
		// ProjectsDirectory holds the environment's global variables, loaded as for projects.
		ProjectsDirectory string
	}

	StackRenderResult struct {
		Name            string
		RenderedCompose string
		Services        []string
		Networks        []string
		Volumes         []string
		Configs         []string
		Secrets         []string
		Warnings        []string
	}
)

func RenderStackConfig(ctx context.Context, opts StackRenderOptions) (*StackRenderResult, error) {
	stackName := strings.TrimSpace(opts.Name)
	if err := ValidateStackName(stackName); err != nil {
		return nil, invalidStackError(err)
	}
	ns := namespace{name: stackName}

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

	configMetaByKey, err := planManagedFileResources(ctx, project.Configs, ns, project.WorkingDir, project.Environment, "config", true)
	if err != nil {
		return nil, invalidStackError(err)
	}
	secretMetaByKey, err := planManagedFileResources(ctx, project.Secrets, ns, project.WorkingDir, project.Environment, "secret", true)
	if err != nil {
		return nil, invalidStackError(err)
	}

	rendered, err := project.MarshalYAML()
	if err != nil {
		return nil, fmt.Errorf("failed to render compose project: %w", err)
	}

	serviceNames := make([]string, 0, len(project.Services))
	for _, key := range slices.Sorted(maps.Keys(project.Services)) {
		service := project.Services[key]
		name := cmp.Or(service.Name, key)
		serviceNames = append(serviceNames, ns.Scope(name))
	}

	var warnings []string
	for _, plans := range []map[string]plannedFileResource{configMetaByKey, secretMetaByKey} {
		for _, key := range slices.Sorted(maps.Keys(plans)) {
			if missing := plans[key].Missing; missing != "" {
				warnings = append(warnings, missing)
			}
		}
	}

	return &StackRenderResult{
		Name:            stackName,
		RenderedCompose: string(rendered),
		Services:        serviceNames,
		Networks:        slices.Sorted(maps.Values(planResourceNames(project.Networks, ns, func(c composeTypes.NetworkConfig) string { return c.Name }))),
		Volumes:         slices.Sorted(maps.Values(planResourceNames(project.Volumes, ns, func(c composeTypes.VolumeConfig) string { return c.Name }))),
		Configs:         sortedPlannedResourceNames(configMetaByKey),
		Secrets:         sortedPlannedResourceNames(secretMetaByKey),
		Warnings:        warnings,
	}, nil
}

func sortedPlannedResourceNames(plansByKey map[string]plannedFileResource) []string {
	names := make([]string, 0, len(plansByKey))
	for _, plan := range plansByKey {
		names = append(names, plan.Meta.Name)
	}
	slices.Sort(names)
	return names
}

package projects

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"

	kit "kit.getarcane.app"

	"getarcane.dev/types/v3"
)

type (
	composeCoordinator struct {
		commands types.ComposeCommands
	}

	// RegistryPullError marks a failed registry pull, as opposed to a failed source rebuild or vulnerability check.
	RegistryPullError struct {
		Err error
	}

	deployImagePlan struct {
		serviceImages   map[string]string
		serviceUpdated  map[string]bool
		buildersByImage map[string]string
		builtImages     map[string]struct{}
		decisions       map[string]DeployImageDecision
		orderedServices []string
	}
)

func (e *RegistryPullError) Error() string { return e.Err.Error() }

func (e *RegistryPullError) Unwrap() error { return e.Err }

func NewCoordinator(commands types.ComposeCommands) types.ComposeCoordinator {
	if commands.Stop == nil {
		commands.Stop = ComposeStop
	}
	if commands.Up == nil {
		commands.Up = ComposeUp
	}
	if commands.Create == nil {
		commands.Create = ComposeCreate
	}
	return &composeCoordinator{commands: commands}
}

func (c *composeCoordinator) Deploy(ctx context.Context, request types.ComposeDeployment) (_ *composeTypes.Project, err error) {
	defer func() {
		if err != nil && request.Recover != nil {
			request.Recover(context.WithoutCancel(ctx))
		}
	}()
	if envErr := RequireRuntimeGlobalEnv(); envErr != nil {
		return nil, envErr
	}
	if request.PreDeploy != nil {
		if preDeployErr := request.PreDeploy(ctx); preDeployErr != nil {
			return nil, fmt.Errorf("pre-deploy lifecycle hook failed: %w", preDeployErr)
		}
	}
	model, err := request.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load compose project in %s: %w", request.ProjectPath, err)
	}
	operations, err := request.ResolveImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve registry credentials: %w", err)
	}
	pullPolicy := ""
	forceRecreate, recreateVolumes, build := false, false, false
	if request.Options != nil {
		pullPolicy = NormalizeDeployPullPolicy(request.Options.PullPolicy)
		forceRecreate, recreateVolumes, build = request.Options.ForceRecreate, request.Options.RecreateVolumes, request.Options.Build
	}
	pullPolicy = cmp.Or(pullPolicy, NormalizeDeployPullPolicy(request.DefaultPullPolicy), "missing")
	if prepareImagesForDeployErr := c.PrepareImagesForDeploy(ctx, request.ProjectID, model, request.Progress, operations, pullPolicy, build); prepareImagesForDeployErr != nil {
		return nil, fmt.Errorf("failed to prepare project images for deploy: %w", prepareImagesForDeployErr)
	}
	removeOrphans := ResolveRemoveOrphans(request.GitOpsManaged, request.Options)
	slog.InfoContext(ctx, "starting compose up with health check support", "projectId", request.ProjectID, "projectName", model.Name, "services", len(model.Services), "removeOrphans", removeOrphans)
	if upErr := c.commands.Up(ctx, types.ComposeUpOptions{
		Project:         model,
		DockerHost:      request.DockerHost,
		RemoveOrphans:   removeOrphans,
		ForceRecreate:   forceRecreate,
		RecreateVolumes: recreateVolumes,
		AuthConfigs:     request.AuthConfigs,
		WaitTimeout:     request.WaitTimeout,
	}); upErr != nil {
		slog.ErrorContext(ctx, "compose up failed", "projectName", model.Name, "projectId", request.ProjectID, "error", upErr)
		if errors.Is(upErr, context.DeadlineExceeded) || strings.Contains(upErr.Error(), "application not healthy after") {
			return nil,
				fmt.Errorf("deployment timed out waiting for services - long-running 'service_healthy'/'service_completed_successfully' dependencies "+
					"may need a higher Deploy Wait Timeout setting, and 'service_healthy' requires a healthcheck: %w",
					upErr)
		}
		return nil, fmt.Errorf("failed to deploy project: %w", upErr)
	}
	slog.InfoContext(ctx, "compose up completed successfully", "projectId", request.ProjectID, "projectName", model.Name)
	return model, nil
}

func ResolveRemoveOrphans(gitOpsManaged bool, options *types.ProjectDeployOptions) bool {
	return gitOpsManaged || (options != nil && options.RemoveOrphans)
}

func (c *composeCoordinator) UpdateServices(ctx context.Context, request types.ComposeServiceUpdate) error {
	// Checked before anything is stopped: a refused up would leave the services down.
	if envErr := RequireRuntimeGlobalEnv(); envErr != nil {
		if request.RestoreBeforeMutation != nil {
			request.RestoreBeforeMutation(context.WithoutCancel(ctx))
		}
		return envErr
	}
	scope := slices.Concat(request.Services, request.Dependents)
	selected, err := SelectServices(request.Project, slices.Concat(scope, request.StoppedDependents))
	if err != nil {
		if request.RestoreBeforeMutation != nil {
			request.RestoreBeforeMutation(context.WithoutCancel(ctx))
		}
		return err
	}
	pull := request.Images.Pull
	if request.KeepLocalImages {
		// Locally built images have no registry to pull from (#5346).
		pull = func(ctx context.Context, imageRef string, progress io.Writer) error {
			pullErr := request.Images.Pull(ctx, imageRef, progress)
			if _, ok := errors.AsType[*RegistryPullError](pullErr); !ok || ctx.Err() != nil {
				return pullErr
			}
			if exists, existsErr := request.Images.Exists(ctx, imageRef); existsErr != nil || !exists {
				return pullErr
			}
			slog.WarnContext(ctx, "failed to pull service image; using local image", "image", imageRef, "error", pullErr)
			return nil
		}
	}
	if pullServicesErr := c.PullServices(ctx, selected, request.Services, types.ComposeImageOperations{Pull: pull}, request.Progress); pullServicesErr != nil {
		if request.RestoreBeforeMutation != nil {
			request.RestoreBeforeMutation(context.WithoutCancel(ctx))
		}
		return fmt.Errorf("pull updated service images: %w", pullServicesErr)
	}
	pulled := NormalizeBuildSelections(request.Services)
	selected, err = selected.WithServicesTransform(func(name string, svc composeTypes.ServiceConfig) (composeTypes.ServiceConfig, error) {
		if ServiceSelected(pulled, name) && svc.Build == nil {
			svc.PullPolicy = composeTypes.PullPolicyMissing
		}
		return svc, nil
	})
	if err != nil {
		if request.RestoreBeforeMutation != nil {
			request.RestoreBeforeMutation(context.WithoutCancel(ctx))
		}
		return err
	}
	if stopErr := c.commands.Stop(ctx, types.ComposeTarget{
		Project:    selected,
		DockerHost: request.DockerHost,
		Services:   scope,
	}); stopErr != nil {
		slog.WarnContext(ctx, "compose stop failed, continuing", "error", stopErr)
	}
	if upErr := c.commands.Up(ctx, types.ComposeUpOptions{
		Project:       selected,
		DockerHost:    request.DockerHost,
		Services:      scope,
		ForceRecreate: true,
		AuthConfigs:   request.AuthConfigs,
		WaitTimeout:   request.WaitTimeout,
	}); upErr != nil {
		if request.Recover != nil {
			request.Recover(context.WithoutCancel(ctx))
		}
		return fmt.Errorf("failed to up services: %w", upErr)
	}
	// Recreated after the up so they resolve the new provider containers.
	if len(request.StoppedDependents) > 0 {
		if createErr := c.commands.Create(ctx, types.ComposeCreateOptions{
			Project:     selected,
			DockerHost:  request.DockerHost,
			Services:    request.StoppedDependents,
			AuthConfigs: request.AuthConfigs,
		}); createErr != nil {
			if request.Recover != nil {
				request.Recover(context.WithoutCancel(ctx))
			}
			return fmt.Errorf("failed to recreate stopped dependents: %w", createErr)
		}
	}
	return nil
}

func SelectServices(model *composeTypes.Project, services []string, options ...composeTypes.DependencyOption) (*composeTypes.Project, error) {
	if model == nil {
		return nil, errors.New("compose project is nil")
	}
	enabled, err := model.WithServicesEnabled(services...)
	if err != nil {
		return nil, err
	}
	selected, err := enabled.WithSelectedServices(services, options...)
	if err != nil {
		return nil, err
	}
	return selected.WithoutUnnecessaryResources(), nil
}

func NamespaceDependents(model *composeTypes.Project, services []string) []string {
	if model == nil {
		return nil
	}
	members := make(map[string]struct{}, len(services))
	for _, name := range services {
		members[name] = struct{}{}
	}
	added := map[string]struct{}{}
	all := model.AllServices()
	joins := func(svc composeTypes.ServiceConfig) bool {
		for _, mode := range []string{svc.NetworkMode, svc.Ipc, svc.Pid} {
			if name, ok := strings.CutPrefix(mode, composeTypes.ServicePrefix); ok {
				if _, member := members[name]; member {
					return true
				}
			}
		}
		for _, vol := range svc.VolumesFrom {
			if strings.HasPrefix(vol, composeTypes.ContainerPrefix) {
				continue
			}
			name, _, _ := strings.Cut(vol, ":")
			if _, member := members[name]; member {
				return true
			}
		}
		for name, dep := range svc.DependsOn {
			if _, member := members[name]; member && dep.Restart {
				return true
			}
		}
		return false
	}
	for changed := true; changed; {
		changed = false
		for name, svc := range all {
			if _, ok := members[name]; ok || !svc.HasProfile(model.Profiles) || !joins(svc) {
				continue
			}
			members[name] = struct{}{}
			added[name] = struct{}{}
			changed = true
		}
	}
	if len(added) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(added))
}

func (c *composeCoordinator) PullServices(ctx context.Context, model *composeTypes.Project, services []string, operations types.ComposeImageOperations, progress io.Writer) error {
	for _, imageRef := range SelectedImageRefs(model, services) {
		if err := operations.Pull(ctx, imageRef, progress); err != nil {
			return err
		}
	}
	return nil
}

func (c *composeCoordinator) imageRefreshDue(ctx context.Context, imageRef string, window time.Duration, operations types.ComposeImageOperations) bool {
	lastTagged, err := operations.LastTagged(ctx, imageRef)
	if err != nil {
		slog.WarnContext(ctx, "failed to resolve image last-tag time; treating refresh as due", "image", imageRef, "error", err)
		return true
	}
	return lastTagged.IsZero() || time.Now().After(lastTagged.Add(window))
}

func (c *composeCoordinator) EnsureImagesPresent(ctx context.Context, model *composeTypes.Project, progressWriter io.Writer, operations types.ComposeImageOperations) error {
	for img, step := range BuildImagePullPlan(model) {
		exists, ierr := operations.Exists(ctx, img)
		if ierr != nil && step.Mode != ImagePullModeAlways {
			slog.WarnContext(ctx, "failed to check local image existence", "image", img, "error", ierr)
		}

		if step.Mode == ImagePullModeNever {
			if ierr != nil {
				slog.WarnContext(ctx, "pull_policy is 'never' but image presence check failed; continuing without pull", "image", img, "error", ierr)
				continue
			}
			if !exists {
				return fmt.Errorf("image %s is not available locally and pull_policy is 'never'", img)
			}
			slog.DebugContext(ctx, "pull_policy is 'never'; using local image without pull", "image", img)
			continue
		}

		if step.Mode == ImagePullModeIfMissing && exists {
			slog.DebugContext(ctx, "image already present locally; skipping pull", "image", img)
			continue
		}

		if step.Mode == ImagePullModeRefresh && exists && !c.imageRefreshDue(ctx, img, step.RefreshAfter, operations) {
			slog.DebugContext(ctx, "pull_policy refresh window has not elapsed; skipping pull", "image", img, "window", step.RefreshAfter)
			continue
		}

		if err := operations.Pull(ctx, img, progressWriter); err != nil {
			return err
		}
	}
	return nil
}

func (c *composeCoordinator) PrepareImagesForDeploy(
	ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
	pullPolicyOverride string,
	build bool,
) error {
	if project == nil {
		return nil
	}

	plan := buildDeployImagePlan(projectID, project)
	for _, name := range plan.orderedServices {
		if err := c.prepareDeployServicePrimaryImage(ctx, projectID, project, name, plan, pullPolicyOverride, build, progressWriter, operations); err != nil {
			return err
		}
	}
	for _, name := range plan.orderedServices {
		if err := c.prepareDeployServiceDependentImages(ctx, projectID, project, name, plan, progressWriter, operations); err != nil {
			return err
		}
	}
	if err := c.prepareDeployJobImages(ctx, projectID, project, plan, pullPolicyOverride, progressWriter, operations); err != nil {
		return err
	}
	markBuiltServiceImagesLocal(project, plan.builtImages)
	return nil
}

func buildDeployImagePlan(projectID string, project *composeTypes.Project) *deployImagePlan {
	serviceNames := slices.Sorted(maps.Keys(project.Services))
	buildServices := make([]string, 0, len(serviceNames))
	nonBuildServices := make([]string, 0, len(serviceNames))
	serviceImages := make(map[string]string, len(serviceNames))
	serviceUpdated := make(map[string]bool, len(serviceNames))
	buildersByImage := map[string]string{}

	for _, name := range serviceNames {
		localSvc, imageName, updated := PrepareDeployServiceConfig(projectID, project.Name, name, project.Services[name])
		if updated {
			project.Services[name] = localSvc
		}
		serviceImages[name] = imageName
		serviceUpdated[name] = updated
		if localSvc.Build == nil {
			nonBuildServices = append(nonBuildServices, name)
			continue
		}
		buildServices = append(buildServices, name)
		for _, tag := range append([]string{imageName}, localSvc.Build.Tags...) {
			if key := canonicalImageRef(tag); key != "" {
				if _, exists := buildersByImage[key]; !exists {
					buildersByImage[key] = name
				}
			}
		}
	}

	return &deployImagePlan{
		serviceImages:   serviceImages,
		serviceUpdated:  serviceUpdated,
		buildersByImage: buildersByImage,
		builtImages:     map[string]struct{}{},
		decisions:       make(map[string]DeployImageDecision, len(serviceNames)),
		// Prepare build-enabled services first so shared images exist before reuse.
		orderedServices: slices.Concat(buildServices, nonBuildServices),
	}
}

func (c *composeCoordinator) prepareDeployServicePrimaryImage(
	ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	name string,
	plan *deployImagePlan,
	pullPolicyOverride string,
	build bool,
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
) error {
	imageName := plan.serviceImages[name]
	if imageName == "" {
		return nil
	}

	localSvc := project.Services[name]
	decision := DecideDeployImageAction(localSvc, pullPolicyOverride)
	plan.decisions[name] = decision
	serviceDecision := decision
	switch {
	case build && localSvc.Build != nil:
		serviceDecision = DeployImageDecision{Build: true}
	case plan.serviceUpdated[name] && !decision.Build:
		exists, existsErr := operations.Exists(ctx, imageName)
		if existsErr != nil {
			slog.WarnContext(ctx, "failed to check local image existence", "image", imageName, "error", existsErr)
		}
		serviceDecision = DeployImageDecision{Build: !exists}
	}

	var fallbackService string
	switch {
	case localSvc.Build != nil && serviceDecision.FallbackBuildOnPullFail:
		fallbackService = name
	case localSvc.Build == nil && !serviceDecision.RequireLocalOnly:
		fallbackService = plan.buildersByImage[canonicalImageRef(imageName)]
	}

	return c.ensureDeployServiceImageReady(
		ctx, projectID, project, name, imageName, serviceDecision,
		fallbackService, plan.builtImages, progressWriter, operations,
	)
}

func (c *composeCoordinator) prepareDeployServiceDependentImages(
	ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	name string,
	plan *deployImagePlan,
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
) error {
	decision, ok := plan.decisions[name]
	if !ok {
		return nil
	}

	localSvc := project.Services[name]
	// pre_start hook images and type:image volume sources cannot be built by the parent service.
	dependentDecision := DeployImageDecision{PullIfMissing: true}
	switch {
	case decision.RequireLocalOnly:
		dependentDecision = DeployImageDecision{RequireLocalOnly: true}
	case decision.PullAlways:
		dependentDecision = DeployImageDecision{PullAlways: true}
	case decision.PullIfStale:
		dependentDecision = DeployImageDecision{PullIfStale: true, StaleAfter: decision.StaleAfter}
	}

	dependentImages := api.GetDependentImages(localSvc, project.Name)
	for _, vol := range localSvc.Volumes {
		if vol.Type == composeTypes.VolumeTypeImage && strings.TrimSpace(vol.Source) != "" {
			dependentImages = append(dependentImages, strings.TrimSpace(vol.Source))
		}
	}
	for _, img := range dependentImages {
		var fallbackService string
		if !dependentDecision.RequireLocalOnly {
			fallbackService = plan.buildersByImage[canonicalImageRef(img)]
		}
		if err := c.ensureDeployServiceImageReady(
			ctx, projectID, project, name, img, dependentDecision,
			fallbackService, plan.builtImages, progressWriter, operations,
		); err != nil {
			return err
		}
	}
	return nil
}

func (c *composeCoordinator) prepareDeployJobImages(
	ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	plan *deployImagePlan,
	pullPolicyOverride string,
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
) error {
	for _, name := range slices.Sorted(maps.Keys(project.Jobs)) {
		job := project.Jobs[name]
		if job.Build != nil {
			continue
		}
		jobSvc := composeTypes.ServiceConfig{
			Name:          name,
			ContainerSpec: job.ContainerSpec,
			WorkloadSpec:  job.WorkloadSpec,
		}
		jobImages := []string{job.Image}
		for _, vol := range job.Volumes {
			if vol.Type == composeTypes.VolumeTypeImage {
				jobImages = append(jobImages, vol.Source)
			}
		}
		jobDecision := DecideDeployImageAction(jobSvc, pullPolicyOverride)
		for _, img := range kit.TrimNonEmpty(jobImages) {
			var fallbackService string
			if !jobDecision.RequireLocalOnly {
				fallbackService = plan.buildersByImage[canonicalImageRef(img)]
			}
			if err := c.ensureDeployServiceImageReady(
				ctx, projectID, project, name, img, jobDecision,
				fallbackService, plan.builtImages, progressWriter, operations,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *composeCoordinator) ensureDeployServiceImageReady(
	ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	serviceName string,
	imageName string,
	decision DeployImageDecision,
	fallbackService string,
	builtImages map[string]struct{},
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
) error {
	if decision.Build {
		builtTags, err := c.buildServiceImageForDeploy(ctx, projectID, project, serviceName, project.Services[serviceName], progressWriter, operations)
		if err != nil {
			return err
		}
		recordBuiltImages(builtImages, builtTags)
		return nil
	}

	if _, alreadyBuilt := builtImages[canonicalImageRef(imageName)]; alreadyBuilt {
		return nil
	}

	exists, err := operations.Exists(ctx, imageName)
	if err != nil {
		slog.WarnContext(ctx, "failed to check local image existence", "image", imageName, "error", err)
	}

	if decision.RequireLocalOnly {
		if !exists {
			return fmt.Errorf("image %s is not available locally and pull_policy is set to never", imageName)
		}
		return nil
	}

	var lastTagged time.Time
	if decision.PullIfStale && exists {
		var tagErr error
		lastTagged, tagErr = operations.LastTagged(ctx, imageName)
		if tagErr != nil {
			// Unknown last-tag time counts as stale, matching compose's refresh handling.
			slog.WarnContext(ctx, "failed to resolve image last-tag time; treating refresh as due", "image", imageName, "error", tagErr)
		}
	}
	if !ShouldPullDeployImage(decision, exists, lastTagged) {
		return nil
	}

	err = operations.Pull(ctx, imageName, progressWriter)
	if err == nil {
		return nil
	}
	if fallbackService != "" {
		slog.WarnContext(ctx, "image pull failed, falling back to build", "service", serviceName, "buildService", fallbackService, "image", imageName, "error", err)
		builtTags, buildErr := c.buildServiceImageForDeploy(ctx, projectID, project, fallbackService, project.Services[fallbackService], progressWriter, operations)
		if buildErr != nil {
			return buildErr
		}
		recordBuiltImages(builtImages, builtTags)
		return nil
	}
	return fmt.Errorf("failed to pull image %s: %w", imageName, err)
}

func recordBuiltImages(builtImages map[string]struct{}, tags []string) {
	for _, tag := range tags {
		if key := canonicalImageRef(tag); key != "" {
			builtImages[key] = struct{}{}
		}
	}
}

func markBuiltServiceImagesLocal(project *composeTypes.Project, builtImages map[string]struct{}) {
	if len(builtImages) == 0 {
		return
	}
	for name, svc := range project.Services {
		switch NormalizePullPolicy(svc.PullPolicy) {
		case "", composeTypes.PullPolicyMissing, composeTypes.PullPolicyNever, composeTypes.PullPolicyBuild:
			continue
		}
		_, usesBuiltImage := builtImages[canonicalImageRef(svc.Image)]
		if !usesBuiltImage {
			usesBuiltImage = slices.ContainsFunc(api.GetDependentImages(svc, project.Name), func(img string) bool {
				_, ok := builtImages[canonicalImageRef(img)]
				return ok
			})
		}
		if !usesBuiltImage {
			continue
		}
		svc.PullPolicy = composeTypes.PullPolicyMissing
		project.Services[name] = svc
	}
}

func (c *composeCoordinator) buildServiceImageForDeploy(
	ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	serviceName string,
	svc composeTypes.ServiceConfig,
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
) ([]string, error) {
	if operations.Build == nil {
		return nil, fmt.Errorf("build service not available for service %s", serviceName)
	}

	buildReq, updatedSvc, updated, err := PrepareServiceBuildRequest(projectID, project, serviceName, svc, types.ProjectBuildOptions{}, operations.BuildProvider)
	if err != nil {
		return nil, err
	}
	if updated {
		project.Services[serviceName] = updatedSvc
	}

	if buildErr := operations.Build(ctx, buildReq, progressWriter, serviceName); buildErr != nil {
		return nil, buildErr
	}
	if buildReq.Provider == "depot" {
		pulledImage := strings.TrimSpace(updatedSvc.Image)
		if pullErr := operations.Pull(ctx, pulledImage, progressWriter); pullErr != nil {
			return nil, pullErr
		}
		return []string{pulledImage}, nil
	}

	return buildReq.Tags, nil
}

func (c *composeCoordinator) BuildServices(ctx context.Context,
	projectID string,
	project *composeTypes.Project,
	options types.ProjectBuildOptions,
	progressWriter io.Writer,
	operations types.ComposeImageOperations,
) error {
	if operations.Build == nil {
		return nil
	}
	if project == nil {
		return nil
	}

	selected := NormalizeBuildSelections(options.Services)

	buildCount := 0
	for name, svc := range project.Services {
		if svc.Build == nil {
			continue
		}
		if !ServiceSelected(selected, name) {
			continue
		}

		buildReq, updatedSvc, updated, err := PrepareServiceBuildRequest(projectID, project, name, svc, options, operations.BuildProvider)
		if err != nil {
			return err
		}
		if updated {
			project.Services[name] = updatedSvc
		}

		buildCount++
		if buildErr := operations.Build(ctx, buildReq, progressWriter, name); buildErr != nil {
			return buildErr
		}
	}

	if buildCount == 0 && len(selected) > 0 {
		return fmt.Errorf("no build-enabled services matched: %s", strings.Join(options.Services, ", "))
	}

	return nil
}

func NormalizeBuildSelections(services []string) map[string]struct{} {
	selected := map[string]struct{}{}
	for _, name := range services {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		selected[name] = struct{}{}
	}
	return selected
}

func ServiceSelected(selected map[string]struct{}, name string) bool {
	if len(selected) == 0 {
		return true
	}
	_, ok := selected[name]
	return ok
}

func EnsureServiceImage(projectID, projectName, serviceName string, svc composeTypes.ServiceConfig) (string, composeTypes.ServiceConfig, bool) {
	imageName := strings.TrimSpace(svc.Image)
	if imageName == "" {
		imageName = BuildLocalImageTag(projectID, projectName, serviceName)
		svc.Image = imageName
		return imageName, svc, true
	}
	return imageName, svc, false
}

func PrepareDeployServiceConfig(projectID, projectName, serviceName string, svc composeTypes.ServiceConfig) (composeTypes.ServiceConfig, string, bool) {
	if svc.Build == nil {
		return svc, strings.TrimSpace(svc.Image), false
	}

	resolvedImage, updatedSvc, updated := EnsureServiceImage(projectID, projectName, serviceName, svc)
	return updatedSvc, resolvedImage, updated
}

func ShouldPullDeployImage(decision DeployImageDecision, exists bool, lastTagged time.Time) bool {
	if decision.PullAlways {
		return true
	}
	if !exists {
		return decision.PullIfMissing || decision.PullIfStale
	}
	if decision.PullIfStale {
		return lastTagged.IsZero() || time.Now().After(lastTagged.Add(decision.StaleAfter))
	}
	return false
}

func SelectedImageRefs(compProj *composeTypes.Project, servicesToUpdate []string) []string {
	if compProj == nil {
		return nil
	}

	selected := NormalizeBuildSelections(servicesToUpdate)
	refs := make([]string, 0, len(compProj.Services))
	for name, svc := range compProj.Services {
		if ServiceSelected(selected, name) && svc.Build == nil {
			refs = append(refs, svc.Image)
		}
	}
	return kit.Unique(kit.TrimNonEmpty(refs))
}

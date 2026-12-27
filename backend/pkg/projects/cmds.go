package projects

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"

	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

const (
	defaultComposeTimeout = 30 * time.Minute
	podmanKeepGroups      = "keep-groups"
)

func detachFromHTTPContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if activity.IsAppLifecycleContext(parent) {
		return context.WithTimeout(parent, timeout)
	}
	ctx := context.WithoutCancel(parent)
	return context.WithTimeout(ctx, timeout)
}

func openCompose(ctx context.Context, config ClientConfig) (context.Context, *Client, func(), error) {
	composeCtx, cancel := detachFromHTTPContext(ctx, cmp.Or(config.Timeout, defaultComposeTimeout))
	c, err := NewClient(composeCtx, config)
	if err != nil {
		cancel()
		return nil, nil, nil, err
	}
	return composeCtx, c, func() {
		_ = c.Close()
		cancel()
	}, nil
}

func ComposeRestart(ctx context.Context, target types.ComposeTarget) error {
	composeCtx, c, done, err := openCompose(ctx, ClientConfig{DockerHost: target.DockerHost})
	if err != nil {
		return err
	}
	defer done()

	return c.svc.Restart(composeCtx, target.Project.Name, api.RestartOptions{
		Project:  target.Project,
		Services: target.Services,
	})
}

// ComposeStart starts the services' existing containers, leaving their dependencies as they are.
func ComposeStart(ctx context.Context, target types.ComposeTarget) error {
	selected, err := SelectServices(target.Project, target.Services, composeTypes.IgnoreDependencies)
	if err != nil {
		return err
	}
	composeCtx, c, done, err := openCompose(ctx, ClientConfig{DockerHost: target.DockerHost})
	if err != nil {
		return err
	}
	defer done()

	return c.svc.Start(composeCtx, selected.Name, api.StartOptions{Project: selected})
}

func ComposeStop(ctx context.Context, target types.ComposeTarget) error {
	if len(target.Services) == 0 {
		return nil
	}
	composeCtx, c, done, err := openCompose(ctx, ClientConfig{DockerHost: target.DockerHost})
	if err != nil {
		return err
	}
	defer done()

	return c.svc.Stop(composeCtx, target.Project.Name, api.StopOptions{Services: target.Services})
}

func ComposeUp(ctx context.Context, opts types.ComposeUpOptions) error {
	if err := RequireRuntimeGlobalEnv(); err != nil {
		return err
	}
	selected, err := SelectServices(opts.Project, opts.Services)
	if err != nil {
		return err
	}
	// Arcane already refreshed these images. Only Compose pulls for a requested platform.
	if opts.ImagesPrepared && selected.Environment["DOCKER_DEFAULT_PLATFORM"] == "" {
		prepared := func(spec composeTypes.ContainerSpec) bool {
			if spec.Platform != "" || spec.Image == "" || spec.PullPolicy == "" {
				return false
			}
			policy, _, policyErr := (composeTypes.ServiceConfig{ContainerSpec: spec}).GetPullPolicy()
			return policyErr == nil && (policy == composeTypes.PullPolicyAlways || policy == composeTypes.PullPolicyRefresh)
		}
		for name, svc := range selected.Services {
			if prepared(svc.ContainerSpec) && !slices.ContainsFunc(svc.PreStart, func(hook composeTypes.PreStartHook) bool {
				return hook.Platform != ""
			}) {
				svc.PullPolicy = composeTypes.PullPolicyNever
				selected.Services[name] = svc
			}
		}
		for name, job := range selected.Jobs {
			if job.Build == nil && prepared(job.ContainerSpec) {
				job.PullPolicy = composeTypes.PullPolicyNever
				selected.Jobs[name] = job
			}
		}
	}
	waitTimeout := kit.Ternary(opts.WaitTimeout > 0, opts.WaitTimeout, timeouts.DefaultDeployWait)

	// Selection errors were already surfaced at load, so parse best-effort here.
	envOpts, _ := ParseComposeEnvOptions(ctx, selected.WorkingDir, EnvMap(selected.Environment))

	composeCtx, c, done, err := openCompose(ctx, ClientConfig{
		AuthConfigs:    opts.AuthConfigs,
		DockerHost:     opts.DockerHost,
		MaxConcurrency: envOpts.ParallelLimit,
		// Wait plus headroom for pulls and creation, so a long Deploy Wait Timeout is not cut short.
		Timeout:       waitTimeout + defaultComposeTimeout,
		AcceptPrompts: opts.RecreateVolumes,
	})
	if err != nil {
		return err
	}
	defer done()

	selected, err = applyPodmanKeepGroups(composeCtx, c.dockerCli.Client(), selected)
	if err != nil {
		return err
	}
	if upErr := c.svc.Up(composeCtx, selected, composeUpOptions(opts, waitTimeout, envOpts)); upErr != nil {
		return upErr
	}
	return c.waitForServices(composeCtx, selected, waitTimeout)
}

func (c *Client) waitForServices(ctx context.Context, project *composeTypes.Project, timeout time.Duration) error {
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, fmt.Errorf("application not healthy after %s", timeout))
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	progress := io.Discard
	if c.logWriter != nil {
		progress = c.logWriter
	}
	waiting := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-ticker.C:
		}
		containers, err := c.svc.Ps(ctx, project.Name, api.PsOptions{All: true, Services: project.ServiceNames()})
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err != nil {
			return err
		}
		pending := false
		for _, ctr := range containers {
			if ctr.Labels[JobRunLabel] != "" || ctr.Labels[api.OneoffLabel] == "True" {
				continue
			}
			switch {
			case ctr.State == mobyContainer.StateExited && ctr.ExitCode != 0:
				return fmt.Errorf("container %s exited (%d)", ctr.Name, ctr.ExitCode)
			case ctr.State == mobyContainer.StateExited:
				continue
			case ctr.Health == mobyContainer.Unhealthy:
				return fmt.Errorf("container %s is unhealthy", ctr.Name)
			case ctr.State != mobyContainer.StateRunning || ctr.Health == mobyContainer.Starting:
				pending = true
				if !waiting[ctr.Name] {
					waiting[ctr.Name] = true
					_, _ = fmt.Fprintf(progress, "Container %s Waiting\n", ctr.Name)
				}
			case waiting[ctr.Name]:
				delete(waiting, ctr.Name)
				_, _ = fmt.Fprintf(progress, "Container %s Healthy\n", ctr.Name)
			}
		}
		if !pending {
			return nil
		}
	}
}

func ComposeCreate(ctx context.Context, opts types.ComposeCreateOptions) error {
	if err := RequireRuntimeGlobalEnv(); err != nil {
		return err
	}
	selected, err := SelectServices(opts.Project, opts.Services)
	if err != nil {
		return err
	}
	composeCtx, c, done, err := openCompose(ctx, ClientConfig{
		AuthConfigs: opts.AuthConfigs,
		DockerHost:  opts.DockerHost,
	})
	if err != nil {
		return err
	}
	defer done()

	selected, err = applyPodmanKeepGroups(composeCtx, c.dockerCli.Client(), selected)
	if err != nil {
		return err
	}
	return c.svc.Create(composeCtx, selected, api.CreateOptions{
		Services:             opts.Services,
		Recreate:             api.RecreateForce,
		RecreateDependencies: api.RecreateDiverged,
		Inherit:              true,
	})
}

func composeUpOptions(opts types.ComposeUpOptions, waitTimeout time.Duration, envOpts ComposeEnvOptions) api.UpOptions {
	return api.UpOptions{
		Create: api.CreateOptions{
			Services:             opts.Services,
			Recreate:             kit.Ternary(opts.ForceRecreate, api.RecreateForce, api.RecreateDiverged),
			RecreateDependencies: api.RecreateDiverged,
			Inherit:              true,
			// A caller opt-in (or GitOps-forced true) still wins over COMPOSE_REMOVE_ORPHANS.
			RemoveOrphans: opts.RemoveOrphans || envOpts.RemoveOrphans,
			IgnoreOrphans: envOpts.IgnoreOrphans,
		},
		Start: api.StartOptions{
			Services:    opts.Services,
			WaitTimeout: waitTimeout,
		},
	}
}

// applyPodmanKeepGroups does what the podman CLI does for --group-add keep-groups;
// podman's Docker-compatible API would look it up as a literal group instead.
func applyPodmanKeepGroups(ctx context.Context, apiClient mobyClient.APIClient, project *composeTypes.Project) (*composeTypes.Project, error) {
	usesKeepGroups := false
	for _, svc := range project.Services {
		if slices.Contains(svc.GroupAdd, podmanKeepGroups) {
			usesKeepGroups = true
			break
		}
	}
	if !usesKeepGroups {
		return project, nil
	}
	version, err := apiClient.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get server version: %w", err)
	}
	info, err := apiClient.Info(ctx, mobyClient.InfoOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get server info: %w", err)
	}
	if compat.DetectEngineCompatibility(version, info.Info).Name != "podman" {
		return project, nil
	}
	return project.WithServicesTransform(func(name string, svc composeTypes.ServiceConfig) (composeTypes.ServiceConfig, error) {
		if !slices.Contains(svc.GroupAdd, podmanKeepGroups) {
			return svc, nil
		}
		if len(svc.GroupAdd) > 1 {
			return svc, fmt.Errorf("service %q: group_add keep-groups is not allowed with any other group_add entries", name)
		}
		svc.GroupAdd = nil
		svc.Annotations = composeTypes.Mapping{"run.oci.keep_original_groups": "1"}.Merge(svc.Annotations)
		return svc, nil
	})
}

func ComposePs(ctx context.Context, opts types.ComposePsOptions) ([]api.ContainerSummary, error) {
	c, err := plainComposeClient(opts.DockerHost)
	if err != nil {
		return nil, err
	}

	return c.svc.Ps(ctx, opts.Project.Name, api.PsOptions{
		All:      opts.All,
		Services: opts.Services,
	})
}

func ComposeRunJob(ctx context.Context, opts types.ComposeRunJobOptions) (int, error) {
	if err := RequireRuntimeGlobalEnv(); err != nil {
		return 0, err
	}
	materialized, err := MaterializeJob(opts.Project, opts.Job)
	if err != nil {
		return 0, err
	}
	composeCtx, c, done, err := openCompose(ctx, ClientConfig{
		AuthConfigs: opts.AuthConfigs,
		DockerHost:  opts.DockerHost,
		Timeout:     opts.Timeout,
	})
	if err != nil {
		return 0, err
	}
	defer done()

	exitCode, err := c.svc.RunJob(composeCtx, materialized, opts.Job, api.RunOptions{Service: opts.Job})
	if err != nil && errors.Is(composeCtx.Err(), context.DeadlineExceeded) {
		return exitCode, composeCtx.Err()
	}
	return exitCode, err
}

func ComposeGenerate(ctx context.Context, dockerHost, projectName string, containerIDs []string) (string, error) {
	c, err := plainComposeClient(dockerHost)
	if err != nil {
		return "", err
	}

	model, err := c.svc.Generate(ctx, api.GenerateOptions{ProjectName: projectName, Containers: containerIDs})
	if err != nil {
		return "", err
	}
	apiClient := c.dockerCli.Client()
	version, err := apiClient.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
	if err != nil {
		return "", fmt.Errorf("failed to get server version: %w", err)
	}
	builtinNetworks := []string{"bridge", "host", "none"}
	if compat.DetectEngineCompatibility(version, mobySystem.Info{}).Name == "podman" {
		builtinNetworks = append(builtinNetworks, "podman")
	}
	for _, containerID := range containerIDs {
		inspected, inspectErr := apiClient.ContainerInspect(ctx, containerID, mobyClient.ContainerInspectOptions{})
		if inspectErr != nil {
			return "", inspectErr
		}
		ctr := inspected.Container
		image, imageErr := apiClient.ImageInspect(ctx, ctr.Image)
		if imageErr != nil && !cerrdefs.IsNotFound(imageErr) {
			return "", imageErr
		}
		defaults := kit.FromPtr(image.Config)

		name := cmp.Or(ctr.Config.Labels[api.ServiceLabel], strings.TrimPrefix(ctr.Name, "/"))
		svc := model.Services[name]
		if !slices.Equal(ctr.Config.Entrypoint, defaults.Entrypoint) {
			svc.Entrypoint = composeTypes.ShellCommand(ctr.Config.Entrypoint)
			svc.Command = composeTypes.ShellCommand(ctr.Config.Cmd)
		}
		if !slices.Equal(ctr.Config.Cmd, defaults.Cmd) {
			svc.Command = composeTypes.ShellCommand(ctr.Config.Cmd)
		}
		for _, env := range defaults.Env {
			if slices.Contains(ctr.Config.Env, env) {
				key, _, _ := strings.Cut(env, "=")
				delete(svc.Environment, key)
			}
		}
		svc.User = ctr.Config.User
		svc.WorkingDir = ctr.Config.WorkingDir
		svc.Tty = ctr.Config.Tty
		svc.StdinOpen = ctr.Config.OpenStdin
		svc.Privileged = ctr.HostConfig.Privileged
		svc.CapAdd = ctr.HostConfig.CapAdd
		svc.ReadOnly = ctr.HostConfig.ReadonlyRootfs
		svc.MemLimit = composeTypes.UnitBytes(ctr.HostConfig.Memory)
		svc.MemReservation = composeTypes.UnitBytes(ctr.HostConfig.MemoryReservation)
		svc.MemSwapLimit = composeTypes.UnitBytes(kit.Ternary(ctr.HostConfig.MemorySwap == 2*ctr.HostConfig.Memory, 0, ctr.HostConfig.MemorySwap))
		svc.CPUS = float32(float64(ctr.HostConfig.NanoCPUs) / 1e9)
		svc.CPUPeriod = kit.Ternary(ctr.HostConfig.NanoCPUs == 0, ctr.HostConfig.CPUPeriod, 0)
		svc.CPUQuota = kit.Ternary(ctr.HostConfig.NanoCPUs == 0, ctr.HostConfig.CPUQuota, 0)
		svc.CPUShares = ctr.HostConfig.CPUShares
		svc.CPUSet = ctr.HostConfig.CpusetCpus
		svc.Tmpfs = nil
		for _, target := range slices.Sorted(maps.Keys(ctr.HostConfig.Tmpfs)) {
			svc.Tmpfs = append(svc.Tmpfs, strings.TrimSuffix(target+":"+ctr.HostConfig.Tmpfs[target], ":"))
		}
		for _, hostMount := range ctr.HostConfig.Mounts {
			if hostMount.Type != mobyMount.TypeTmpfs {
				continue
			}
			options := kit.FromPtr(hostMount.TmpfsOptions)
			svc.Volumes = append(svc.Volumes, composeTypes.ServiceVolumeConfig{
				Type:     composeTypes.VolumeTypeTmpfs,
				Target:   hostMount.Target,
				ReadOnly: hostMount.ReadOnly,
				Tmpfs: &composeTypes.ServiceVolumeTmpfs{
					Size: composeTypes.UnitBytes(options.SizeBytes),
					Mode: uint32(options.Mode),
				},
			})
		}
		svc.Devices = nil
		for _, device := range ctr.HostConfig.Devices {
			svc.Devices = append(svc.Devices, composeTypes.DeviceMapping{
				Source:      device.PathOnHost,
				Target:      device.PathInContainer,
				Permissions: device.CgroupPermissions,
			})
		}
		svc.Restart = string(ctr.HostConfig.RestartPolicy.Name)
		if retries := ctr.HostConfig.RestartPolicy.MaximumRetryCount; retries > 0 {
			svc.Restart = fmt.Sprintf("%s:%d", svc.Restart, retries)
		}
		for i := range svc.Ports {
			if svc.Ports[i].HostIP == (netip.Addr{}).String() {
				svc.Ports[i].HostIP = ""
			}
		}
		for _, builtin := range builtinNetworks {
			delete(svc.Networks, builtin)
		}
		for network, config := range svc.Networks {
			ipam := kit.FromPtr(kit.FromPtr(ctr.NetworkSettings.Networks[network]).IPAMConfig)
			config.Ipv4Address = kit.Ternary(ipam.IPv4Address.IsValid(), ipam.IPv4Address.String(), "")
			config.Ipv6Address = kit.Ternary(ipam.IPv6Address.IsValid(), ipam.IPv6Address.String(), "")
		}
		if len(svc.Networks) == 0 || ctr.HostConfig.NetworkMode.IsContainer() {
			svc.Networks = nil
			svc.NetworkMode = string(ctr.HostConfig.NetworkMode)
		}
		model.Services[name] = svc
	}
	model = model.WithoutUnnecessaryResources()
	for name := range model.Networks {
		model.Networks[name] = composeTypes.NetworkConfig{
			Name:     name,
			External: true,
		}
	}
	for name := range model.Volumes {
		model.Volumes[name] = composeTypes.VolumeConfig{
			Name:     name,
			External: true,
		}
	}
	content, err := model.MarshalYAML()
	return strings.ReplaceAll(string(content), "$", "$$"), err
}

func ComposeDown(ctx context.Context, opts types.ComposeDownOptions) error {
	composeCtx, c, done, err := openCompose(ctx, ClientConfig{DockerHost: opts.DockerHost})
	if err != nil {
		return err
	}
	defer done()

	return c.svc.Down(composeCtx, opts.Project.Name, api.DownOptions{
		Project:       kit.Ternary(opts.RemoveVolumes, opts.Project, nil),
		RemoveOrphans: true,
		Volumes:       opts.RemoveVolumes,
	})
}

func ComposeLogs(ctx context.Context, dockerHost, projectName string, out io.Writer, opts types.LogStreamOptions) error {
	c, err := NewClient(ctx, ClientConfig{DockerHost: dockerHost, LogStream: &opts})
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	return c.svc.Logs(ctx, projectName, &writerConsumer{out: out}, api.LogOptions{
		Follow:     opts.Follow,
		Tail:       opts.Tail,
		Since:      opts.Since,
		Timestamps: opts.Timestamps,
	})
}

func ListGlobalComposeContainers(ctx context.Context, dockerClient mobyClient.APIClient, dockerHost string) ([]mobyContainer.Summary, error) {
	cli := dockerClient
	if cli == nil {
		c, err := plainComposeClient(dockerHost)
		if err != nil {
			return nil, err
		}
		cli = c.dockerCli.Client()
	}

	filter := make(mobyClient.Filters)
	filter = filter.Add("label", "com.docker.compose.project")

	listResult, err := cli.ContainerList(ctx, mobyClient.ContainerListOptions{
		All:     true,
		Filters: filter,
	})
	if err != nil {
		return nil, err
	}

	return listResult.Items, nil
}

func FindComposeServiceContainerID(ctx context.Context, dockerHost, projectName, serviceName string) (string, error) {
	containers, err := ComposePs(ctx, types.ComposePsOptions{
		Project:    &composeTypes.Project{Name: projectName},
		DockerHost: dockerHost,
		Services:   []string{serviceName},
		All:        true,
	})
	if err != nil {
		return "", err
	}
	var firstMatch string
	for _, c := range containers {
		if c.Service != serviceName || c.Labels[JobRunLabel] != "" || c.Labels[api.OneoffLabel] == "True" {
			continue
		}
		firstMatch = cmp.Or(firstMatch, c.ID)
		if c.State == "running" {
			return c.ID, nil
		}
	}
	return firstMatch, nil
}

func FindComposeReplica(containers []mobyContainer.Summary, labels map[string]string) (mobyContainer.Summary, bool) {
	projectName := docker.ComposeProjectLabel(labels)
	serviceName := docker.ComposeServiceLabel(labels)
	if projectName == "" || serviceName == "" {
		return mobyContainer.Summary{}, false
	}
	number := strings.TrimSpace(labels[api.ContainerNumberLabel])
	for _, candidate := range containers {
		if docker.ComposeProjectLabel(candidate.Labels) != projectName || docker.ComposeServiceLabel(candidate.Labels) != serviceName {
			continue
		}
		if number != "" && strings.TrimSpace(candidate.Labels[api.ContainerNumberLabel]) != number {
			continue
		}
		return candidate, true
	}
	return mobyContainer.Summary{}, false
}

func FormatPorts(publishers []api.PortPublisher) []string {
	var ports []string
	for _, pub := range publishers {
		if pub.PublishedPort > 0 {
			ports = append(ports, fmt.Sprintf("%d:%d/%s", pub.PublishedPort, pub.TargetPort, pub.Protocol))
		} else {
			ports = append(ports, fmt.Sprintf("%d/%s", pub.TargetPort, pub.Protocol))
		}
	}
	return ports
}

func FormatDockerPorts(ports []mobyContainer.PortSummary) []string {
	var res []string
	for _, p := range ports {
		if p.PublicPort == 0 {
			res = append(res, fmt.Sprintf("%d/%s", p.PrivatePort, p.Type))
		} else {
			res = append(res, fmt.Sprintf("%d:%d/%s", p.PublicPort, p.PrivatePort, p.Type))
		}
	}
	return res
}

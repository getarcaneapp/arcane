package upgrade

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/config/schema"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/volumes"
)

var (
	containerName string
	targetImage   string
	pullImageRef  string
	autoDetect    bool

	UpgradeCmd = &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade an Arcane container to the latest version",
		Long: `Upgrade an Arcane container by pulling the latest image and recreating the container.
This command should be run from outside the container (e.g., from the host or another container).`,
		Example: `  # Auto-detect and upgrade the Arcane container
  arcane upgrade --auto

  # Upgrade a specific container
  arcane upgrade --container arcane

  # Upgrade to a specific image tag
  arcane upgrade --container arcane --image ghcr.io/getarcaneapp/manager:v1.2.3`,
		RunE: runUpgrade,
	}
)

func init() {
	UpgradeCmd.Flags().StringVarP(&containerName, "container", "c", "", "Name of the container to upgrade")
	UpgradeCmd.Flags().StringVarP(&targetImage, "image", "i", "", "Target image to upgrade to (defaults to current tag)")
	UpgradeCmd.Flags().StringVar(&pullImageRef, "pull-image", "", "Immutable reference to pull and tag as --image (defaults to --image)")
	UpgradeCmd.Flags().BoolVarP(&autoDetect, "auto", "a", false, "Auto-detect Arcane container")
}

func runUpgrade(cmd *cobra.Command, args []string) error {
	ctx := context.WithoutCancel(cmd.Context())

	logFile, err := SetupMessageOnlyLogFile(ctx, selfcontainer.UpgradeLogDirectory, "arcane-upgrade", slog.LevelInfo)
	if err != nil {
		slog.WarnContext(ctx, "Failed to setup file logging", "error", err)
	} else {
		slog.InfoContext(ctx, "Upgrade log file created", "path", logFile.Name())
	}

	dockerClient, err := mobyClient.New(mobyClient.FromEnv)
	if err != nil {
		return fmt.Errorf("failed to connect to Docker: %w", err)
	}
	defer func() { _ = dockerClient.Close() }()

	var targetContainer mobyContainer.InspectResponse
	if autoDetect || containerName == "" {
		slog.InfoContext(ctx, "Auto-detecting Arcane container...")
		targetContainer, err = findArcaneContainer(ctx, dockerClient)
		if err != nil {
			return fmt.Errorf("failed to find Arcane container: %w", err)
		}
		containerName = strings.TrimPrefix(targetContainer.Name, "/")
		slog.InfoContext(ctx, "Found Arcane container", "name", containerName, "id", targetContainer.ID[:12])
	} else {
		inspectResult, inspectErr := compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerName, mobyClient.ContainerInspectOptions{})
		if inspectErr != nil {
			return fmt.Errorf("failed to inspect container %s: %w", containerName, inspectErr)
		}
		targetContainer = inspectResult.Container
	}
	containerConfig := kit.FromPtr(targetContainer.Config)
	if labels.IsSwarmTask(containerConfig.Labels) {
		return common.ErrSwarmSelfUpgrade
	}
	env := map[string]string{}
	for _, entry := range containerConfig.Env {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	if config.DirectAgentRequested(func(name string) string {
		return env[name]
	}) && !strings.EqualFold(env["ARCANE_AGENT"], "true") {
		return fmt.Errorf("refusing to upgrade container %s: %w", containerName, config.ErrDirectAgentRemoved)
	}

	newImage := targetImage
	if newImage == "" {
		newImage = determineImageName(ctx, dockerClient, targetContainer)
		slog.InfoContext(ctx, "Determined image to pull", "image", newImage)
	}
	imageToPull := cmp.Or(strings.TrimSpace(pullImageRef), newImage)

	if pullErr := pullUpgradeImage(ctx, dockerClient, imageToPull, newImage); pullErr != nil {
		return fmt.Errorf("failed to prepare image: %w", pullErr)
	}

	same, pulledID := pulledImageAlreadyRunning(ctx, dockerClient, imageToPull, targetContainer.Image)
	if pulledID == "" {
		return fmt.Errorf("could not resolve pulled image %s; refusing to recreate", imageToPull)
	}
	if managerImageID := os.Getenv(selfcontainer.UpgradeImageIDEnv); managerImageID != "" && pulledID != managerImageID {
		return fmt.Errorf("image %s resolves to %s, expected %s; refusing to recreate", imageToPull, pulledID, managerImageID)
	}
	if same && targetContainer.Config != nil && strings.TrimSpace(targetContainer.Config.Image) == newImage {
		slog.InfoContext(ctx, "Image unchanged after pull; already up to date, skipping recreate",
			"container", containerName, "image", newImage, "imageId", pulledID)
		return nil
	}

	slog.InfoContext(ctx, "Starting container upgrade", "container", containerName)
	if upgradeContainerErr := UpgradeContainer(ctx, dockerClient, targetContainer, newImage, pulledID, nil); upgradeContainerErr != nil {
		return fmt.Errorf("failed to upgrade container: %w", upgradeContainerErr)
	}

	slog.InfoContext(ctx, "Upgrade completed successfully", "container", containerName, "image", newImage)
	return nil
}

func findArcaneContainer(ctx context.Context, dockerClient *mobyClient.Client) (mobyContainer.InspectResponse, error) {
	filter := make(mobyClient.Filters)
	filter = filter.Add("status", "running")

	containers, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{Filters: filter})
	if err != nil {
		return mobyContainer.InspectResponse{}, err
	}

	selfID, _ := cgroup.CurrentContainerID()
	slog.InfoContext(ctx, "Searching for Arcane container", "selfId", selfID, "totalContainers", len(containers.Items))

	now := time.Now()

	for _, c := range containers.Items {
		if shouldSkipContainer(ctx, c, selfID, now) {
			continue
		}

		inspectResult, containerInspectWithCompatibilityErr := compat.ContainerInspectWithCompatibility(ctx, dockerClient, c.ID, mobyClient.ContainerInspectOptions{})
		if containerInspectWithCompatibilityErr != nil {
			continue
		}
		inspect := inspectResult.Container

		if isAgentContainer(inspect) {
			slog.DebugContext(ctx, "Skipping agent container", "id", c.ID[:12], "names", c.Names)
			continue
		}

		containerLabels := kit.FromPtr(inspect.Config).Labels

		if labels.IsArcaneContainer(containerLabels) {
			slog.InfoContext(ctx, "Found Arcane container by label", "id", c.ID[:12], "image", c.Image, "names", c.Names)
			return inspect, nil
		}

		if isLegacyServerLabel(containerLabels) {
			slog.InfoContext(ctx, "Found Arcane container by legacy label", "id", c.ID[:12], "image", c.Image, "names", c.Names)
			return inspect, nil
		}

		if strings.Contains(strings.ToLower(c.Image), "arcane") {
			slog.InfoContext(ctx, "Found matching container by image name", "id", c.ID[:12], "image", c.Image, "names", c.Names)
			return inspect, nil
		}
	}

	return mobyContainer.InspectResponse{}, errors.New("no running Arcane container found")
}

func isLegacyServerLabel(containerLabels map[string]string) bool {
	for k, v := range containerLabels {
		if strings.EqualFold(k, labels.LabelArcaneLegacyServer) {
			return strings.EqualFold(strings.TrimSpace(v), "true")
		}
	}
	return false
}

func normalizeRecreatedArcaneLabels(containerLabels map[string]string) map[string]string {
	normalized := maps.Clone(containerLabels)
	if normalized == nil {
		return nil
	}
	if labels.IsArcaneContainer(containerLabels) || isLegacyServerLabel(containerLabels) {
		normalized[labels.LabelArcane] = "true"
	}
	if labels.IsArcaneAgentContainer(containerLabels) {
		normalized[labels.LabelArcaneAgent] = "true"
		normalized[labels.LabelArcane] = "true"
	}
	return normalized
}

func refreshRecreatedImageLabels(containerLabels, previousImageLabels, imageLabels map[string]string, imageDigest string) map[string]string {
	refreshed := maps.Clone(containerLabels)
	for key, value := range containerLabels {
		if !strings.HasPrefix(strings.ToLower(key), "org.opencontainers.image.") {
			continue
		}
		for previousKey, previousValue := range previousImageLabels {
			if strings.EqualFold(previousKey, key) && previousValue == value {
				delete(refreshed, key)
				break
			}
		}
	}

	for key, value := range imageLabels {
		if !strings.HasPrefix(strings.ToLower(key), "org.opencontainers.image.") {
			continue
		}
		preserved := false
		for existingKey := range refreshed {
			if strings.EqualFold(existingKey, key) {
				preserved = true
				break
			}
		}
		if preserved {
			continue
		}
		if refreshed == nil {
			refreshed = make(map[string]string)
		}
		refreshed[key] = value
	}

	projects.RefreshComposeImageLabel(refreshed, imageDigest)

	return refreshed
}

func refreshRecreatedContainerLabels(ctx context.Context, dockerClient *mobyClient.Client, containerLabels map[string]string, previousImage, targetImage string) map[string]string {
	imageInspect, imageInspectErr := dockerClient.ImageInspect(ctx, targetImage, mobyClient.ImageInspectWithManifests(true))
	if imageInspectErr != nil {
		imageInspect, imageInspectErr = dockerClient.ImageInspect(ctx, targetImage)
	}
	if imageInspectErr != nil {
		slog.WarnContext(ctx, "Could not inspect target image labels; preserving container OCI overrides",
			"image", targetImage,
			"error", imageInspectErr,
		)
		return maps.Clone(containerLabels)
	}

	imageLabels := map[string]string(nil)
	previousImageLabels := map[string]string(nil)
	if imageInspect.Config != nil {
		imageLabels = imageInspect.Config.Labels
		if hasOCIImageLabel(containerLabels) && strings.TrimSpace(previousImage) != "" {
			previousImageInspect, previousImageInspectErr := dockerClient.ImageInspect(ctx, previousImage)
			if previousImageInspectErr != nil {
				slog.WarnContext(ctx, "Could not inspect previous image labels; preserving existing OCI labels",
					"image", previousImage,
					"error", previousImageInspectErr,
				)
			} else if previousImageInspect.Config != nil {
				previousImageLabels = previousImageInspect.Config.Labels
			}
		}
	}
	return refreshRecreatedImageLabels(containerLabels, previousImageLabels, imageLabels, projects.ComposeImageDigest(imageInspect))
}

func hasOCIImageLabel(containerLabels map[string]string) bool {
	for key := range containerLabels {
		if strings.HasPrefix(strings.ToLower(key), "org.opencontainers.image.") {
			return true
		}
	}
	return false
}

func isAgentContainer(inspect mobyContainer.InspectResponse) bool {
	if inspect.Config == nil {
		return false
	}
	if inspect.Config.Labels != nil {
		for k, v := range inspect.Config.Labels {
			if strings.EqualFold(k, "com.getarcaneapp.arcane.agent") {
				return strings.EqualFold(strings.TrimSpace(v), "true")
			}
		}
	}
	return slices.ContainsFunc(inspect.Config.Env, func(env string) bool {
		name, value, _ := strings.Cut(env, "=")
		return (name == "AGENT_MODE" || name == "ARCANE_AGENT_MODE") && strings.EqualFold(value, "true")
	})
}

func shouldSkipContainer(ctx context.Context, c mobyContainer.Summary, selfID string, now time.Time) bool {
	// Skip ourselves (the upgrader container) by ID
	if selfID != "" && strings.HasPrefix(c.ID, selfID) {
		slog.InfoContext(ctx, "Skipping self by ID", "id", c.ID[:12], "names", c.Names)
		return true
	}

	// Skip very recently created containers (likely the upgrader)
	if c.Created > 0 {
		createdTime := time.Unix(c.Created, 0)
		age := now.Sub(createdTime)
		if age < 30*time.Second {
			slog.InfoContext(ctx, "Skipping recently created container", "id", c.ID[:12], "age", age, "names", c.Names)
			return true
		}
	}

	for _, name := range c.Names {
		if strings.Contains(strings.ToLower(name), "upgrader") {
			slog.InfoContext(ctx, "Skipping upgrader container by name", "name", name)
			return true
		}
	}

	return false
}

func determineImageName(ctx context.Context, dockerClient *mobyClient.Client, cont mobyContainer.InspectResponse) string {
	imageName, _, _ := strings.Cut(strings.TrimSpace(kit.FromPtr(cont.Config).Image), "@")

	if !hasExplicitTag(imageName) {
		if inferredName := inferImageNameFromDocker(ctx, dockerClient, cont.Image); inferredName != "" {
			imageName = inferredName
		}
	}

	if !hasExplicitTag(imageName) {
		imageName = kit.Ternary(imageName == "", "ghcr.io/getarcaneapp/manager:latest", imageName+":latest")
	}

	return imageName
}

func hasExplicitTag(ref string) bool {
	if ref == "" {
		return false
	}
	slash := strings.LastIndex(ref, "/")
	colon := strings.LastIndex(ref, ":")
	return colon > slash
}

func inferImageNameFromDocker(ctx context.Context, dockerClient *mobyClient.Client, imageID string) string {
	ii, err := dockerClient.ImageInspect(ctx, imageID)
	if err != nil {
		return ""
	}

	var arcaneNonLatest string
	var arcaneAny string

	for _, t := range ii.RepoTags {
		if t == "" || t == "<none>:<none>" {
			continue
		}

		t, _, _ = strings.Cut(t, "@")

		if strings.Contains(t, "arcane") {
			arcaneAny = cmp.Or(arcaneAny, t)
			if !strings.HasSuffix(t, ":latest") && arcaneNonLatest == "" {
				arcaneNonLatest = t
			}
		}
	}

	return cmp.Or(arcaneNonLatest, arcaneAny)
}

func pullUpgradeImage(ctx context.Context, dockerClient *mobyClient.Client, imageToPull, newImage string) error {
	pull := func(ctx context.Context) error {
		if os.Getenv(selfcontainer.UpgradeImageIDEnv) != "" {
			slog.InfoContext(ctx, "Using the image Arcane already pulled", "image", imageToPull)
			return nil
		}
		slog.InfoContext(ctx, "Pulling new image", "image", imageToPull)
		if err := errors.Join(imageref.Pull(ctx, dockerClient, imageToPull, mobyClient.ImagePullOptions{}, os.Stdout)); err != nil {
			return fmt.Errorf("failed to pull image: %w", err)
		}
		return nil
	}
	if imageToPull == newImage {
		return pull(ctx)
	}
	// A frozen pull is tagged back as the selected reference so the recreated
	// container keeps its tag instead of an immutable digest.
	return imageref.PullAsTag(ctx, dockerClient, imageToPull, newImage, pull)
}

func pulledImageAlreadyRunning(ctx context.Context, dockerClient *mobyClient.Client, imageRef, runningImageID string) (bool, string) {
	if runningImageID == "" {
		return false, ""
	}
	inspect, err := dockerClient.ImageInspect(ctx, imageRef)
	if err != nil {
		slog.WarnContext(ctx, "Could not inspect pulled image", "image", imageRef, "error", err)
		return false, ""
	}
	return inspect.ID == runningImageID, inspect.ID
}

func logPreservedBindMounts(ctx context.Context, hostConfig *mobyContainer.HostConfig, points []mobyContainer.MountPoint) {
	for _, point := range points {
		if point.Type != mobyMount.TypeBind || point.Destination == "" {
			continue
		}
		path := point.Source + ":" + point.Destination
		if slices.ContainsFunc(hostConfig.Mounts, func(m mobyMount.Mount) bool {
			return m.Type == mobyMount.TypeBind && m.Target == point.Destination
		}) || slices.ContainsFunc(hostConfig.Binds, func(bind string) bool {
			return bind == path || strings.HasPrefix(bind, path+":")
		}) {
			slog.InfoContext(ctx, "Preserving bind mount", "destination", point.Destination)
		}
	}
}

func UpgradeContainer(ctx context.Context, dockerClient *mobyClient.Client, oldContainer mobyContainer.InspectResponse, newImage, expectedImageID string, environment map[string]string) error {
	originalName := strings.TrimPrefix(oldContainer.Name, "/")
	oldName := fmt.Sprintf("%s-old-%d", originalName, time.Now().UnixNano())

	if oldContainer.Config == nil {
		return fmt.Errorf("container %s inspection has no config; refusing to recreate", originalName)
	}

	containerConfig := *oldContainer.Config
	containerConfig.Image = newImage
	containerConfig.Labels = normalizeRecreatedArcaneLabels(containerConfig.Labels)
	containerConfig.Env = applyRecoveredEnvironment(containerConfig.Env, environment)

	containerConfig.Labels = refreshRecreatedContainerLabels(ctx, dockerClient, containerConfig.Labels, oldContainer.Image, cmp.Or(expectedImageID, newImage))

	hostConfig, sanitizedMemorySwappiness, engineInfo, err := compat.PrepareRecreateHostConfigForEngine(ctx, dockerClient, oldContainer.ID, oldContainer.HostConfig)
	if err != nil {
		return fmt.Errorf("prepare host config: %w", err)
	}
	if sanitizedMemorySwappiness {
		slog.InfoContext(ctx, "Stripped unsupported host config field for recreate",
			"container", originalName,
			"containerId", oldContainer.ID,
			"engine", engineInfo.Name,
			"cgroupVersion", engineInfo.CgroupVersion,
			"field", "memorySwappiness",
		)
	}

	// Pin every attached volume to its resolved name so the recreated container
	// keeps its data instead of receiving fresh anonymous volumes (#3953).
	if hostConfig == nil {
		hostConfig = &mobyContainer.HostConfig{}
	}
	hostConfig.Binds, hostConfig.Mounts, err = volumes.PreserveMounts(ctx, volumes.PreserveMountsOptions{
		Platform:    oldContainer.Platform,
		Binds:       hostConfig.Binds,
		Mounts:      hostConfig.Mounts,
		MountPoints: oldContainer.Mounts,
	})
	if err != nil {
		return fmt.Errorf("preserve volumes of container %s: %w", originalName, err)
	}

	logPreservedBindMounts(ctx, hostConfig, oldContainer.Mounts)

	nm := hostConfig.NetworkMode
	if nm.IsHost() || nm.IsContainer() {
		containerConfig.Hostname = ""
		containerConfig.Domainname = ""
	}

	if looksLikeContainerID(containerConfig.Hostname) {
		slog.DebugContext(ctx, "Clearing auto-generated hostname", "oldHostname", containerConfig.Hostname)
		containerConfig.Hostname = ""
	}

	if nm.IsContainer() {
		containerConfig.ExposedPorts = nil
		hostConfig.PortBindings = nil
		hostConfig.PublishAllPorts = false
	}

	var (
		apiVersion    string
		networkConfig *mobyNetwork.NetworkingConfig
	)
	if !nm.IsContainer() {
		apiVersion = compat.DetectDockerAPIVersion(ctx, dockerClient)
		if apiVersion != "" && !compat.IsDockerAPIVersionAtLeast(apiVersion, compat.NetworkScopedMacAddressMinAPIVersion) {
			slog.InfoContext(ctx, "daemon API does not support per-network mac-address on create; stripping endpoint mac addresses",
				"dockerApiVersion", apiVersion,
				"minimumRequiredApiVersion", compat.NetworkScopedMacAddressMinAPIVersion,
			)
		}

		var endpoints map[string]*mobyNetwork.EndpointSettings
		if oldContainer.NetworkSettings != nil {
			endpoints = oldContainer.NetworkSettings.Networks
		}

		networkConfig = &mobyNetwork.NetworkingConfig{
			EndpointsConfig: compat.SanitizeContainerCreateEndpointSettingsForDockerAPI(endpoints, apiVersion),
		}
		hostConfig.NetworkMode = selfcontainer.AttachedNetworkMode(hostConfig.NetworkMode, networkConfig.EndpointsConfig)
		if !nm.IsHost() && !nm.IsNone() {
			for _, name := range slices.Sorted(maps.Keys(networkConfig.EndpointsConfig)) {
				slog.InfoContext(ctx, "Preserving network", "network", name)
			}
		}
	}

	fmt.Println("PROGRESS:65:Renaming old container")
	slog.InfoContext(ctx, "Renaming old container", "from", originalName, "to", oldName)
	if _, containerRenameErr := dockerClient.ContainerRename(ctx, oldContainer.ID, mobyClient.ContainerRenameOptions{NewName: oldName}); containerRenameErr != nil {
		return fmt.Errorf("rename old container: %w", containerRenameErr)
	}

	fmt.Println("PROGRESS:70:Stopping old container")
	slog.InfoContext(ctx, "Stopping old container", "name", oldName)
	// Allow graceful shutdown and longer finite timeouts, but never wait forever.
	stopTimeout := max(40, kit.FromPtr(oldContainer.Config.StopTimeout))
	if _, containerStopErr := dockerClient.ContainerStop(ctx, oldContainer.ID, mobyClient.ContainerStopOptions{Timeout: &stopTimeout}); containerStopErr != nil {
		_, _ = dockerClient.ContainerRename(ctx, oldContainer.ID, mobyClient.ContainerRenameOptions{NewName: originalName})
		return fmt.Errorf("stop old container: %w", containerStopErr)
	}

	fmt.Println("PROGRESS:75:Creating new container")
	slog.InfoContext(ctx, "Creating new container", "name", originalName)
	resp, err := compat.ContainerCreateWithCompatibility(ctx, dockerClient, compat.CreateRequest{
		Options: mobyClient.ContainerCreateOptions{
			Config:           &containerConfig,
			HostConfig:       hostConfig,
			NetworkingConfig: networkConfig,
			Name:             originalName,
		},
		APIVersion: apiVersion,
	})
	if err != nil {
		slog.ErrorContext(ctx, "Failed to create new container; rolling back", "name", originalName, "error", err)
		_, _ = dockerClient.ContainerStart(ctx, oldContainer.ID, mobyClient.ContainerStartOptions{})
		_, _ = dockerClient.ContainerRename(ctx, oldContainer.ID, mobyClient.ContainerRenameOptions{NewName: originalName})
		return fmt.Errorf("create new container: %w", err)
	}

	// Docker resolves the tag at creation. Inspect the created container so a
	// concurrent pull cannot cause an unselected image to start.
	if expectedImageID != "" {
		created, inspectErr := compat.ContainerInspectWithCompatibility(ctx, dockerClient, resp.ID, mobyClient.ContainerInspectOptions{})
		if inspectErr != nil {
			err = fmt.Errorf("inspect new container image: %w", inspectErr)
		} else if created.Container.Image != expectedImageID {
			err = fmt.Errorf("new container uses image %s, expected %s", created.Container.Image, expectedImageID)
		}
	}
	if err == nil {
		fmt.Println("PROGRESS:80:Starting new container")
		slog.InfoContext(ctx, "Starting new container", "id", resp.ID[:12])
		if _, startErr := dockerClient.ContainerStart(ctx, resp.ID, mobyClient.ContainerStartOptions{}); startErr != nil {
			err = fmt.Errorf("start new container: %w", startErr)
		}
	}
	if err != nil {
		slog.ErrorContext(ctx, "Failed to start new container; rolling back", "name", originalName, "error", err)
		if _, removeErr := dockerClient.ContainerRemove(ctx, resp.ID, mobyClient.ContainerRemoveOptions{Force: true}); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove new container: %w", removeErr))
		}
		if _, startErr := dockerClient.ContainerStart(ctx, oldContainer.ID, mobyClient.ContainerStartOptions{}); startErr != nil {
			err = errors.Join(err, fmt.Errorf("restart old container: %w", startErr))
		}
		if _, renameErr := dockerClient.ContainerRename(ctx, oldContainer.ID, mobyClient.ContainerRenameOptions{NewName: originalName}); renameErr != nil {
			err = errors.Join(err, fmt.Errorf("restore old container name: %w", renameErr))
		}
		return err
	}

	fmt.Println("PROGRESS:85:Waiting for container to start")
	time.Sleep(2 * time.Second)

	fmt.Println("PROGRESS:90:Removing old container")
	slog.InfoContext(ctx, "Removing old container", "id", oldContainer.ID[:12])
	if _, containerRemoveErr := dockerClient.ContainerRemove(ctx, oldContainer.ID, mobyClient.ContainerRemoveOptions{}); containerRemoveErr != nil {
		slog.WarnContext(ctx, "Failed to remove old container", "name", oldName, "id", oldContainer.ID[:12], "error", containerRemoveErr)
		fmt.Printf("PROGRESS:95:Upgrade complete (warning: failed to remove old container %s: %v)\n", oldName, containerRemoveErr)
		return nil
	}

	fmt.Println("PROGRESS:95:Upgrade complete")

	return nil
}

func applyRecoveredEnvironment(current []string, recovered map[string]string) []string {
	renamed := schema.RenamedEnv()
	present := make(map[string]struct{}, len(current))
	for _, entry := range current {
		name, _, _ := strings.Cut(entry, "=")
		present[name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(recovered))
	updated := make([]string, 0, len(current)+len(recovered))
	for _, entry := range current {
		name, value, found := strings.Cut(entry, "=")
		if !found {
			updated = append(updated, entry)
			continue
		}
		for _, suffix := range []string{"", "__FILE", "_FILE"} {
			base, ok := strings.CutSuffix(name, suffix)
			target, legacy := renamed[base]
			if !ok || !legacy {
				continue
			}
			if _, exists := present[target+suffix]; !exists {
				name = target + suffix
				entry = name + "=" + value
			}
			break
		}
		if baseName, ok := strings.CutSuffix(name, "__FILE"); ok {
			if _, localOk := recovered[baseName]; localOk {
				continue
			}
		}
		if baseName, ok := strings.CutSuffix(name, "_FILE"); ok {
			if _, localOk2 := recovered[baseName]; localOk2 {
				continue
			}
		}
		if replacement, ok := recovered[name]; ok {
			updated = append(updated, name+"="+replacement)
			seen[name] = struct{}{}
		} else {
			updated = append(updated, entry)
		}
	}
	for name, value := range recovered {
		if _, ok := seen[name]; !ok {
			updated = append(updated, name+"="+value)
		}
	}
	return updated
}

func looksLikeContainerID(s string) bool {
	if len(s) != 12 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

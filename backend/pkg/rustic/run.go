package rustic

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"time"
	"uuid"

	cerrdefs "github.com/containerd/errdefs"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"

	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
)

type ExitError struct {
	Message string
	Code    int64
}

const ExitIncompleteSnapshot int64 = 3

func (e *ExitError) Error() string {
	return fmt.Sprintf("rustic exited with code %d: %s", e.Code, e.Message)
}

func Run(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	password string,
	command, environment []string,
	mounts []mobyMount.Mount,
	networkMode mobyContainer.NetworkMode,
	extraNetworks ...string,
) (output string, runErr error) {
	if _, err := dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{Name: CacheVolume, Labels: volumes.Labels()}); err != nil {
		return "", fmt.Errorf("failed to provision Rustic cache volume: %w", err)
	}
	// Secrets go in files copied into the container: inspect exposes Config.Env to any containers:read user.
	env := []string{
		"RUSTIC_PASSWORD_FILE=/" + secretsDir + "/password",
		"RUSTIC_NO_PROGRESS=true",
		"RUSTIC_LOG_LEVEL=error",
		"RUSTIC_CACHE_DIR=/cache",
	}
	secrets := map[string][]byte{"password": []byte(password)}
	var credentials strings.Builder
	var remote string
	for _, entry := range environment {
		switch name, value, _ := strings.Cut(entry, "="); name {
		case "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY":
			fmt.Fprintf(&credentials, "%s = %s\n", strings.ToLower(name), value)
		case remotestore.Environment:
			remote = value
		default:
			env = append(env, entry)
		}
	}
	if remote != "" {
		var options remotestore.Options
		if err := json.Unmarshal([]byte(remote), &options); err != nil {
			return "", fmt.Errorf("failed to read the backup destination: %w", err)
		}
		address, mode, networks, err := remoteNetwork(ctx, dockerClient, networkMode, extraNetworks)
		if err != nil {
			return "", err
		}
		networkMode, extraNetworks = mode, networks
		store, err := remotestore.Open(ctx, options)
		if err != nil {
			return "", fmt.Errorf("failed to connect to the backup destination: %w", err)
		}
		defer func() { _ = store.Close() }()
		location, stop, err := remotestore.Serve(ctx, store, address)
		if err != nil {
			return "", err
		}
		defer func() {
			if stopErr := stop(); runErr != nil && stopErr != nil {
				runErr = fmt.Errorf("%w: %w", runErr, stopErr)
			}
		}()
		env = append(env, "RUSTIC_USE_PROFILE=/"+secretsDir+"/repository")
		secrets["repository.toml"] = []byte("[repository]\nrepository = \"rest:" + location + "\"\n")
	}
	// Config.Cmd is as readable as Config.Env, so a replacement password moves to a file too.
	command = slices.Clone(command)
	if i := slices.Index(command, "--new-password"); i >= 0 && i+1 < len(command) {
		secrets["new-password"] = []byte(command[i+1])
		command[i], command[i+1] = "--new-password-file", "/"+secretsDir+"/new-password"
	}
	if credentials.Len() > 0 {
		env = append(env, "AWS_SHARED_CREDENTIALS_FILE=/"+secretsDir+"/credentials")
		secrets["credentials"] = []byte("[default]\n" + credentials.String())
	}
	remove := func(containerID string) {
		// Keep caller locks and stopped consumers protected until removal is confirmed.
		// Request cancellation cannot prove that Rustic has stopped writing.
		cleanupCtx := context.WithoutCancel(ctx)
		for {
			attemptCtx, cancel := context.WithTimeout(cleanupCtx, timeouts.DefaultDockerAPI)
			_, containerRemoveErr := dockerClient.ContainerRemove(attemptCtx, containerID, volumes.RemoveOptions())
			cancel()
			if containerRemoveErr == nil || cerrdefs.IsNotFound(containerRemoveErr) {
				return
			}
			slog.WarnContext(cleanupCtx, "failed to remove Rustic container, retrying", "containerId", containerID, "error", containerRemoveErr)
			time.Sleep(5 * time.Second)
		}
	}
	image := Image()
	// Windows cannot copy into a volume of a stopped container, so there the secrets are copied into
	// the Rustic container itself before it starts.
	var secretsVolume string
	if runtime.GOOS != "windows" {
		name, removeSecrets, err := provisionSecretsVolume(ctx, dockerClient, image, secrets, remove)
		if err != nil {
			return "", err
		}
		// Deferred first so it runs last, once the Rustic container no longer uses the volume.
		defer removeSecrets()
		secretsVolume = name
	}
	allMounts := append([]mobyMount.Mount{}, mounts...)
	allMounts = append(allMounts,
		mobyMount.Mount{Type: mobyMount.TypeVolume, Source: CacheVolume, Target: "/cache"},
	)
	if secretsVolume != "" {
		allMounts = append(allMounts, mobyMount.Mount{Type: mobyMount.TypeVolume, Source: secretsVolume, Target: "/" + secretsDir, ReadOnly: true})
	}
	var networking *mobyNetwork.NetworkingConfig
	if len(extraNetworks) > 0 {
		endpoints := map[string]*mobyNetwork.EndpointSettings{string(networkMode): {}}
		for _, name := range extraNetworks {
			endpoints[name] = &mobyNetwork.EndpointSettings{}
		}
		networking = &mobyNetwork.NetworkingConfig{EndpointsConfig: endpoints}
	}
	if runtime.GOOS == "windows" {
		command, env, allMounts = windowsContainerPaths(command, env, allMounts)
	}
	created, err := dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
		NetworkingConfig: networking,
		Config: &mobyContainer.Config{
			Image:  image,
			Cmd:    command,
			Env:    env,
			Labels: volumes.Labels(),
		},
		HostConfig: volumes.HostConfig(volumes.HelperHost{
			Image:       image,
			Mounts:      allMounts,
			NetworkMode: networkMode,
			Keep:        true,
		}),
	})
	if err != nil {
		return "", fmt.Errorf("failed to create Rustic container: %w", err)
	}
	defer remove(created.ID)
	if secretsVolume == "" {
		if copyErr := copySecretsToWindowsContainer(ctx, dockerClient, created.ID, secrets); copyErr != nil {
			return "", copyErr
		}
	}
	if _, containerStartErr := dockerClient.ContainerStart(ctx, created.ID, mobyClient.ContainerStartOptions{}); containerStartErr != nil {
		return "", fmt.Errorf("failed to start Rustic container: %w", containerStartErr)
	}
	wait := dockerClient.ContainerWait(ctx, created.ID, mobyClient.ContainerWaitOptions{Condition: mobyContainer.WaitConditionNotRunning})
	var status mobyContainer.WaitResponse
	select {
	case operationErr := <-wait.Error:
		if operationErr != nil {
			return "", fmt.Errorf("failed to wait for Rustic container: %w", operationErr)
		}
	case status = <-wait.Result:
	}
	logs, err := dockerClient.ContainerLogs(ctx, created.ID, mobyClient.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return "", fmt.Errorf("failed to read Rustic output: %w", err)
	}
	defer func() { _ = logs.Close() }()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if stdCopyErr := docker.WaitStdCopy(docker.StartStdCopy(logs, &stdout, &stderr)); stdCopyErr != nil {
		return "", fmt.Errorf("failed to decode Rustic output: %w", stdCopyErr)
	}
	if status.StatusCode != 0 {
		return stdout.String(), &ExitError{
			Message: cmp.Or(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String())),
			Code:    status.StatusCode,
		}
	}
	return stdout.String(), nil
}

// provisionSecretsVolume returns a volume holding secrets and the func that removes it.
// Some Docker 29 releases cannot copy into a container that has a file mounted inside a read-only mount,
// as system backups do, so the secrets are copied into a volume through a holder with no other mounts.
func provisionSecretsVolume(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	image string,
	secrets map[string][]byte,
	removeContainer func(containerID string),
) (string, func(), error) {
	name := SecretsVolumePrefix + uuid.New().String()
	if _, err := dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{Name: name, Labels: volumes.Labels()}); err != nil {
		return "", nil, fmt.Errorf("failed to create Rustic secrets volume: %w", err)
	}
	removeVolume := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerAPI)
		defer cancel()
		if _, err := dockerClient.VolumeRemove(cleanupCtx, name, mobyClient.VolumeRemoveOptions{Force: true}); err != nil {
			slog.WarnContext(cleanupCtx, "failed to remove Rustic secrets volume", "volume", name, "error", err)
		}
	}
	holder, err := dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
		Config: &mobyContainer.Config{Image: image, NetworkDisabled: true, Labels: volumes.Labels()},
		HostConfig: &mobyContainer.HostConfig{
			Mounts: []mobyMount.Mount{{Type: mobyMount.TypeVolume, Source: name, Target: "/" + secretsDir}},
		},
	})
	if err != nil {
		removeVolume()
		return "", nil, fmt.Errorf("failed to create Rustic secrets holder: %w", err)
	}
	cleanup := func() {
		removeContainer(holder.ID)
		removeVolume()
	}
	// Podman resolves the volume from the copy destination, not the paths inside the archive.
	if copyErr := docker.CopyToContainer(ctx, dockerClient, holder.ID, "/"+secretsDir, secrets); copyErr != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to provide Rustic secrets: %w", copyErr)
	}
	return name, cleanup, nil
}

func copySecretsToWindowsContainer(ctx context.Context, dockerClient *mobyClient.Client, containerID string, secrets map[string][]byte) error {
	// The env and command keep /arcane-secrets, which Windows resolves on the C: drive.
	files := make(map[string][]byte, len(secrets))
	for name, content := range secrets {
		files[secretsDir+"/"+name] = content
	}
	if err := docker.CopyToContainer(ctx, dockerClient, containerID, `C:\`, files); err != nil {
		return fmt.Errorf("failed to provide Rustic secrets: %w", err)
	}
	return nil
}

func remoteNetwork(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	networkMode mobyContainer.NetworkMode,
	extraNetworks []string,
) (string, mobyContainer.NetworkMode, []string, error) {
	if !selfcontainer.RunningInContainer() {
		return "127.0.0.1", "host", nil, nil
	}
	if networkMode.IsContainer() || networkMode.IsHost() {
		return "127.0.0.1", networkMode, extraNetworks, nil
	}
	arcane, err := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
	if err != nil {
		return "", "", nil, fmt.Errorf("failed to find Arcane's network for Rustic: %w", err)
	}
	network := cmp.Or(string(networkMode), "bridge")
	endpoint := kit.FromPtr(kit.FromPtr(arcane.NetworkSettings).Networks[network])
	address := cmp.Or(endpoint.IPAddress, endpoint.GlobalIPv6Address)
	if !address.IsValid() {
		return "", "", nil, fmt.Errorf("no address on the network %q lets Rustic reach Arcane; SFTP and Google Drive backups need Arcane on a bridge network", network)
	}
	return address.String(), networkMode, extraNetworks, nil
}

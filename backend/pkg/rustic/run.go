package rustic

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/docker"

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

func Run(ctx context.Context, dockerClient *mobyClient.Client, password string, command, environment []string, mounts []mobyMount.Mount, networkMode mobyContainer.NetworkMode) (string, error) {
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
	secrets := map[string][]byte{secretsDir + "/password": []byte(password)}
	var credentials strings.Builder
	for _, entry := range environment {
		switch name, value, _ := strings.Cut(entry, "="); name {
		case "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY":
			fmt.Fprintf(&credentials, "%s = %s\n", strings.ToLower(name), value)
		default:
			env = append(env, entry)
		}
	}
	// Config.Cmd is as readable as Config.Env, so a replacement password moves to a file too.
	command = slices.Clone(command)
	if i := slices.Index(command, "--new-password"); i >= 0 && i+1 < len(command) {
		secrets[secretsDir+"/new-password"] = []byte(command[i+1])
		command[i], command[i+1] = "--new-password-file", "/"+secretsDir+"/new-password"
	}
	if credentials.Len() > 0 {
		env = append(env, "AWS_SHARED_CREDENTIALS_FILE=/"+secretsDir+"/credentials")
		secrets[secretsDir+"/credentials"] = []byte("[default]\n" + credentials.String())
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
	// Some Docker 29 releases cannot copy into a container that has a file mounted inside a read-only mount,
	// as system backups do, so the secrets go into a mount-free holder's volume that Rustic borrows.
	holder, err := dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
		Config: &mobyContainer.Config{
			Image:           DefaultImage,
			Volumes:         map[string]struct{}{"/" + secretsDir: {}},
			NetworkDisabled: true,
			Labels:          volumes.Labels(),
		},
	})
	if err != nil {
		return "", fmt.Errorf("failed to create Rustic secrets holder: %w", err)
	}
	// Deferred first so it runs last: the secrets volume is only removed once Rustic no longer uses it.
	defer remove(holder.ID)
	if copyErr := docker.CopyToContainer(ctx, dockerClient, holder.ID, "/", secrets); copyErr != nil {
		return "", fmt.Errorf("failed to provide Rustic secrets: %w", copyErr)
	}
	allMounts := append([]mobyMount.Mount{}, mounts...)
	allMounts = append(allMounts, mobyMount.Mount{Type: mobyMount.TypeVolume, Source: CacheVolume, Target: "/cache"})
	created, err := dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
		Config: &mobyContainer.Config{
			Image:  DefaultImage,
			Cmd:    command,
			Env:    env,
			Labels: volumes.Labels(),
		},
		HostConfig: volumes.HostConfig(volumes.HelperHost{
			Image:       DefaultImage,
			Mounts:      allMounts,
			VolumesFrom: []string{holder.ID + ":ro"},
			NetworkMode: networkMode,
			Keep:        true,
		}),
	})
	if err != nil {
		return "", fmt.Errorf("failed to create Rustic container: %w", err)
	}
	defer remove(created.ID)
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

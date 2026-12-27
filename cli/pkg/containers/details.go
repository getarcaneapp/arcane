package containers

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func renderContainer(cmd *cobra.Command, c *client.Client, data *types.ContainerDetails) error {
	hostname := data.Config.Hostname
	if data.Labels["com.docker.swarm.task.id"] != "" {
		hostnames, err := c.PostJSON[map[string]string](cmd.Context(), clitypes.ContainersSwarmHostnames(c.EnvID()), map[string][]string{"containerIds": {data.ID}})
		if err != nil {
			return fmt.Errorf("failed to get the task's hostname: %w", err)
		}
		hostname = cmp.Or(hostnames.Data[data.ID], hostname)
	}
	compose, update := kit.FromPtr(data.ComposeInfo), kit.FromPtr(data.UpdateInfo)

	output.Header("Container Details")
	output.KeyValue("ID", data.ID)
	output.KeyValue("Name", data.Name)
	output.KeyValue("Image", data.Image)
	output.KeyValue("State", data.State.Status)
	output.KeyValue("Health", kit.FromPtr(data.State.Health).Status)
	output.KeyValue("Created", data.Created)
	if data.State.Running {
		output.KeyValue("Started", data.State.StartedAt)
	} else if finished, err := time.Parse(time.RFC3339Nano, data.State.FinishedAt); err == nil && !finished.IsZero() {
		output.KeyValue("Stopped", finished)
		output.KeyValue("Exit code", data.State.ExitCode)
	}
	output.KeyValue("Project", compose.ProjectName)
	output.KeyValue("Service", compose.ServiceName)
	output.KeyValue("Update available", kit.Ternary(update.HasUpdate, cmp.Or(update.LatestVersion, "Yes"), ""))
	output.KeyValue("Auto-update", data.AutoUpdateEnabled)

	output.KeyValue("Command", strings.Join(slices.Concat(data.Config.Entrypoint, data.Config.Cmd), " "))
	output.KeyValue("Hostname", hostname)
	output.KeyValue("User", data.Config.User)
	output.KeyValue("Working directory", data.Config.WorkingDir)
	output.KeyValue("Restart policy", data.HostConfig.RestartPolicy)
	if data.HostConfig.Memory > 0 {
		output.KeyValue("Memory limit", output.Bytes(data.HostConfig.Memory))
	}
	if data.HostConfig.NanoCPUs > 0 {
		output.KeyValue("CPU limit", strconv.FormatFloat(float64(data.HostConfig.NanoCPUs)/1e9, 'g', 4, 64))
	}
	if data.HostConfig.Privileged {
		output.KeyValue("Privileged", true)
	}

	for _, port := range data.Ports {
		inside := fmt.Sprintf("%d/%s", port.PrivatePort, port.Type)
		output.KeyValue("Port", kit.Ternary(port.PublicPort > 0, net.JoinHostPort(port.IP, strconv.Itoa(port.PublicPort))+" -> "+inside, inside+" (not published)"))
	}
	for _, name := range slices.Sorted(maps.Keys(data.NetworkSettings.Networks)) {
		endpoint := data.NetworkSettings.Networks[name]
		addresses := slices.DeleteFunc([]string{endpoint.IPAddress, endpoint.GlobalIPv6Address}, func(address string) bool { return address == "" })
		output.KeyValue("Network", strings.TrimSpace(name+" "+strings.Join(addresses, " ")))
	}
	for _, mount := range data.Mounts {
		output.KeyValue("Mount", cmp.Or(mount.Name, mount.Source, mount.Type)+" -> "+mount.Destination+kit.Ternary(mount.RW, "", " (read-only)"))
	}
	return nil
}

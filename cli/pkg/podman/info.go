package podman

import (
	"cmp"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newInfoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "info",
		Short:        "Show the Podman host, storage and registry setup",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanInfo]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanInfo(c.EnvID()),
				FailureMessage: "failed to get Podman info",
				Render:         renderInfo,
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func renderInfo(info types.PodmanInfo) error {
	host, store := info.Host, info.Store
	ociVersion, _, _ := strings.Cut(host.OCIRuntime.Version, "\n")

	output.Header("Podman Host")
	output.KeyValue("Hostname", host.Hostname)
	output.KeyValue("Podman version", info.Version.Version)
	output.KeyValue("Operating system", strings.TrimSpace(host.Distribution.Distribution+" "+host.Distribution.Version))
	output.KeyValue("Kernel", host.Kernel)
	output.KeyValue("Architecture", cmp.Or(info.Version.OsArch, host.Arch))
	output.KeyValue("Uptime", host.Uptime)
	output.KeyValue("CPUs", host.CPUs)
	output.KeyValue("Memory", fmt.Sprintf("%s free of %s", output.Bytes(host.MemFree), output.Bytes(host.MemTotal)))
	if host.SwapTotal > 0 {
		output.KeyValue("Swap", fmt.Sprintf("%s free of %s", output.Bytes(host.SwapFree), output.Bytes(host.SwapTotal)))
	}

	output.Header("Runtime")
	output.KeyValue("Rootless", host.Security.Rootless)
	output.KeyValue("OCI runtime", cmp.Or(ociVersion, host.OCIRuntime.Name))
	output.KeyValue("Network", cmp.Or(host.NetworkBackendInfo.Version, host.NetworkBackend))
	output.KeyValue("Cgroups", strings.TrimSpace(host.CgroupVersion+" "+host.CgroupManager))
	output.KeyValue("Log driver", host.LogDriver)
	output.KeyValue("SELinux", kit.Ternary(host.Security.SELinuxEnabled, "Enabled", "Disabled"))
	output.KeyValue("AppArmor", kit.Ternary(host.Security.AppArmorEnabled, "Enabled", "Disabled"))
	output.KeyValue("Seccomp", kit.Ternary(host.Security.SeccompEnabled, "Enabled", "Disabled"))

	output.Header("Storage")
	output.KeyValue("Driver", store.GraphDriverName)
	output.KeyValue("Storage path", store.GraphRoot)
	output.KeyValue("Volume path", store.VolumePath)
	output.KeyValue("Images", store.ImageStore.Number)
	output.KeyValue("Containers", fmt.Sprintf("%d (%d running, %d paused, %d stopped)",
		store.ContainerStore.Number, store.ContainerStore.Running, store.ContainerStore.Paused, store.ContainerStore.Stopped))
	output.KeyValue("Search registries", info.Registries.Search)
	return nil
}

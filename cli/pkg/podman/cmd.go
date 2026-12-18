package podman

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "podman",
		Aliases:  []string{"pm"},
		Synopsis: "Manage Podman pods, quadlets, kube YAML, and secrets",
		Commands: cli.Commands{
			newStatusCmd(),
			newAutoUpdateCmd(),
			newPodsCmd(),
			newQuadletsCmd(),
			newKubeCmd(),
			newSecretsCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newStatusCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "status",
		Synopsis: "Show Podman detection and capabilities",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanStatus]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanStatus(c.EnvID()),
				FailureMessage: "failed to get Podman status",
				Render: func(data types.PodmanStatus) error {
					if !data.Detected {
						output.Info("Podman was not detected on this agent")
						return nil
					}
					output.Header("Podman Status")
					output.KeyValue("Version", data.Version)
					output.KeyValue("API version", data.APIVersion)
					output.KeyValue("Rootless", kit.Ternary(data.Rootless, "Yes", "No"))
					output.KeyValue("Quadlets", kit.Ternary(data.QuadletsSupported, "Supported", "Unsupported"))
					output.KeyValue("Quadlet apps", kit.Ternary(data.QuadletAppsSupported, "Supported", "Unsupported"))
					output.KeyValue("Auto-update mode", data.AutoUpdateMode)
					output.KeyValue("systemd", kit.Ternary(data.SystemdAvailable, string(data.SystemdScope), "Unavailable"))
					if data.SystemdReason != "" {
						output.KeyValue("systemd reason", data.SystemdReason)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newAutoUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "autoupdate",
		Aliases:  []string{"auto-update"},
		Synopsis: "Run podman auto-update",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "dry-run", Usage: "Report pending updates without applying them"},
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Skip the confirmation prompt"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				dryRun bool
				force  bool
			}{
				dryRun: cmd.Flag[bool]("dry-run"),
				force:  cmd.Flag[bool]("force"),
			}

			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to auto-update Podman containers?", Force: opts.force || opts.dryRun})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanAutoUpdateResult]{
				Method:         http.MethodPost,
				Path:           internaltypes.PodmanAutoUpdate(c.EnvID()),
				Body:           types.PodmanAutoUpdateOptions{DryRun: opts.dryRun},
				FailureMessage: "failed to run Podman auto-update",
				Render: func(data types.PodmanAutoUpdateResult) error {
					output.Header("Podman Auto-Update")
					output.KeyValue("Mode", data.Mode)
					if data.Unit != nil {
						output.KeyValue("Unit", data.Unit.Name)
						output.KeyValue("State", data.Unit.ActiveState+"/"+data.Unit.SubState)
					}
					for _, message := range data.Errors {
						output.Warning("%s", message)
					}
					if len(data.Reports) > 0 {
						rows := make([][]string, len(data.Reports))
						for i, report := range data.Reports {
							rows[i] = []string{
								report.ContainerName,
								report.ImageName,
								report.Policy,
								report.SystemdUnit,
								report.Updated,
							}
						}
						if printErr := cmdutil.PrintTable(cmd, []string{"CONTAINER", "IMAGE", "POLICY", "UNIT", "UPDATED"}, rows); printErr != nil {
							return printErr
						}
					}
					if len(data.Errors) > 0 {
						return fmt.Errorf("auto-update reported %d error(s)", len(data.Errors))
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func searchPodman[S any](ctx context.Context, c *client.Client, path string, matches func(S) bool) ([]S, error) {
	result, err := c.GetJSON[[]S](ctx, fmt.Sprintf("%s?limit=%d", path, cmdutil.ShowAllLimit))
	if statusErr, ok := errors.AsType[*client.StatusError](err); ok && statusErr.StatusCode == http.StatusBadRequest {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(result.Data, func(item S) bool {
		return !matches(item)
	}), nil
}

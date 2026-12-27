package podman

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var updateStates = map[string]string{
	"true":        "updated",
	"false":       "up to date",
	"pending":     "update available",
	"rolled back": "failed, rolled back",
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "podman",
		Aliases: []string{"pm"},
		Short:   "Manage Podman pods, quadlets, kube YAML, and secrets",
	}
	cmd.AddCommand(
		newStatusCmd(),
		newInfoCmd(),
		newAutoUpdateCmd(),
		newPodsCmd(),
		newQuadletsCmd(),
		newKubeCmd(),
		newSecretsCmd(),
	)
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	skipDockerAgents(cmd)
	return cmd
}

func skipDockerAgents(parent *cobra.Command) {
	for _, cmd := range parent.Commands() {
		skipDockerAgents(cmd)
		scope := cmdutil.Scope(cmd)
		if cmd.RunE != nil && cmd.Name() != "status" && (scope == cmdutil.ScopeRead || scope == cmdutil.ScopeAll || scope == cmdutil.ScopeDestination) {
			cmd.PreRunE = selectPodmanAgents
		}
	}
}

func selectPodmanAgents(cmd *cobra.Command, args []string) error {
	app, ok := runtime.From(cmd.Context())
	if !ok || !app.AllEnvironments() {
		return nil
	}
	if dryRun, _ := cmd.Flags().GetBool("dry-run"); dryRun {
		cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	}
	var ids []string
	err := cmdutil.RunMerged(cmd, args, func(cmd *cobra.Command, _ []string) error {
		c, clientErr := cmdutil.ClientFromCommand(cmd)
		if clientErr != nil {
			return clientErr
		}
		result, statusErr := c.GetJSON[types.PodmanStatus](cmd.Context(), internaltypes.PodmanStatus(c.EnvID()))
		if statusErr != nil {
			return fmt.Errorf("failed to find the agents that run Podman: %w", statusErr)
		}
		if len(result.Environments) == 0 && result.Data.Detected {
			ids = append(ids, c.EnvID())
		}
		for _, agent := range result.Environments {
			if agent.Data.Detected {
				ids = append(ids, agent.Environment.ID)
			}
		}
		for _, failure := range result.FailedEnvironments {
			ids = append(ids, failure.Environment.ID)
		}
		return nil
	}, cmdutil.MergedOptions{})
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("none of your agents runs Podman; see `arcane-cli podman status`")
	}
	app.LimitEnvironments(ids)
	if len(ids) == 1 && cmdutil.Scope(cmd) == cmdutil.ScopeDestination {
		app.SelectEnvironment(ids[0])
	}
	return nil
}

func newStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "status",
		Short:        "Show Podman detection and capabilities",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
						output.KeyValue("Reason", data.Reason)
						return nil
					}
					output.Header("Podman Status")
					output.KeyValue("Version", data.Version)
					output.KeyValue("API Version", data.APIVersion)
					output.KeyValue("Pods", data.PodCount)
					output.KeyValue("Rootless", kit.Ternary(data.Rootless, "Yes", "No"))
					output.KeyValue("Quadlets", kit.Ternary(data.QuadletsSupported, "Supported", "Unsupported"))
					output.KeyValue("Quadlet Apps", kit.Ternary(data.QuadletAppsSupported, "Supported", "Unsupported"))
					output.KeyValue("Auto-update Mode", data.AutoUpdateMode)
					output.KeyValue("systemd", kit.Ternary(data.SystemdAvailable, string(data.SystemdScope), "Unavailable"))
					output.KeyValue("systemd Reason", data.SystemdReason)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newAutoUpdateCmd() *cobra.Command {
	var opts struct {
		authfile  string
		filters   []string
		dryRun    bool
		force     bool
		rollback  bool
		tlsVerify bool
	}
	cmd := &cobra.Command{
		Use:     "autoupdate",
		Aliases: []string{"auto-update"},
		Short:   "Update Podman containers that have an auto-update policy",
		Long: "Pull newer images for containers that have an auto-update policy and restart their systemd units.\n\n" +
			"--dry-run, --filter, --rollback, --tls-verify and --authfile need Podman 6.2 or later.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: "Update the Podman containers that have an auto-update policy? Updated containers are restarted.",
				Force: opts.force || opts.dryRun,
			})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			filters := make(map[string][]string, len(opts.filters))
			for _, filter := range opts.filters {
				key, value, found := strings.Cut(filter, "=")
				if !found || key == "" {
					return fmt.Errorf("invalid --filter %q: use KEY=VALUE", filter)
				}
				filters[key] = append(filters[key], value)
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanAutoUpdateResult]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanAutoUpdate(c.EnvID()),
				Body: types.PodmanAutoUpdateOptions{
					Rollback:  kit.Ternary(cmd.Flags().Changed("rollback"), &opts.rollback, nil),
					TLSVerify: kit.Ternary(cmd.Flags().Changed("tls-verify"), &opts.tlsVerify, nil),
					Filters:   filters,
					Authfile:  opts.authfile,
					DryRun:    opts.dryRun,
				},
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
								cmp.Or(updateStates[report.Updated], report.Updated),
							}
						}
						if printErr := cmdutil.PrintTable(cmd, []string{"CONTAINER", "IMAGE", "POLICY", "UNIT", "RESULT"}, rows); printErr != nil {
							return printErr
						}
					}
					if len(data.Errors) > 0 {
						return fmt.Errorf("auto-update reported %s", output.Count(len(data.Errors), "errors"))
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Report pending updates without applying them")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	cmd.Flags().StringArrayVar(&opts.filters, "filter", nil, "Only update containers that match, such as name=web, pod=shop or label=tier=front (repeatable)")
	cmd.Flags().BoolVar(&opts.rollback, "rollback", true, "Go back to the previous image when the restart fails")
	cmd.Flags().BoolVar(&opts.tlsVerify, "tls-verify", true, "Verify registry certificates")
	cmd.Flags().StringVar(&opts.authfile, "authfile", "", "Path of the registry credentials file on the agent")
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

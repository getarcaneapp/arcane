package containers

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/updater"
	"getarcane.dev/types/v3"
)

var ContainerRef = cmdutil.ResourceRef[types.ContainerDetails, types.ContainerSummary]{
	EnvironmentScoped: true,
	Singular:          "container",
	Plural:            "containers",
	IDHint:            "the container ID",
	ListCmd:           "arcane-cli containers list",
	GetPath:           clitypes.Container,
	ListPath:          clitypes.Containers,
	Matches: func(item types.ContainerSummary, identifierLower, original string) bool {
		return strings.Contains(strings.ToLower(item.ID), identifierLower) ||
			strings.Contains(strings.ToLower(item.Image), identifierLower) ||
			slices.ContainsFunc(item.Names, func(name string) bool {
				trimmedName := strings.TrimPrefix(name, "/")
				return strings.Contains(strings.ToLower(trimmedName), identifierLower) || strings.EqualFold(trimmedName, original) || strings.EqualFold(name, original)
			})
	},
	Label: func(item types.ContainerSummary) string {
		name := cmp.Or(docker.ContainerNameFromNames(item.Names), item.ID[:min(len(item.ID), 12)])
		image := cmp.Or(item.Image, "<unknown>")
		state := cmp.Or(item.State, "unknown")
		return fmt.Sprintf("%s (%s, %s)", name, item.ID[:min(len(item.ID), 12)], image+" / "+state)
	},
	Promote: func(summary types.ContainerSummary) *types.ContainerDetails {
		return &types.ContainerDetails{ID: summary.ID, Name: docker.ContainerNameFromNames(summary.Names)}
	},
	IDOf:         func(item types.ContainerSummary) string { return item.ID },
	IdentifierOf: func(details types.ContainerDetails) string { return details.ID },
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeResource},
		Use:         "containers",
		Aliases:     []string{"container", "c"},
		Short:       "Manage containers",
	}
	command.AddCommand(
		newContainerListCmd(false),
		newContainerListCmd(true),
		newGetCmd(),
		newStartCmd(),
		newStopCmd(),
		newRestartCmd(),
		newUpdateCmd(),
		newRedeployCmd(),
		newDeleteCmd(),
		newCountsCmd(),
		newCreateCmd(),
		newComposeCmd(),
		newKillCmd(),
		newPauseCmd(),
		newUnpauseCmd(),
		newCommitCmd(),
		newEditCmd(),
		newAutoUpdateCmd(),
		newLogsCmd(),
		newExecCmd(),
		newAttachCmd(),
		newStatsCmd(),
		newTopCmd(),
		newMetricsCmd(),
	)
	return command
}

func newContainerListCmd(updatesOnly bool) *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		updatesFilter string
		standalone    string
		labelFilter   string
		status        string
		groupBy       string
		limit         int
		start         int
		all           bool
		include       bool
		includeHidden bool
	}
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          kit.Ternary(updatesOnly, "updates", "list"),
		Aliases:      kit.Ternary(updatesOnly, []string(nil), []string{"ls"}),
		Short:        kit.Ternary(updatesOnly, "List containers with available updates", "List containers"),
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := opts.Query()
			if opts.status != "" {
				query.Set("status", opts.status)
			}
			if opts.groupBy != "" {
				query.Set("groupBy", opts.groupBy)
			}
			if opts.standalone != "" {
				query.Set("standalone", opts.standalone)
			}
			if opts.includeHidden {
				query.Set("includeHidden", "true")
			}
			if opts.include {
				query.Set("includeInternal", "true")
			}
			updatesFilter := kit.Ternary(cmd.Name() == "updates", "has_update", strings.TrimSpace(opts.updatesFilter))
			if updatesFilter != "" {
				query.Set("updates", updatesFilter)
			}
			if labelFilter := strings.TrimSpace(opts.labelFilter); labelFilter != "" {
				query.Set("label", labelFilter)
			}

			headers := []string{"ID", "NAME", "IMAGE", "STATE", "STATUS"}
			if updatesFilter != "" {
				headers = []string{"ID", "NAME", "IMAGE", "STATE", "UPDATES", "LATEST"}
			}
			if opts.groupBy != "" {
				headers = append([]string{"PROJECT"}, headers...)
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ContainerSummary]{
				Resource: kit.Ternary(updatesOnly, "containers with updates", "containers"),
				Endpoint: clitypes.Containers(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "containers", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Query:    query,
				Headers:  headers,
				Row: func(item types.ContainerSummary) []string {
					row := []string{
						item.ID[:min(len(item.ID), 12)],
						docker.ContainerNameFromNames(item.Names),
						item.Image,
						item.State,
					}
					if updatesFilter == "" {
						row = append(row, item.Status)
					} else {
						row = append(row, updateColumns(item.UpdateInfo)...)
					}
					if opts.groupBy != "" {
						row = append([]string{docker.ComposeProjectLabel(item.Labels)}, row...)
					}
					return row
				},
			})
		},
	}
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of containers to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	opts.Register(command, "name, image or status", "name", "image", "state", "status", "ports", "created", types.ContainerSortCPUUsage, types.ContainerSortMemoryUsage, types.ContainerSortNetworkRate)
	if !updatesOnly {
		cmdutil.EnumVarP(command, command.Flags(), &opts.updatesFilter, "updates", "", "", "Filter by update status", "has_update", "up_to_date", "error", "unknown")
		cmdutil.EnumVarP(command, command.Flags(), &opts.status, "status", "", "", "Filter by state", "running", "exited", "paused", "restarting", "created", "dead", "stopped", "unhealthy")
		cmdutil.EnumVarP(command, command.Flags(), &opts.groupBy, "group", "", "", "Keep containers of the same project together", "project")
		cmdutil.EnumVarP(command, command.Flags(), &opts.standalone, "standalone", "", "", "Only containers outside (true) or inside (false) a project", "true", "false")
		command.Flags().StringVar(&opts.labelFilter, "label", "", "Filter by label (key or key=value)")
		command.Flags().BoolVar(&opts.includeHidden, "include-hidden", false, "Include hidden containers")
		command.Flags().BoolVar(&opts.include, "include-internal", false, "Include Arcane-internal containers")
	}

	return command
}

func updateColumns(info *types.ImageUpdateInfo) []string {
	status := "up to date"
	switch {
	case info == nil:
		status = "not checked"
	case info.Error != "":
		status = "check failed"
	case info.Blocked:
		status = "blocked"
	case info.HasUpdate:
		status = "update available"
	case info.Skipped:
		status = "skipped"
	}
	latest := kit.FromPtr(info)
	return []string{status, cmp.Or(strings.TrimSpace(latest.LatestVersion), strings.TrimSpace(latest.LatestDigest))}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <container-id|name>",
		Short:        "Get detailed container information",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, err := ContainerRef.Fetch(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			return renderContainer(cmd, c, resolved)
		},
	}
}

func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "start <container-id|name>",
		Short:        "Start a container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "start"),
				FailureMessage: "failed to start container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s started", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "stop <container-id|name>",
		Short:        "Stop a container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "stop"),
				FailureMessage: "failed to stop container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s stopped", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newRestartCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "restart <container-id|name>",
		Short:        "Restart a container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "restart"),
				FailureMessage: "failed to restart container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s restarted", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "update <container-id|name>",
		Short:        "Update a container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			// This route is served by the updater handler, so it answers with an
			// updater.Result rather than a container.ActionResult.
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdaterResult]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerUpdate(c.EnvID(), resolved.ID),
				FailureMessage: "failed to update container",
				Render: func(data types.UpdaterResult) error {
					switch {
					case data.Failed > 0:
						return nil
					case data.Updated > 0:
						output.Success("Container %s updated", containerDisplayName(resolved))
						return nil
					}
					output.Info("Container %s was not updated", containerDisplayName(resolved))
					for _, item := range data.Items {
						if item.Error != "" {
							output.KeyValue("Reason", item.Error)
						}
					}
					return nil
				},
				Check:   updater.CheckResult,
				Timeout: 30 * time.Minute,
			})
		},
	}
}

func newRedeployCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "redeploy <container-id|name>",
		Short:        "Redeploy a container (pull image and recreate)",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerDetails]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerRedeploy(c.EnvID(), resolved.ID),
				FailureMessage: "failed to redeploy container",
				Render: func(types.ContainerDetails) error {
					output.Success("Container %s redeployed", containerDisplayName(resolved))
					return nil
				},
				Timeout: 30 * time.Minute,
			})
		},
	}
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		deleteVolumes bool
		force         bool
	}
	command := &cobra.Command{
		Use:          "delete <container-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			displayName := containerDisplayName(resolved)

			query := url.Values{
				"force":   {strconv.FormatBool(opts.force)},
				"volumes": {strconv.FormatBool(opts.deleteVolumes)},
			}
			path := clitypes.Container(c.EnvID(), resolved.ID) + "?" + query.Encode()
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force: opts.force,
				Prompt: fmt.Sprintf(kit.Ternary(
					opts.deleteVolumes,
					"Delete container %s and its anonymous volumes? Their data and files written inside the container are lost.",
					"Delete container %s? Files written inside it and outside a volume are lost.",
				), displayName),
				Path:           path,
				FailureMessage: "failed to delete container",
				SuccessMessage: fmt.Sprintf("Container %s deleted", displayName),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt and delete the container even if it is running")
	command.Flags().BoolVar(&opts.deleteVolumes, "volumes", false, "Remove anonymous volumes associated with the container")
	return command
}

func newCountsCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "counts",
		Short:        "Get container status counts",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerStatusCounts]{
				Method:         http.MethodGet,
				Path:           clitypes.ContainersCounts(c.EnvID()),
				FailureMessage: "failed to get container counts",
				Render: func(data types.ContainerStatusCounts) error {
					output.Header("Container Status Counts")
					output.KeyValue("Running", data.RunningContainers)
					output.KeyValue("Stopped", data.StoppedContainers)
					output.KeyValue("Total", data.TotalContainers)
					output.KeyValue("Unhealthy", data.UnhealthyContainers)
					output.KeyValue("Updates Available", data.UpdatesAvailable)
					return nil
				},
			})
		},
	}
}

func containerDisplayName(details *types.ContainerDetails) string {
	if details == nil {
		return ""
	}
	if strings.TrimSpace(details.Name) != "" {
		return details.Name
	}
	return details.ID[:min(len(details.ID), 12)]
}

package updater

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "updater",
		Aliases: []string{"upd"},
		Short:   "Update containers and projects to newer images",
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	cmd.AddCommand(newStatusCmd(), newRunCmd(), newHistoryCmd(), newOverviewCmd(), newPatchesCmd())
	return cmd
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "status",
		Short:        "Show how many updates are running",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdaterStatus]{
				Method:         http.MethodGet,
				Path:           clitypes.UpdaterStatus(c.EnvID()),
				FailureMessage: "failed to get updater status",
				Render: func(data types.UpdaterStatus) error {
					output.Header("Updater Status")
					output.KeyValue("Updating Containers", strconv.Itoa(data.UpdatingContainers))
					output.KeyValue("Updating Projects", strconv.Itoa(data.UpdatingProjects))
					return nil
				},
			})
		},
	}
}

func newRunCmd() *cobra.Command {
	var opts struct {
		resourceType string
		dryRun       bool
		automatic    bool
		recreate     bool
	}
	cmd := &cobra.Command{
		Use:   "run [resource]...",
		Short: "Update everything that has a newer image",
		Long: `Update everything that has a newer image, or only the containers, projects or images you name.
Name resources together with --agent, because an agent that has no match reports an error.`,
		Example: `  arcane-cli updater run --dry-run
  arcane-cli updater run web worker --type project --agent 0
  arcane-cli updater run nginx:alpine --type image --agent 0`,
		SilenceUsage: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if (len(args) > 0) != (opts.resourceType != "") {
				return errors.New("name the resources to update and set --type to container, project or image; without both, everything is updated")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Updater run can take a long time as it pulls images and restarts containers
			path := clitypes.UpdaterRun(c.EnvID())
			if opts.automatic {
				path += "?automatic=true"
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdaterResult]{
				Method: http.MethodPost,
				Path:   path,
				Body: types.UpdaterOptions{
					Type:        opts.resourceType,
					ResourceIds: args,
					ForceUpdate: opts.recreate,
					DryRun:      opts.dryRun,
				},
				FailureMessage: "failed to run updater",
				Timeout:        30 * time.Minute,
				Render:         RenderResult,
				Check:          CheckResult,
			})
		},
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.resourceType, "type", "", "", "Kind of the named resources", "container", "project", "image")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Show what would be updated without changing anything")
	cmd.Flags().BoolVar(&opts.automatic, "automatic", false, "Skip containers that are excluded from automatic updates")
	cmd.Flags().BoolVar(&opts.recreate, "recreate", false, "Recreate containers that already run the newest image too")
	cmdutil.SetScope(cmdutil.ScopeMergedAction, cmd)
	return cmd
}

func newHistoryCmd() *cobra.Command {
	var opts struct {
		limit int
	}
	cmd := &cobra.Command{
		Use:          "history",
		Short:        "List past updates",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.UpdaterHistory(c.EnvID())
			if cmd.Flags().Changed("limit") {
				path = cmdutil.AppendQuery(path, url.Values{"limit": []string{strconv.Itoa(opts.limit)}})
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.AutoUpdateRecord]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to get updater history",
				Render: func(data []types.AutoUpdateRecord) error {
					headers := []string{"RESOURCE", "TYPE", "STATUS", "APPLIED", "STARTED", "ERROR"}
					rows := make([][]string, len(data))
					for i, h := range data {
						rows[i] = []string{
							cmp.Or(h.ResourceName, h.ResourceID),
							h.ResourceType,
							h.Status,
							kit.Ternary(h.UpdateApplied, "Yes", "No"),
							output.Time(h.StartTime),
							kit.FromPtr(h.Error),
						}
					}

					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "past updates"})
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 50, "Number of history entries to show")
	return cmd
}

// RenderResult prints the counts of an updater run.
func RenderResult(data types.UpdaterResult) error {
	output.Header("Updater Results")
	output.KeyValue("Checked", strconv.Itoa(data.Checked))
	output.KeyValue("Updated", strconv.Itoa(data.Updated))
	output.KeyValue("Skipped", strconv.Itoa(data.Skipped))
	output.KeyValue("Failed", strconv.Itoa(data.Failed))
	if duration, err := time.ParseDuration(data.Duration); err == nil {
		data.Duration = output.Duration(duration)
	}
	output.KeyValue("Duration", data.Duration)
	if len(data.Items) == 0 {
		return nil
	}
	rows := make([][]string, len(data.Items))
	for i, item := range data.Items {
		rows[i] = []string{cmp.Or(item.ResourceName, item.ResourceID), item.ResourceType, strings.ReplaceAll(item.Status, "_", " "), item.Error}
	}
	return output.Table([]string{"RESOURCE", "TYPE", "STATUS", "ERROR"}, rows)
}

// CheckResult fails an updater run that reports failed resources, which a successful response alone does not.
func CheckResult(data types.UpdaterResult) error {
	if data.Failed == 0 {
		return nil
	}
	var reasons []string
	for _, item := range data.Items {
		if item.Error != "" && (item.Status == types.UpdaterStatusFailed || item.Status == types.UpdaterStatusBlocked) {
			reasons = append(reasons, cmp.Or(item.ResourceName, item.ResourceID)+": "+item.Error)
		}
	}
	if len(reasons) == 0 {
		return fmt.Errorf("updater failed for %s", output.Count(data.Failed, "resources"))
	}
	return fmt.Errorf("updater failed for %s: %s", output.Count(data.Failed, "resources"), strings.Join(reasons, "; "))
}

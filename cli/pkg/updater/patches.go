package updater

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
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

var patchRef = cmdutil.ResourceRef[types.PatchDeployment, types.PatchDeployment]{
	EnvironmentScoped: true,
	Singular:          "patch deployment",
	Plural:            "patch deployments",
	IDHint:            "the workload name",
	ListCmd:           "arcane-cli updater patches list",
	ListPath:          clitypes.UpdaterPatches,
	Matches: func(deployment types.PatchDeployment, identifierLower, original string) bool {
		return deployment.Workload == original || deployment.ID == identifierLower
	},
	Label:        func(deployment types.PatchDeployment) string { return deployment.Workload },
	Promote:      func(deployment types.PatchDeployment) *types.PatchDeployment { return &deployment },
	IdentifierOf: func(deployment types.PatchDeployment) string { return deployment.ID },
}

func newPatchesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "patches",
		Aliases: []string{"patch"},
		Short:   "Review the deployment of patched images",
		Long: `Review the patched images that Arcane wants to run in place of the original ones.
A workload is a container, or a Compose service written as project/service.`,
	}
	cmd.AddCommand(newPatchesListCmd(), newPatchesApproveCmd(), newPatchesRejectCmd(), newPatchesRollbackCmd())
	return cmd
}

func newPatchesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List patched images that are waiting, deployed or rolled back",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.PatchDeployment]{
				Method:         http.MethodGet,
				Path:           clitypes.UpdaterPatches(c.EnvID()),
				FailureMessage: "failed to list patch deployments",
				Render: func(data []types.PatchDeployment) error {
					rows := make([][]string, len(data))
					for i, deployment := range data {
						from, to := deployment.PreviousRef, deployment.PatchedRef
						if deployment.Status == "rolled_back" {
							from, to = deployment.PatchedRef, cmp.Or(deployment.RollbackRef, deployment.PreviousRef)
						}
						rows[i] = []string{deployment.Workload, from, to, strings.ReplaceAll(deployment.Status, "_", " "), deployment.Error}
					}
					return cmdutil.PrintTable(cmd, []string{"WORKLOAD", "FROM", "TO", "STATUS", "ERROR"}, rows, cmdutil.TableSummary{Resource: "patch deployments"})
				},
			})
		},
	}
}

func newPatchesApproveCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "approve <workload>",
		Short:        "Deploy a patched image, or retry a failed deployment",
		Example:      `  arcane-cli updater patches approve shop/web`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return decidePatch(cmd, args[0], "approve", force)
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newPatchesRejectCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "reject <workload>",
		Short:        "Skip a patched image that is waiting for approval",
		Example:      `  arcane-cli updater patches reject shop/web`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return decidePatch(cmd, args[0], "reject", force)
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newPatchesRollbackCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "rollback <workload>",
		Short:        "Put a workload back on the image it ran before the patch",
		Long:         "Replace the patched image with the one the workload ran before. The vulnerabilities that the patch fixed come back, and Arcane does not deploy this patch again.",
		Example:      `  arcane-cli updater patches rollback shop/web`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return decidePatch(cmd, args[0], "rollback", force)
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newOverviewCmd() *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use:          "overview",
		Short:        "Summarize the updates of the last days",
		SilenceUsage: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if days < 1 || days > 365 {
				return errors.New("--days must be between 1 and 365")
			}
			return cobra.NoArgs(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdaterOverview]{
				Method:         http.MethodGet,
				Path:           clitypes.UpdaterOverview(c.EnvID()) + "?days=" + strconv.Itoa(days),
				FailureMessage: "failed to get the update overview",
				Render: func(data types.UpdaterOverview) error {
					return renderOverview(data, days)
				},
			})
		},
	}
	cmd.Flags().IntVar(&days, "days", 30, "Days to look back, up to 365")
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func renderOverview(data types.UpdaterOverview, days int) error {
	output.Header("Updates in the Last %d Days", days)
	output.KeyValue("Updated", data.Totals.Updated)
	output.KeyValue("Failed", data.Totals.Failed)
	output.KeyValue("Blocked", data.Totals.Blocked)
	output.KeyValue("Containers", data.Totals.Containers)
	if data.ProjectsUnavailable {
		output.Warning("The containers could not be listed, so projects are missing")
	} else {
		output.KeyValue("Projects", data.Totals.Projects)
	}

	if len(data.Trend) > 0 {
		rows := make([][]string, len(data.Trend))
		for i, point := range data.Trend {
			rows[i] = []string{point.Date, strconv.Itoa(point.Updated), strconv.Itoa(point.Failed), strconv.Itoa(point.Blocked)}
		}
		output.Header("By Day")
		if err := output.Table([]string{"DATE", "UPDATED", "FAILED", "BLOCKED"}, rows); err != nil {
			return err
		}
	}
	if err := cmdutil.PrintAgentTable("Most Updated Containers", []string{"CONTAINER", "PROJECT", "UPDATES", "LAST UPDATE"}, data.TopContainers, func(item types.UpdatedResource) []string {
		return []string{item.Name, item.Project, strconv.Itoa(item.Updates), output.Time(item.LastUpdatedAt)}
	}); err != nil {
		return err
	}
	if err := cmdutil.PrintAgentTable("Most Updated Projects", []string{"PROJECT", "UPDATES", "LAST UPDATE"}, data.TopProjects, func(item types.UpdatedResource) []string {
		return []string{item.Name, strconv.Itoa(item.Updates), output.Time(item.LastUpdatedAt)}
	}); err != nil {
		return err
	}
	if err := cmdutil.PrintAgentTable("Recent Updates", []string{"CONTAINER", "PROJECT", "IMAGE", "UPDATED"}, data.Recent, func(item types.RecentUpdate) []string {
		return []string{item.Name, item.Project, item.Image, output.Time(item.UpdatedAt)}
	}); err != nil {
		return err
	}
	return cmdutil.PrintAgentTable("Failed Updates", []string{"CONTAINER", "FAILED", "ERROR"}, data.Failures, func(item types.FailedUpdate) []string {
		return []string{item.Name, output.Time(item.FailedAt), item.Error}
	})
}

func decidePatch(cmd *cobra.Command, workload, action string, force bool) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	deployment, _, err := patchRef.Resolve(cmd.Context(), c, workload, cmdutil.AllowPrompt(cmd))
	if err != nil {
		return err
	}
	state := strings.ReplaceAll(deployment.Status, "_", " ")
	var label, done string
	switch action {
	case "approve":
		if deployment.Status != "pending" && deployment.Status != "failed" {
			return fmt.Errorf("the patch for %s is already %s; only a pending or failed one can be approved", deployment.Workload, state)
		}
		label = fmt.Sprintf("Replace %s with %s in %s? The workload is recreated.", deployment.PreviousRef, deployment.PatchedRef, deployment.Workload)
		done = fmt.Sprintf("%s now runs %s", deployment.Workload, deployment.PatchedRef)
	case "reject":
		if deployment.Status != "pending" {
			return fmt.Errorf("the patch for %s is already %s; only a pending one can be rejected", deployment.Workload, state)
		}
		label = fmt.Sprintf("Skip %s for %s? It stays on %s until there is a new patch.", deployment.PatchedRef, deployment.Workload, deployment.PreviousRef)
		done = fmt.Sprintf("Rejected the patch for %s. It stays on %s", deployment.Workload, deployment.PreviousRef)
	default:
		if deployment.RollbackRef == "" || deployment.Status != "deployed" && deployment.Status != "failed" {
			return fmt.Errorf("the patch for %s is %s, so there is nothing to roll back", deployment.Workload, state)
		}
		label = fmt.Sprintf("Replace %s with the earlier image %s in %s? The workload is restarted, the vulnerabilities that the patch fixed come back, and this patch is not deployed again.",
			deployment.PatchedRef, deployment.PreviousRef, deployment.Workload)
		done = fmt.Sprintf("%s runs the earlier image %s again instead of %s. Arcane keeps that image as %s", deployment.Workload, deployment.PreviousRef, deployment.PatchedRef, deployment.RollbackRef)
	}
	confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: label, Force: force})
	if err != nil || !confirmed {
		return err
	}
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
		Method:         http.MethodPost,
		Path:           clitypes.UpdaterPatchAction(c.EnvID(), deployment.ID, action),
		FailureMessage: kit.Ternary(action == "rollback", "failed to roll back the patch", "failed to "+action+" the patch"),
		Timeout:        30 * time.Minute,
		Render: func(types.MessageResponse) error {
			output.Success("%s", done)
			return nil
		},
	})
}

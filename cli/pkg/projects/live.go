package projects

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newLogsCmd() *cobra.Command {
	var opts cmdutil.LogOptions
	cmd := &cobra.Command{
		Use:          "logs <project-id|name>",
		Short:        "Show the logs of every service in a project",
		Example:      "  arcane-cli projects logs shop -f\n  arcane-cli projects logs shop --since 10m --tail all",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.StreamLogs(cmd, c, cmdutil.LogStream{
				Path:       clitypes.ProjectLogsStream(c.EnvID(), resolved.ID),
				Kind:       cmdutil.LogKindProject,
				LogOptions: opts,
			})
		},
	}
	cmdutil.AddLogFlags(cmd, &opts)
	return cmd
}

func newMetricsCmd() *cobra.Command {
	var window types.MetricsRange
	cmd := &cobra.Command{
		Use:          "metrics [project-id|name]",
		Short:        "Show stored project resource usage",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				return runProjectMetricsBreakdown(cmd, c, window)
			}
			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.RunResourceMetrics(cmd, c, clitypes.ProjectMetrics(c.EnvID(), resolved.ID), window)
		},
	}
	cmdutil.AddMetricsRangeFlag(cmd, &window)
	return cmd
}

func runProjectMetricsBreakdown(cmd *cobra.Command, c *client.Client, window types.MetricsRange) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectMetricsBreakdown]{
		Method:         http.MethodGet,
		Path:           cmdutil.AppendQuery(clitypes.ProjectMetricsBreakdown(c.EnvID()), url.Values{"range": {string(window)}}),
		FailureMessage: "failed to get project metrics breakdown",
		Render: func(data types.ProjectMetricsBreakdown) error {
			if !data.Enabled {
				output.Warning("Metrics collection is turned off on this agent")
			}
			if len(data.Projects) == 0 && data.Untracked == nil {
				output.Info("No project metrics stored for the last %s", window)
				return nil
			}
			rows := make([][]string, 0, len(data.Projects)+1)
			for _, item := range data.Projects {
				rows = append(rows, []string{
					item.ProjectName,
					strconv.Itoa(item.Containers),
					fmt.Sprintf("%.1f%%", item.CPUPercent),
					fmt.Sprintf("%.1f%%", item.PeakCPUPercent),
					output.UnsignedBytes(item.MemoryUsedBytes),
					fmt.Sprintf("%.1f%%", item.MemoryPercent),
					output.UnsignedBytes(item.PeakMemoryUsedBytes),
				})
			}
			if data.Untracked != nil {
				rows = append(rows, []string{
					"Other containers",
					strconv.Itoa(data.Untracked.Containers),
					fmt.Sprintf("%.1f%%", data.Untracked.CPUPercent),
					fmt.Sprintf("%.1f%%", data.Untracked.PeakCPUPercent),
					output.UnsignedBytes(data.Untracked.MemoryUsedBytes),
					fmt.Sprintf("%.1f%%", data.Untracked.MemoryPercent),
					output.UnsignedBytes(data.Untracked.PeakMemoryUsedBytes),
				})
			}
			return cmdutil.PrintTable(cmd, []string{"PROJECT", "CONTAINERS", "CPU", "PEAK CPU", "MEMORY", "MEM BUDGET", "PEAK MEMORY"}, rows)
		},
	})
}

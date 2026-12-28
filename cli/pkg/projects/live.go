package projects

import (
	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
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
		Use:          "metrics <project-id|name>",
		Short:        "Show stored project resource usage",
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
			return cmdutil.RunResourceMetrics(cmd, c, clitypes.ProjectMetrics(c.EnvID(), resolved.ID), window)
		},
	}
	cmdutil.AddMetricsRangeFlag(cmd, &window)
	return cmd
}

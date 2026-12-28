package backups

import (
	"slices"
	"time"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/types/v3"
)

type (
	PolicyOptions struct {
		policyOptions
	}
)

const NothingToChange = "nothing to change; pass at least one flag, such as --schedule or --enabled"

func NewPolicy() types.UpdateBackupPolicy {
	return types.UpdateBackupPolicy{
		Enabled:        true,
		RetentionCount: 7,
		StopContainers: true,
		LocalEnabled:   true,
	}
}

func (opts *PolicyOptions) AddFlags(cmd *cobra.Command) {
	opts.addFlags(cmd)
	cmd.Flags().BoolVar(&opts.stopContainers, "stop-containers", true, "Stop a project's running containers during its backup")
}

func MarkPolicyFileExclusive(cmd *cobra.Command, others ...string) {
	names := []string{"schedule", "retention", "enabled", "stop-containers", "local", "s3", "s3-destination"}
	for _, name := range slices.Concat(names, others) {
		cmd.MarkFlagsMutuallyExclusive("file", name)
	}
}

func (opts *PolicyOptions) Apply(cmd *cobra.Command, c *client.Client, current types.UpdateBackupPolicy) (types.UpdateBackupPolicy, error) {
	err := opts.applyFlags(cmd, c, &current)
	return current, err
}

func LastRun(run *types.ProjectBackup) (when, status string) {
	if run == nil {
		return "never", ""
	}
	return run.CreatedAt.Format(time.RFC3339), run.Status
}

package jobs

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	runAction struct {
		name    string
		short   string
		long    string
		action  string
		done    string
		aliases []string
	}
)

func newRunsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runs",
		Short: "Show, retry and cancel runs of background jobs",
	}
	cmd.AddCommand(
		newRunsListCmd(),
		newRunsGetCmd(),
		newRunsActionCmd(runAction{
			name:   "retry",
			short:  "Run a failed job run again",
			action: "retry",
			done:   "Run %s of %s queued again",
		}),
		newRunsActionCmd(runAction{
			name:   "cancel",
			short:  "Cancel a job run that has not started",
			action: "cancel",
			done:   "Run %s of %s cancelled",
		}),
		newRunsActionCmd(runAction{
			name:    "acknowledge",
			aliases: []string{"ack"},
			short:   "Mark a finished job run as received",
			long:    "Mark a finished job run as received by the manager. The manager does this by itself for the runs of its agents, so you only need it when a run stays open.",
			action:  "ack",
			done:    "Run %s of %s acknowledged",
		}),
	)
	return cmd
}

func newRunsListCmd() *cobra.Command {
	var opts struct {
		page  int
		limit int
	}
	cmd := &cobra.Command{
		Use:          "list <job-id>",
		Aliases:      []string{"ls"},
		Short:        "List the runs of a background job",
		Example:      "  arcane-cli jobs runs list image-polling --limit 5",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			path := cmdutil.AppendQuery(clitypes.JobRuns(c.EnvID(), args[0]), url.Values{
				"page":  {strconv.Itoa(opts.page)},
				"limit": {strconv.Itoa(opts.limit)},
			})
			result, err := c.DoJSON[types.SchedulerRunList](cmd.Context(), http.MethodGet, path, nil)
			if err != nil {
				return fmt.Errorf("failed to list runs of %s: %w", args[0], err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			rows := make([][]string, len(result.Runs))
			for i, run := range result.Runs {
				rows[i] = []string{
					run.ID,
					statusLabel(run.Status),
					run.Trigger,
					output.Time(run.CreatedAt),
					runDuration(run),
					strconv.Itoa(run.AttemptCount),
					run.Outcome.Message,
				}
			}
			return cmdutil.PrintTable(cmd, []string{"RUN ID", "STATUS", "TRIGGER", "CREATED", "DURATION", "ATTEMPTS", "MESSAGE"}, rows, cmdutil.TableSummary{
				Resource:  "runs",
				Total:     int64(result.Total),
				Paginated: true,
			})
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	cmd.Flags().IntVar(&opts.page, "page", 1, "Page to show")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of runs per page, up to 100")
	return cmd
}

func newRunsGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <job-id> <run-id>",
		Short:        "Get the steps and results of a job run",
		Example:      `  arcane-cli jobs runs get image-polling 01234567-89ab-cdef-0123-456789abcdef`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			run, err := c.DoJSON[types.SchedulerRun](cmd.Context(), http.MethodGet, clitypes.JobRun(c.EnvID(), args[0], args[1]), nil)
			if err != nil {
				return fmt.Errorf("failed to get run %s of %s: %w", args[1], args[0], err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(run)
			}
			return printRun(cmd, run)
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	return cmd
}

func newRunsActionCmd(spec runAction) *cobra.Command {
	cmd := &cobra.Command{
		Use:          spec.name + " <job-id> <run-id>",
		Aliases:      spec.aliases,
		Short:        spec.short,
		Long:         spec.long,
		Example:      "  arcane-cli jobs runs " + spec.name + " image-polling 01234567-89ab-cdef-0123-456789abcdef",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			run, err := c.DoJSON[types.SchedulerRun](cmd.Context(), http.MethodPost, clitypes.JobRunAction(c.EnvID(), args[0], args[1], spec.action), nil)
			if err != nil {
				return fmt.Errorf("failed to %s run %s of %s: %w", spec.name, args[1], args[0], err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(run)
			}
			output.Success(spec.done, args[1], args[0])
			output.KeyValue("Status", statusLabel(run.Status))
			return nil
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	return cmd
}

func newJobGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <job-id>",
		Short:        "Get what a background job does and how its last run went",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			job, _, err := jobRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(job)
			}
			output.Header("Job Details")
			output.KeyValue("ID", job.ID)
			output.KeyValue("Name", job.Name)
			output.KeyValue("Description", job.Description)
			output.KeyValue("Category", job.Category)
			output.KeyValue("Enabled", job.Enabled)
			output.KeyValue("Schedule", job.Schedule)
			output.KeyValue("Next Run", job.NextRun)
			output.KeyValue("Last Success", job.LastSuccess)
			output.KeyValue("Last Error", job.LastError)
			var missing []string
			for _, item := range job.Prerequisites {
				if !item.IsMet {
					missing = append(missing, fmt.Sprintf("%s (%s)", item.Label, item.SettingKey))
				}
			}
			output.KeyValue("Turn On First", missing)
			if health := job.WorkerHealth; health != nil {
				output.Header("Worker")
				output.KeyValue("Status", health.Status)
				output.KeyValue("Checked", health.UpdatedAt)
				output.KeyValue("Next Retry", health.NextRetry)
				output.KeyValue("Last Error", health.LastError)
			}
			if run := cmp.Or(job.CurrentRun, job.LastRun); run != nil {
				output.Header("Latest Run")
				output.KeyValue("Run ID", run.ID)
				output.KeyValue("Status", statusLabel(run.Status))
				output.KeyValue("Started", run.StartedAt)
				output.KeyValue("Duration", runDuration(*run))
				output.KeyValue("Message", run.Outcome.Message)
			}
			return nil
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	return cmd
}

func newRestartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "restart <job-id>",
		Short:        "Restart the worker of a job that runs all the time",
		Example:      "  arcane-cli jobs restart image-polling",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			result, err := c.DoJSON[types.JobRunResponse](cmd.Context(), http.MethodPost, clitypes.JobAction(c.EnvID(), args[0], "restart"), nil)
			if err != nil {
				return fmt.Errorf("failed to restart %s: %w", args[0], err)
			}
			if !result.Success {
				return errors.New(cmp.Or(result.Message, "the worker did not restart"))
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			output.Success("Worker of %s is restarting", args[0])
			return nil
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	return cmd
}

func printRun(cmd *cobra.Command, run types.SchedulerRun) error {
	output.Header("Job Run")
	output.KeyValue("Run ID", run.ID)
	output.KeyValue("Job", run.JobID)
	output.KeyValue("Status", statusLabel(run.Status))
	output.KeyValue("Message", run.Outcome.Message)
	output.KeyValue("Trigger", run.Trigger)
	output.KeyValue("Created", run.CreatedAt)
	output.KeyValue("Started", run.StartedAt)
	output.KeyValue("Finished", run.FinishedAt)
	output.KeyValue("Duration", runDuration(run))
	output.KeyValue("Attempts", run.AttemptCount)
	output.KeyValue("Next Attempt", run.NextAttempt)
	output.KeyValue("Activity ID", cmp.Or(run.ActivityID, run.Outcome.ActivityID))
	if len(run.Outcome.Steps) > 0 {
		output.Header("Steps")
		rows := make([][]string, len(run.Outcome.Steps))
		for i, step := range run.Outcome.Steps {
			progress := ""
			if step.Total > 0 {
				progress = fmt.Sprintf("%d/%d", step.Completed, step.Total)
			}
			rows[i] = []string{step.Name, statusLabel(step.Status), progress, step.Message}
		}
		if err := cmdutil.PrintTable(cmd, []string{"STEP", "STATUS", "DONE", "MESSAGE"}, rows); err != nil {
			return err
		}
	}
	if len(run.Outcome.Targets) > 0 {
		output.Header("Results")
		rows := make([][]string, len(run.Outcome.Targets))
		for i, target := range run.Outcome.Targets {
			rows[i] = []string{target.ResourceType, target.ID, statusLabel(target.Status), target.Message}
		}
		return cmdutil.PrintTable(cmd, []string{"TYPE", "RESOURCE", "STATUS", "MESSAGE"}, rows)
	}
	return nil
}

func statusLabel(status types.RunStatus) string {
	return strings.ReplaceAll(string(status), "_", " ")
}

func runDuration(run types.SchedulerRun) string {
	started, finished := kit.FromPtr(run.StartedAt), kit.FromPtr(run.FinishedAt)
	if started.IsZero() || finished.IsZero() {
		return ""
	}
	return output.Duration(finished.Sub(started))
}

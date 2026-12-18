package jobs

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var jobRef = cmdutil.ResourceRef[types.JobStatus, types.JobStatus]{
	EnvironmentScoped: true, Singular: "job", Plural: "jobs", IDHint: "the job ID", ListCmd: "arcane-cli jobs list",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.JobStatus, error) {
		result, err := c.DoJSON[types.JobListResponse](ctx, http.MethodGet, clitypes.Jobs(c.EnvID()), nil)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(result.Jobs, func(item types.JobStatus) bool { return !strings.EqualFold(item.ID, identifier) }), nil
	},
	IdentifierOf: func(item types.JobStatus) string { return item.ID },
	Label:        func(item types.JobStatus) string { return item.Name + " (" + item.ID + ")" },
	Promote:      func(item types.JobStatus) *types.JobStatus { return &item },
}

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "jobs",
		Aliases:  []string{"job"},
		Synopsis: "Manage background jobs",
		Commands: cli.Commands{
			newSchedulesCmd(),
			newListCmd(),
			newRunCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newSchedulesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "schedules",
		Synopsis: "Manage job schedule intervals",
		Commands: cli.Commands{
			newGetCmd(),
			newUpdateCmd(),
		},
	}
	return cmd
}

func newGetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "get",
		Synopsis: "Get configured job schedule intervals",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			cfg, err := c.DoJSON[types.JobScheduleConfig](cmd.Ctx, http.MethodGet, clitypes.JobSchedules(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to get job schedules: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(cfg)
			}

			output.Header("Job Schedules")
			output.KeyValue("Agent health interval", cfg.EnvironmentHealthInterval)
			output.KeyValue("Event cleanup interval", cfg.EventCleanupInterval)
			output.KeyValue("Expired sessions cleanup interval", cfg.ExpiredSessionsCleanupInterval)
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update job schedule intervals",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "agent-health-interval", Usage: "Agent health job interval (cron expression)"},
			cli.Flag[string]{Name: "event-cleanup-interval", Usage: "Event cleanup job interval (cron expression)"},
			cli.Flag[string]{Name: "expired-sessions-cleanup-interval", Usage: "Expired sessions cleanup job interval (cron expression)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				environmentHealthInterval      string
				eventCleanupInterval           string
				expiredSessionsCleanupInterval string
			}{
				environmentHealthInterval:      cmd.Flag[string]("agent-health-interval"),
				eventCleanupInterval:           cmd.Flag[string]("event-cleanup-interval"),
				expiredSessionsCleanupInterval: cmd.Flag[string]("expired-sessions-cleanup-interval"),
			}

			req := map[string]any{}
			for _, field := range []struct {
				flag  string
				key   string
				value string
			}{
				{flag: "agent-health-interval", key: "environmentHealthInterval", value: opts.environmentHealthInterval},
				{flag: "event-cleanup-interval", key: "eventCleanupInterval", value: opts.eventCleanupInterval},
				{flag: "expired-sessions-cleanup-interval", key: "expiredSessionsCleanupInterval", value: opts.expiredSessionsCleanupInterval},
			} {
				if cmd.Flags.IsSet(field.flag) {
					req[field.key] = field.value
				}
			}
			if len(req) == 0 {
				return errors.New("no updates provided (set at least one interval flag)")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.JobScheduleConfig]{
				Method:         http.MethodPatch,
				Path:           clitypes.JobSchedules(c.EnvID()),
				Body:           req,
				FailureMessage: "failed to update job schedules",
				Render: func(data types.JobScheduleConfig) error {
					output.Success("Job schedules updated")
					output.KeyValue("Agent health interval", data.EnvironmentHealthInterval)
					output.KeyValue("Event cleanup interval", data.EventCleanupInterval)
					output.KeyValue("Expired sessions cleanup interval", data.ExpiredSessionsCleanupInterval)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMergedAction, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List background jobs",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.JobListResponse](cmd.Ctx, http.MethodGet, clitypes.Jobs(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to list jobs: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}

			headers := []string{"ID", "NAME", "CATEGORY", "SCHEDULE", "NEXT RUN", "ENABLED"}
			rows := make([][]string, len(result.Jobs))
			for i, job := range result.Jobs {
				nextRun := "-"
				if job.NextRun != nil {
					nextRun = job.NextRun.Format(time.RFC3339)
				}
				rows[i] = []string{
					job.ID,
					job.Name,
					job.Category,
					job.Schedule,
					nextRun,
					strconv.FormatBool(job.Enabled),
				}
			}

			return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "jobs"})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newRunCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "run",
		Synopsis: "Queue a background job now",
		Usage:    "<job-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "request-id", Usage: "Stable request ID to reuse when retrying an uncertain submission"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				requestID string
			}{
				requestID: cmd.Flag[string]("request-id"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			id := opts.requestID
			if id == "" {
				var value [16]byte
				_, _ = rand.Read(value[:])
				value[6] = (value[6] & 0x0f) | 0x40
				value[8] = (value[8] & 0x3f) | 0x80
				id = fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
			}
			result, err := c.DoJSON[types.JobRunResponse](cmd.Ctx, http.MethodPost, clitypes.JobAction(c.EnvID(), cmd.Args[0], "run"), nil, http.Header{"Idempotency-Key": []string{id}})
			if err != nil {
				return fmt.Errorf("failed to queue job (reuse --request-id %s if delivery is uncertain): %w", id, err)
			}

			if !result.Success {
				return fmt.Errorf("job %s failed: %s", cmd.Args[0], result.Message)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			output.Success("%s", result.Message)
			output.KeyValue("Run ID", result.RunID)
			output.KeyValue("Status", string(result.Status))
			return nil
		},
	}
	cmdutil.SetResource(jobRef, cmd)
	return cmd
}

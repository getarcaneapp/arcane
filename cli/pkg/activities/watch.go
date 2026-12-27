package activities

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	activityFollower struct {
		cmd    *cobra.Command
		client *client.Client
		id     string
		seen   map[string]bool
		result types.Activity
	}
)

const watchLimit = 100

var errWatchDone = errors.New("activity finished")

func newWatchCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "watch [activity-id]",
		Short: "Follow background activities as they happen",
		Long: `Follow background activities as they happen, until you press Ctrl+C.

With an activity ID, print the output of that activity until it ends. The command fails when the activity failed or was cancelled.
With --json, each update is one JSON object on its own line.`,
		Example:      "  arcane-cli activities watch\n  arcane-cli activities watch <activity-id>",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				return watchAll(cmd, c)
			}
			if _, _, resolveErr := activityRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd)); resolveErr != nil {
				return resolveErr
			}
			return watchOne(cmd, c, args[0])
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func watchAll(cmd *cobra.Command, c *client.Client) error {
	agentID := ""
	if app, ok := runtime.From(cmd.Context()); ok {
		agentID = app.EnvOverride
	}
	jsonMode := cmdutil.JSONOutputEnabled(cmd)
	if !jsonMode {
		_, _ = fmt.Fprintln(output.Stderr(), "Waiting for activities. Press Ctrl+C to stop.")
	}
	listed := map[string]bool{}
	last := map[string]string{}
	return cmdutil.FollowEvents(cmd.Context(), c, cmdutil.EventStreamSpec{
		Channel: types.StreamChannelActivities,
		Limit:   watchLimit,
		Handle: func(event types.StreamEvent) error {
			update := event.Activity
			if update == nil || agentID != "" && update.EnvironmentID != agentID {
				return nil
			}
			if update.Type == "error" {
				output.Warning("Could not read the activities of agent %s: %s", update.EnvironmentID, update.Error)
				return nil
			}
			items := update.Activities
			if update.Activity != nil {
				items = append(items, *update.Activity)
			}
			for _, item := range items {
				state := string(item.Status) + "\n" + item.Step
				if last[item.ID] == state {
					continue
				}
				last[item.ID] = state
				if update.Type == "snapshot" && !listed[update.EnvironmentID] && item.EndedAt != nil {
					continue
				}
				if printErr := printUpdate(update.EnvironmentID, item, jsonMode); printErr != nil {
					return printErr
				}
			}
			if update.Type == "snapshot" {
				listed[update.EnvironmentID] = true
			}
			return nil
		},
	})
}

func printUpdate(agentID string, item types.Activity, jsonMode bool) error {
	if jsonMode {
		return cmdutil.PrintJSONLine(types.ActivityStreamEvent{
			Timestamp:     time.Now(),
			Type:          "activity",
			EnvironmentID: agentID,
			Activity:      &item,
		})
	}
	line := fmt.Sprintf("%s  %-9s  %s", output.Time(cmp.Or(kit.FromPtr(item.EndedAt), kit.FromPtr(item.UpdatedAt), item.StartedAt)), item.Status, item.Type)
	if resource := resourceLabel(item); resource != "" {
		line += " " + resource
	}
	if agent := cmp.Or(item.SourceEnvironmentName, item.EnvironmentName); agent != "" {
		line += " on " + agent
	}
	detail := cmp.Or(kit.FromPtr(item.Error), item.Step, item.LatestMessage)
	if item.EndedAt != nil {
		detail = cmp.Or(kit.FromPtr(item.Error), item.LatestMessage, item.Step)
	}
	if detail != "" {
		line += ": " + detail
	}
	if item.EndedAt == nil {
		if item.Progress != nil && *item.Progress > 0 {
			line += " (" + strconv.Itoa(*item.Progress) + "%)"
		}
		return output.Line(line)
	}
	return output.Line(line + "  [" + item.ID + "]")
}

func watchOne(cmd *cobra.Command, c *client.Client, id string) error {
	follower := &activityFollower{cmd: cmd, client: c, id: id, seen: map[string]bool{}}
	err := cmdutil.FollowEvents(cmd.Context(), c, cmdutil.EventStreamSpec{
		Channel:   types.StreamChannelActivities,
		Limit:     watchLimit,
		Connected: follower.refresh,
		Handle: func(event types.StreamEvent) error {
			update := event.Activity
			if update == nil {
				return nil
			}
			if update.Message != nil && update.Message.ActivityID == id {
				return follower.printMessage(*update.Message)
			}
			if kit.FromPtr(update.Activity).ID == id {
				if update.Activity.EndedAt == nil {
					return nil
				}
				return follower.refresh()
			}
			for _, item := range update.Activities {
				if item.ID == id {
					return follower.refresh()
				}
			}
			return nil
		},
	})
	if !errors.Is(err, errWatchDone) {
		return err
	}
	item := follower.result
	if cmdutil.JSONOutputEnabled(cmd) {
		if printErr := printUpdate(c.EnvID(), item, true); printErr != nil {
			return printErr
		}
	}
	if item.Status != types.ActivityStatusSuccess {
		return fmt.Errorf("activity %s %s", id, cmp.Or(kit.FromPtr(item.Error), string(item.Status)))
	}
	if !cmdutil.JSONOutputEnabled(cmd) {
		output.Success("Activity %s finished", id)
	}
	return nil
}

func (f *activityFollower) refresh() error {
	detail, err := f.client.GetJSON[types.ActivityDetail](f.cmd.Context(), clitypes.Activity(f.client.EnvID(), f.id)+"?limit=1000")
	if err != nil {
		return fmt.Errorf("failed to get activity: %w", err)
	}
	for _, message := range detail.Data.Messages {
		if printErr := f.printMessage(message); printErr != nil {
			return printErr
		}
	}
	if detail.Data.Activity.EndedAt == nil {
		return nil
	}
	f.result = detail.Data.Activity
	return errWatchDone
}

func (f *activityFollower) printMessage(message types.ActivityMessage) error {
	if f.seen[message.ID] {
		return nil
	}
	f.seen[message.ID] = true
	if cmdutil.JSONOutputEnabled(f.cmd) {
		return cmdutil.PrintJSONLine(types.ActivityStreamEvent{
			Timestamp:     message.CreatedAt,
			Type:          "message",
			EnvironmentID: f.client.EnvID(),
			ActivityID:    f.id,
			Message:       &message,
		})
	}
	return output.Line(fmt.Sprintf("%s  %-7s  %s", output.Time(message.CreatedAt), message.Level, message.Message))
}

package events

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	watcher struct {
		cmd    *cobra.Command
		client *client.Client
		query  url.Values
		seen   map[string]bool
		since  time.Time
	}
)

const (
	watchPageSize = 100
	storeDelay    = 500 * time.Millisecond
)

func newRecentCmd() *cobra.Command {
	var opts struct {
		types []string
		limit int
	}
	command := &cobra.Command{
		Use:          "recent",
		Short:        "Show the newest events of each agent",
		Example:      "  arcane-cli admin events recent --type container --type image --limit 5",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			query := url.Values{
				"limit": {strconv.Itoa(opts.limit)},
				"type":  opts.types,
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.Event]{
				Method:         http.MethodGet,
				Path:           clitypes.EventsRecent(c.EnvID()) + "?" + query.Encode(),
				FailureMessage: "failed to list recent events",
				Render: func(data []types.Event) error {
					rows := make([][]string, len(data))
					for i, event := range data {
						rows[i] = eventRow(event)
					}
					return cmdutil.PrintTable(cmd, eventHeaders, rows, cmdutil.TableSummary{Resource: "events"})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	command.Flags().StringArrayVar(&opts.types, "type", nil, "Event type or category to show, such as container (repeatable)")
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of events for each type")
	return command
}

func newClearCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "clear",
		Short:        "Delete every event, or every event of one agent",
		Example:      "  arcane-cli admin events clear\n  arcane-cli admin events clear --agent <agent-id>",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			spec := cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         "Delete every event of every agent? The event history cannot be restored.",
				Path:           clitypes.Events(),
				FailureMessage: "failed to delete events",
				SuccessMessage: "All events deleted",
			}
			if app, ok := runtime.From(cmd.Context()); ok && app.EnvOverride != "" {
				spec = cmdutil.DeleteSpec{
					Force:          opts.force,
					Prompt:         fmt.Sprintf("Delete every event of agent %s? The event history cannot be restored.", app.EnvOverride),
					Path:           cmdutil.AppendQuery(clitypes.Events(), url.Values{"environmentId": {app.EnvOverride}}),
					FailureMessage: "failed to delete events",
					SuccessMessage: fmt.Sprintf("All events of agent %s deleted", app.EnvOverride),
				}
			}
			return cmdutil.RunDelete(cmd, c, spec)
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newWatchCmd() *cobra.Command {
	var opts struct {
		severity string
		types    []string
	}
	command := &cobra.Command{
		Use:          "watch",
		Short:        "Print new events as they happen",
		Long:         "Print new events as they happen, until you press Ctrl+C. With --json, each event is one JSON object on its own line.",
		Example:      "  arcane-cli admin events watch --type container --severity error",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			query := url.Values{
				"limit": {strconv.Itoa(watchPageSize)},
				"sort":  {"timestamp"},
				"order": {"desc"},
			}
			if opts.severity != "" {
				query.Set("severity", opts.severity)
			}
			if len(opts.types) > 0 {
				query.Set("type", strings.Join(opts.types, ","))
			}
			if app, ok := runtime.From(cmd.Context()); ok && app.EnvOverride != "" {
				query.Set("environmentId", app.EnvOverride)
			}
			watch := &watcher{cmd: cmd, client: c, query: query, seen: map[string]bool{}}
			var last uint64
			return cmdutil.FollowEvents(cmd.Context(), c, cmdutil.EventStreamSpec{
				Channel:   types.StreamChannelEvents,
				Connected: watch.start,
				Handle: func(event types.StreamEvent) error {
					if event.EventLog == nil {
						return nil
					}
					var newest uint64
					for _, change := range event.EventLog.Changes {
						for _, revision := range change.Kinds {
							newest = max(newest, revision)
						}
					}
					if newest == last {
						return nil
					}
					last = newest
					select {
					case <-cmd.Context().Done():
						return nil
					case <-time.After(storeDelay):
					}
					return watch.printNew()
				},
			})
		},
	}
	command.Flags().StringSliceVar(&opts.types, "type", nil, "Only events of this type or category, such as container or container.start")
	cmdutil.EnumVarP(command, command.Flags(), &opts.severity, "severity", "", "", "Only events of this severity", "info", "success", "warning", "error")
	return command
}

func (w *watcher) start() error {
	existing, err := w.page(0)
	if err != nil {
		return err
	}
	for _, event := range existing {
		w.seen[event.ID] = true
	}
	if len(existing) > 0 {
		w.since = existing[0].Timestamp
	}
	if !cmdutil.JSONOutputEnabled(w.cmd) {
		_, _ = fmt.Fprintln(output.Stderr(), "Waiting for events. Press Ctrl+C to stop.")
	}
	return nil
}

func (w *watcher) printNew() error {
	var fresh []types.Event
	for offset := 0; ; offset += watchPageSize {
		page, err := w.page(offset)
		if err != nil {
			return err
		}
		known := false
		for _, event := range page {
			if w.seen[event.ID] || event.Timestamp.Before(w.since) {
				known = true
				continue
			}
			w.seen[event.ID] = true
			fresh = append(fresh, event)
		}
		if known || len(page) < watchPageSize {
			break
		}
	}
	for _, event := range slices.Backward(fresh) {
		if err := w.print(event); err != nil {
			return err
		}
	}
	return nil
}

func (w *watcher) print(event types.Event) error {
	if cmdutil.JSONOutputEnabled(w.cmd) {
		return cmdutil.PrintJSONLine(event)
	}
	row := eventRow(event)
	line := fmt.Sprintf("%s  %-7s  %s", output.Time(event.Timestamp), event.Severity, event.Title)
	if resource := row[4]; resource != "" && !strings.Contains(event.Title, *event.ResourceName) {
		line += ": " + resource
	}
	if user := row[5]; user != "" {
		line += " by " + user
	}
	return output.Line(line)
}

func (w *watcher) page(offset int) ([]types.Event, error) {
	path := cmdutil.AppendQuery(clitypes.Events()+"?"+w.query.Encode(), url.Values{"start": {strconv.Itoa(offset)}})
	result, err := w.client.DoJSON[types.Paginated[types.Event]](w.cmd.Context(), http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list events: %w", err)
	}
	return result.Data, nil
}

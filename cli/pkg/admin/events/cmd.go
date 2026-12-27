package events

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var eventHeaders = []string{"ID", "SEVERITY", "TYPE", "TITLE", "RESOURCE", "USER", "CREATED"}

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "events",
		Aliases:     []string{"event", "evt"},
		Short:       "Manage events",
	}
	command.AddCommand(newListCmd())
	command.AddCommand(newDeleteCmd())
	command.AddCommand(newStatsCmd())
	command.AddCommand(newRecentCmd())
	command.AddCommand(newClearCmd())
	command.AddCommand(newWatchCmd())
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		severity string
		search   string
		sort     string
		order    string
		types    []string
		limit    int
		start    int
		all      bool
		envOnly  bool
	}
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List events",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			endpoint := clitypes.Events()
			if opts.envOnly {
				endpoint = clitypes.EventsEnvironment(c.EnvID())
			}

			query := url.Values{}
			for key, value := range map[string]string{
				"severity": opts.severity,
				"search":   opts.search,
				"sort":     opts.sort,
				"order":    opts.order,
				"type":     strings.Join(opts.types, ","),
			} {
				if value != "" {
					query.Set(key, value)
				}
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Event]{
				Query:    query,
				Resource: "events",
				Endpoint: endpoint,
				Params:   cmdutil.ListParams{Resource: "events", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  eventHeaders,
				Row:      eventRow,
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	command.Annotations["arcane:scope-flag"] = "per-agent"
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of events to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	command.Flags().BoolVar(&opts.envOnly, "per-agent", false, "List each agent's events instead of global events")
	command.Flags().StringVar(&opts.search, "search", "", "Only show events whose title, description, resource or user contains this text")
	command.Flags().StringSliceVar(&opts.types, "type", nil, "Only show events of this type or category, such as container or container.start")
	cmdutil.EnumVarP(command, command.Flags(), &opts.severity, "severity", "", "", "Filter by severity", "info", "success", "warning", "error")
	cmdutil.EnumVarP(command, command.Flags(), &opts.sort, "sort", "", "timestamp", "Field to sort by", "timestamp", "severity", "type", "title", "resourceName", "resourceType", "username")
	cmdutil.EnumVarP(command, command.Flags(), &opts.order, "order", "", "desc", "Sort order", "asc", "desc")
	return command
}

func eventRow(evt types.Event) []string {
	resource := kit.FromPtr(evt.ResourceName)
	if resource != "" && kit.FromPtr(evt.ResourceType) != "" {
		resource += " (" + *evt.ResourceType + ")"
	}
	return []string{
		evt.ID,
		evt.Severity,
		evt.Type,
		evt.Title,
		resource,
		kit.FromPtr(evt.Username),
		output.Time(evt.Timestamp),
	}
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <event-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete event",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete event %s?", args[0]),
				Path:           clitypes.Event(args[0]),
				FailureMessage: "failed to delete event",
				SuccessMessage: fmt.Sprintf("Event %s deleted", args[0]),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newStatsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "stats",
		Short:        "Show event counts by severity",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.EventsStats()
			if app, ok := runtime.From(cmd.Context()); ok && app.EnvOverride != "" {
				path = cmdutil.AppendQuery(path, url.Values{"environmentId": {app.EnvOverride}})
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EventSeverityCounts]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to get event stats",
				Render: func(data types.EventSeverityCounts) error {
					output.Header("Event Stats")
					output.KeyValue("Total", data.Total)
					output.KeyValue("Info", data.Info)
					output.KeyValue("Success", data.Success)
					output.KeyValue("Warning", data.Warning)
					output.KeyValue("Error", data.Error)
					return nil
				},
			})
		},
	}
}

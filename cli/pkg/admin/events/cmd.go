package events

import (
	"fmt"
	"net/http"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "events",
		Aliases:  []string{"event", "evt"},
		Synopsis: "Manage events",
		Commands: cli.Commands{
			newListCmd(),
			newDeleteCmd(),
			newStatsCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List events",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of events to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cli.Flag[bool]{Name: "per-agent", Usage: "List each agent's events instead of global events"},
		},
		Before: func(cmd *cli.Context) error {
			cmd.SetState(cmdutil.CommandScope{Name: cmdutil.ScopeRead, Flag: "per-agent", MergedActionFlag: ""})
			return cmdutil.NoArgs(cmd)
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit   int
				start   int
				all     bool
				envOnly bool
			}{
				limit:   cmd.Flag[int]("limit"),
				start:   cmd.Flag[int]("start"),
				all:     cmd.Flag[bool]("all"),
				envOnly: cmd.Flag[bool]("per-agent"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			endpoint := clitypes.Events()
			if opts.envOnly {
				endpoint = clitypes.EventsEnvironment(c.EnvID())
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Event]{
				Resource: "events",
				Endpoint: endpoint,
				Params:   cmdutil.ListParams{Resource: "events", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "TYPE", "RESOURCE", "USER", "TIMESTAMP"},
				Row: func(evt types.Event) []string {
					resource := ""
					if evt.ResourceName != nil && evt.ResourceType != nil {
						resource = fmt.Sprintf("%s (%s)", *evt.ResourceName, *evt.ResourceType)
					}
					return []string{
						evt.ID,
						evt.Type,
						resource,
						kit.FromPtr(evt.Username),
						evt.Timestamp.String(),
					}
				},
			})
		},
	}
	return command
}

func newDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete event",
		Usage:    "<event-id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete event %s?", cmd.Args[0]),
				Path:           clitypes.Event(cmd.Args[0]),
				FailureMessage: "failed to delete event",
				SuccessMessage: "Event deleted successfully",
			})
		},
	}
	return command
}

func newStatsCmd() *cli.Command {
	return &cli.Command{
		Name:     "stats",
		Synopsis: "Show global event counts by severity",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EventSeverityCounts]{
				Method:         http.MethodGet,
				Path:           clitypes.EventsStats(),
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

package diagnostics

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

const maxProfileSeconds = 120

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "diagnostics",
		Aliases: []string{"diag"},
		Short:   "Inspect and watch the Arcane server process",
	}
	command.AddCommand(
		newActorsCmd(),
		newGoroutinesCmd(),
		newCommandLineCmd(),
		newProfileCmd(),
		newRuntimeCmd(),
		newConnectionsCmd(),
		newDatabaseCmd(),
		newLogsCmd(),
		newLeaksCmd(),
	)
	return command
}

func newActorsCmd() *cobra.Command {
	var opts struct {
		all   bool
		watch bool
	}
	command := &cobra.Command{
		Use:          "actors",
		Short:        "Show the workers that run background work, and their failures",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			if opts.watch {
				cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.watch {
				return watchActors(cmd, opts.all)
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			data, err := c.DoJSON[types.ActorDiagnostics](cmd.Context(), http.MethodGet, clitypes.DiagnosticsActors(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to get actor diagnostics: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(data)
			}
			if data.Error != "" {
				return errors.New(data.Error)
			}
			return printActors(cmd, data, opts.all)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, "Include idle workers")
	command.Flags().BoolVarP(&opts.watch, "watch", "w", false, "Keep updating until interrupted")
	return command
}

func printActors(cmd *cobra.Command, data types.ActorDiagnostics, all bool) error {
	output.Header("Actors")
	output.KeyValue("Ready", data.Ready)
	for _, host := range data.Hosts {
		output.KeyValue("Host", host.Address)
		output.KeyValue("Last Check", host.LastHealthCheck)
	}
	for _, status := range slices.Sorted(maps.Keys(data.Runs)) {
		output.KeyValue("Runs "+strings.ReplaceAll(status, "_", " "), data.Runs[status])
	}

	var rows, failures [][]string
	idle := 0
	for _, actor := range data.ActorTypes {
		for _, failure := range actor.RecentFailures {
			failures = append(failures, []string{output.Time(failure.FailedAt), actor.ActorType, failure.Method, strconv.Itoa(failure.Attempts), failure.LastError})
		}
		if !all && actor.ActiveActors+actor.LeasedAlarms+actor.DeadJobs == 0 {
			idle++
			continue
		}
		rows = append(rows, []string{
			actor.ActorType,
			strconv.Itoa(actor.ActiveActors),
			strconv.Itoa(actor.PendingJobs),
			strconv.Itoa(actor.LeasedAlarms),
			strconv.Itoa(actor.CompletedJobs),
			strconv.Itoa(actor.DeadJobs),
			output.Time(actor.NextAlarmAt),
		})
	}
	if err := cmdutil.PrintTable(cmd, []string{"TYPE", "ACTIVE", "WAITING", "RUNNING", "COMPLETED", "FAILED", "NEXT RUN"}, rows, cmdutil.TableSummary{Resource: "busy workers"}); err != nil {
		return err
	}
	if idle > 0 {
		output.Info("%d idle workers are hidden. Use --all to show them.", idle)
	}
	if len(failures) == 0 {
		return nil
	}
	output.Header("Recent Failures")
	return output.Table([]string{"TIME", "TYPE", "METHOD", "ATTEMPTS", "ERROR"}, failures)
}

func newGoroutinesCmd() *cobra.Command {
	var opts struct {
		limit  int
		stacks bool
	}
	command := &cobra.Command{
		Use:          "goroutines",
		Short:        "Show what the server's goroutines are doing, grouped by stack",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			data, err := c.DoJSON[types.GoroutineProfile](cmd.Context(), http.MethodGet, clitypes.DiagnosticsGoroutines(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to get goroutine diagnostics: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(data)
			}
			output.Header("Goroutines")
			output.KeyValue("Total", data.Total)
			output.KeyValue("Different Stacks", len(data.Groups))
			output.KeyValue("Captured", data.CapturedAt)
			groups := data.Groups
			if opts.limit > 0 && len(groups) > opts.limit {
				groups = groups[:opts.limit]
			}
			if !opts.stacks {
				rows := make([][]string, len(groups))
				for i, group := range groups {
					location := ""
					if len(group.Frames) > 0 {
						location = group.Frames[0].Function
					}
					rows[i] = []string{strconv.Itoa(group.Count), location, group.Label}
				}
				return cmdutil.PrintTable(cmd, []string{"COUNT", "NOW IN", "STARTED IN"}, rows, cmdutil.TableSummary{Resource: "stacks"})
			}
			for _, group := range groups {
				output.Header("%d × %s", group.Count, group.Label)
				for _, frame := range group.Frames {
					if lineErr := output.Line(fmt.Sprintf("  %s\n      %s:%d", frame.Function, frame.File, frame.Line)); lineErr != nil {
						return lineErr
					}
				}
			}
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of stacks to show, largest first (0 for all)")
	command.Flags().BoolVar(&opts.stacks, "stacks", false, "Print the full stack of each group")
	return command
}

func newCommandLineCmd() *cobra.Command {
	command := &cobra.Command{
		Use:          "cmdline",
		Short:        "Show the command line of the server process",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			data, err := c.DoRaw(cmd.Context(), http.MethodGet, clitypes.DiagnosticsCommandLine(c.EnvID()), nil)
			if err != nil {
				return fmt.Errorf("failed to get the command line: %w", err)
			}
			parts := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(parts)
			}
			return output.Line(strings.Join(parts, " "))
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	return command
}

func newProfileCmd() *cobra.Command {
	var opts struct {
		output  string
		seconds int
		text    bool
	}
	profiles := []string{"cpu", "heap", "goroutine", "goroutineleak", "allocs", "block", "mutex", "threadcreate", "trace"}
	command := &cobra.Command{
		Use:   "profile <" + strings.Join(profiles, "|") + ">",
		Short: "Download a performance profile of the server",
		Long: `Download a performance profile of the server.

Open a profile with ` + "`go tool pprof <file>`" + ` and a trace with ` + "`go tool trace <file>`" + `.
A profile can contain names and paths from your system, so check it before you share it.`,
		Example:      "  arcane-cli admin diagnostics profile heap\n  arcane-cli admin diagnostics profile cpu --seconds 30 -o cpu.pprof\n  arcane-cli admin diagnostics profile goroutine --text",
		Args:         cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs:    profiles,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			timed := name == "cpu" || name == "trace"
			if opts.text && timed {
				return fmt.Errorf("--text does not work with %s", name)
			}
			if opts.seconds < 0 || opts.seconds > maxProfileSeconds {
				return fmt.Errorf("--seconds must be between 1 and %d", maxProfileSeconds)
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			query := url.Values{}
			if opts.seconds > 0 {
				query.Set("seconds", strconv.Itoa(opts.seconds))
			}
			if opts.text {
				query.Set("debug", "2")
			}
			spec := cmdutil.SaveSpec{
				Path:           cmdutil.AppendQuery(clitypes.DiagnosticsProfile(c.EnvID(), name), query),
				OutputFile:     opts.output,
				DefaultName:    name + ".pprof",
				FailureMessage: fmt.Sprintf("failed to download the %s profile", name),
				Timeout:        5 * time.Minute,
				AbsolutePath:   true,
			}
			switch {
			case name == "cpu":
				spec.Path = cmdutil.AppendQuery(clitypes.DiagnosticsProfile(c.EnvID(), "profile"), query)
			case name == "trace":
				spec.DefaultName = "trace.out"
			case opts.text && opts.output == "":
				spec.OutputFile = "-"
			}
			return cmdutil.SaveDownload(cmd, c, spec)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, command)
	command.Flags().StringVarP(&opts.output, "output-file", "o", "", "File to write, or - for standard output (default <profile>.pprof)")
	command.Flags().IntVar(&opts.seconds, "seconds", 0, "How long to record, up to 120 (default 30 for cpu, 1 for trace)")
	command.Flags().BoolVar(&opts.text, "text", false, "Print a readable dump instead of the binary profile")
	return command
}

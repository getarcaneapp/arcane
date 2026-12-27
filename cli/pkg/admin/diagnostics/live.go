package diagnostics

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/streams/logs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	liveUpdate struct {
		value any
		show  func() error
		line  string
	}

	liveCommand struct {
		parse   func(cmd *cobra.Command, frame []byte) (liveUpdate, error)
		path    string
		name    string
		short   string
		aliases []string
	}

	logFilter struct {
		tail   string
		level  string
		search string
		follow bool
	}

	logPrinter struct {
		err     error
		cmd     *cobra.Command
		filter  logFilter
		history []logs.Entry
		limit   int
		mu      sync.Mutex
		live    bool
	}
)

const (
	serverLogCapacity = 1000
	serverLogPause    = time.Second
	liveLong          = "\n\nThe view updates until you press Ctrl+C. When the output is not a terminal, each update is one line; with --json, one JSON object."
)

var (
	errOneUpdate = errors.New("one update received")
	logLevels    = []string{"debug", "info", "warn", "error"}
)

func newRuntimeCmd() *cobra.Command {
	return newLiveCmd(liveCommand{
		name:  "runtime",
		short: "Watch the memory, goroutines and garbage collection of the server",
		path:  clitypes.DiagnosticsRuntimeStream(),
		parse: func(_ *cobra.Command, frame []byte) (liveUpdate, error) {
			data, err := decodeSnapshot(frame)
			if err != nil {
				return liveUpdate{}, err
			}
			return liveUpdate{
				value: data,
				line: fmt.Sprintf("%s  uptime %s  goroutines %d  heap %s  memory %s  gc cycles %d  connections %d",
					output.Time(data.Timestamp), output.Duration(time.Duration(data.Runtime.UptimeSeconds)*time.Second), data.Runtime.Goroutines,
					output.UnsignedBytes(data.Memory.HeapAlloc), output.UnsignedBytes(data.Memory.Sys), data.GC.NumGC, len(data.WebSocket.Connections)),
				show: func() error {
					printRuntime(data)
					return nil
				},
			}, nil
		},
	})
}

func newConnectionsCmd() *cobra.Command {
	return newLiveCmd(liveCommand{
		name:    "connections",
		aliases: []string{"connection"},
		short:   "Watch the open live connections, such as logs and terminals",
		path:    clitypes.DiagnosticsRuntimeStream(),
		parse: func(cmd *cobra.Command, frame []byte) (liveUpdate, error) {
			data, err := decodeSnapshot(frame)
			if err != nil {
				return liveUpdate{}, err
			}
			connections := data.WebSocket.Connections
			slices.SortFunc(connections, func(a, b types.WebSocketConnectionInfo) int {
				return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.ID, b.ID))
			})
			counts := map[string]int{}
			rows := make([][]string, len(connections))
			for i, connection := range connections {
				kind := strings.ReplaceAll(connection.Kind, "_", " ")
				counts[kind]++
				rows[i] = []string{kind, connection.ResourceID, connection.ClientIP, connection.UserID, output.Time(connection.StartedAt)}
			}
			line := []string{output.Time(data.Timestamp), output.Count(len(connections), "connections")}
			for _, kind := range slices.Sorted(maps.Keys(counts)) {
				line = append(line, fmt.Sprintf("%s %d", kind, counts[kind]))
			}
			return liveUpdate{
				value: data.WebSocket,
				line:  strings.Join(line, "  "),
				show: func() error {
					return cmdutil.PrintTable(cmd, []string{"TYPE", "RESOURCE", "CLIENT IP", "USER ID", "STARTED"}, rows, cmdutil.TableSummary{Resource: "connections"})
				},
			}, nil
		},
	})
}

func newDatabaseCmd() *cobra.Command {
	var limit int
	command := newLiveCmd(liveCommand{
		name:    "database",
		aliases: []string{"db"},
		short:   "Watch the size, tables and connections of the server's database",
		path:    clitypes.DiagnosticsStream("database"),
		parse: func(cmd *cobra.Command, frame []byte) (liveUpdate, error) {
			var data types.DatabaseDiagnostics
			if err := json.Unmarshal(frame, &data); err != nil {
				return liveUpdate{}, fmt.Errorf("failed to decode database diagnostics: %w", err)
			}
			if data.Error != "" {
				return liveUpdate{}, fmt.Errorf("failed to read the database: %s", data.Error)
			}
			line := []string{output.Time(time.Now()), "size " + output.Bytes(databaseSize(data))}
			for _, pool := range data.Pools {
				line = append(line, fmt.Sprintf("%s %d of %d in use, %d waits", pool.Name, pool.InUse, pool.MaxOpen, pool.WaitCount))
			}
			return liveUpdate{
				value: data,
				line:  strings.Join(line, "  "),
				show:  func() error { return printDatabase(cmd, data, limit) },
			}, nil
		},
	})
	command.Flags().IntVarP(&limit, "limit", "n", 10, "Number of tables to show, largest first (0 for all)")
	return command
}

func newLiveCmd(spec liveCommand) *cobra.Command {
	var once bool
	command := &cobra.Command{
		Use:          spec.name,
		Aliases:      spec.aliases,
		Short:        spec.short,
		Long:         spec.short + "." + liveLong,
		Example:      fmt.Sprintf("  arcane-cli admin diagnostics %[1]s\n  arcane-cli admin diagnostics %[1]s --once --json", spec.name),
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := managerClient(cmd)
			if err != nil {
				return err
			}
			return watch(cmd, c, spec.path, once, func(frame []byte) (liveUpdate, error) { return spec.parse(cmd, frame) })
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	command.Flags().BoolVar(&once, "once", false, "Print one sample and exit")
	return command
}

func managerClient(cmd *cobra.Command) (*client.Client, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, err
	}
	if c.EnvID() != types.LocalDockerEnvironmentID {
		return nil, errors.New("this command only works on the Arcane server itself; leave out --agent")
	}
	return c, nil
}

func watch(cmd *cobra.Command, c *client.Client, path string, once bool, parse func([]byte) (liveUpdate, error)) error {
	conn, err := c.DialWebSocket(cmd.Context(), path, nil)
	if err != nil {
		return fmt.Errorf("failed to read diagnostics: %w", err)
	}
	err = cmdutil.ReadStream(cmd.Context(), conn, func(_ websocket.MessageType, frame []byte) error {
		update, parseErr := parse(frame)
		if parseErr != nil {
			return parseErr
		}
		terminal := output.IsTerminal(output.Stdout())
		var printErr error
		switch {
		case cmdutil.JSONOutputEnabled(cmd):
			printErr = cmdutil.PrintJSONLine(update.value)
		case !once && !terminal:
			printErr = output.Line(update.line)
		default:
			if !once {
				_, printErr = fmt.Fprint(output.Stdout(), "\x1b[H\x1b[2J")
			}
			printErr = cmp.Or(printErr, update.show())
		}
		if printErr == nil && once {
			return errOneUpdate
		}
		return printErr
	})
	if errors.Is(err, errOneUpdate) {
		return nil
	}
	return err
}

func decodeSnapshot(frame []byte) (types.Diagnostics, error) {
	var message types.DiagnosticsMessage
	if err := json.Unmarshal(frame, &message); err != nil {
		return types.Diagnostics{}, fmt.Errorf("failed to decode diagnostics: %w", err)
	}
	if message.Snapshot == nil {
		return types.Diagnostics{}, errors.New(cmp.Or(message.Error, "the server sent no diagnostics"))
	}
	return *message.Snapshot, nil
}

func printRuntime(data types.Diagnostics) {
	leaked := "not scanned"
	if !data.Runtime.LeakScannedAt.IsZero() || data.Runtime.LeakedGoroutines > 0 {
		leaked = strconv.Itoa(data.Runtime.LeakedGoroutines)
	}
	output.Header("Runtime")
	output.KeyValue("Uptime", output.Duration(time.Duration(data.Runtime.UptimeSeconds)*time.Second))
	output.KeyValue("Goroutines", data.Runtime.Goroutines)
	output.KeyValue("Leaked Goroutines", leaked)
	output.KeyValue("WebSocket Workers", data.Runtime.WSWorkerGoroutines)
	output.KeyValue("Cgo Calls", data.Runtime.NumCgoCall)
	output.KeyValue("Go Version", data.Runtime.GoVersion)
	output.KeyValue("Platform", data.Runtime.OS+"/"+data.Runtime.Arch)
	output.KeyValue("CPUs", fmt.Sprintf("%d (Go uses up to %d)", data.Runtime.NumCPU, data.Runtime.GOMAXPROCS))

	output.Header("Memory")
	output.KeyValue("Heap Allocated", output.UnsignedBytes(data.Memory.HeapAlloc))
	output.KeyValue("Heap in Use", output.UnsignedBytes(data.Memory.HeapInuse))
	output.KeyValue("Heap Idle", output.UnsignedBytes(data.Memory.HeapIdle-min(data.Memory.HeapReleased, data.Memory.HeapIdle)))
	output.KeyValue("Heap Released", output.UnsignedBytes(data.Memory.HeapReleased))
	output.KeyValue("Heap Reserved", output.UnsignedBytes(data.Memory.HeapSys))
	output.KeyValue("Heap Objects", data.Memory.HeapObjects)
	output.KeyValue("Stacks in Use", output.UnsignedBytes(data.Memory.StackInuse))
	output.KeyValue("Allocated Since Start", output.UnsignedBytes(data.Memory.TotalAlloc))
	output.KeyValue("Total from System", output.UnsignedBytes(data.Memory.Sys))

	output.Header("Garbage Collection")
	output.KeyValue("Cycles", data.GC.NumGC)
	output.KeyValue("Forced Cycles", data.Memory.NumForcedGC)
	output.KeyValue("Total Pause", output.Duration(time.Duration(data.GC.PauseTotalNs)))
	output.KeyValue("Last Cycle", data.GC.LastGC)
	output.KeyValue("Next at Heap Size", output.UnsignedBytes(data.Memory.NextGC))
	output.KeyValue("CPU Share", fmt.Sprintf("%.3f%%", data.Memory.GCCPUFraction*100))
}

func databaseSize(data types.DatabaseDiagnostics) int64 {
	var size int64
	for _, database := range data.Databases {
		size += database.SizeBytes + database.WALBytes
	}
	return size
}

func printDatabase(cmd *cobra.Command, data types.DatabaseDiagnostics, limit int) error {
	postgres := data.Provider == "postgres"
	output.Header("Database")
	output.KeyValue("Engine", kit.Ternary(postgres, "PostgreSQL ", "SQLite ")+data.Version)
	output.KeyValue("Schema Version", data.SchemaVersion)
	output.KeyValue("Total Size", output.Bytes(databaseSize(data)))
	if postgres {
		output.KeyValue("Cache Hit Ratio", fmt.Sprintf("%.1f%%", data.CacheHitRatio*100))
		output.KeyValue("Server Connections", fmt.Sprintf("%d of %d", data.ServerConnections, data.MaxServerConnections))
	}
	pools := make([][]string, len(data.Pools))
	for i, pool := range data.Pools {
		pools[i] = []string{
			pool.Name,
			fmt.Sprintf("%d of %d", pool.Open, pool.MaxOpen),
			strconv.Itoa(pool.InUse),
			strconv.Itoa(pool.Idle),
			strconv.FormatInt(pool.WaitCount, 10),
			output.Duration(time.Duration(pool.WaitDurationNs)),
		}
	}
	if err := cmdutil.PrintTable(cmd, []string{"POOL", "OPEN", "BUSY", "IDLE", "WAITS", "WAIT TIME"}, pools); err != nil {
		return err
	}

	for _, database := range data.Databases {
		output.Header("%s", database.Name)
		output.KeyValue("Size", output.Bytes(database.SizeBytes))
		if !postgres {
			output.KeyValue("Reclaimable", output.Bytes(database.FreeBytes))
			output.KeyValue("Write-Ahead Log", output.Bytes(database.WALBytes))
			output.KeyValue("Journal Mode", strings.ToUpper(database.JournalMode))
		}
		tables := slices.SortedFunc(slices.Values(database.Tables), func(a, b types.DatabaseTable) int {
			return cmp.Or(cmp.Compare(b.DataBytes+b.IndexBytes, a.DataBytes+a.IndexBytes), cmp.Compare(a.Name, b.Name))
		})
		if limit > 0 && len(tables) > limit {
			tables = tables[:limit]
		}
		headers := []string{"TABLE", "ROWS", "INDEXES", "DATA SIZE", "INDEX SIZE", "TOTAL SIZE"}
		if postgres {
			headers = append(headers, "DEAD ROWS")
		}
		rows := make([][]string, len(tables))
		for i, table := range tables {
			rows[i] = []string{
				table.Name,
				strconv.FormatInt(table.Rows, 10),
				strconv.Itoa(table.Indexes),
				output.Bytes(table.DataBytes),
				output.Bytes(table.IndexBytes),
				output.Bytes(table.DataBytes + table.IndexBytes),
			}
			if postgres {
				rows[i] = append(rows[i], strconv.FormatInt(table.DeadRows, 10))
			}
		}
		if err := cmdutil.PrintTable(cmd, headers, rows); err != nil {
			return err
		}
		if hidden := len(database.Tables) - len(tables); hidden > 0 {
			output.Info("%s not shown. Use --limit 0 to show every table.", output.Count(hidden, "smaller tables"))
		}
	}
	return nil
}

func watchActors(cmd *cobra.Command, all bool) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	app, _ := runtime.From(cmd.Context())
	return watch(cmd, c, clitypes.DiagnosticsStream("actors"), false, func(frame []byte) (liveUpdate, error) {
		var agents []types.ActorDiagnostics
		if decodeErr := json.Unmarshal(frame, &agents); decodeErr != nil {
			return liveUpdate{}, fmt.Errorf("failed to decode actor diagnostics: %w", decodeErr)
		}
		if !app.AllEnvironments() {
			agents = slices.DeleteFunc(agents, func(agent types.ActorDiagnostics) bool { return agent.EnvironmentID != c.EnvID() })
		}
		line := []string{output.Time(time.Now())}
		for _, agent := range agents {
			name := cmp.Or(agent.EnvironmentName, agent.EnvironmentID)
			if agent.Error != "" {
				line = append(line, name+": "+agent.Error)
				continue
			}
			var active, waiting, failed int
			for _, actor := range agent.ActorTypes {
				active += actor.ActiveActors
				waiting += actor.PendingJobs
				failed += actor.DeadJobs
			}
			line = append(line, fmt.Sprintf("%s: %d active, %d waiting, %d failed", name, active, waiting, failed))
		}
		return liveUpdate{
			value: agents,
			line:  strings.Join(line, "  "),
			show: func() error {
				for _, agent := range agents {
					output.Header("%s", cmp.Or(agent.EnvironmentName, agent.EnvironmentID))
					if agent.Error != "" {
						output.Warning("%s", agent.Error)
						continue
					}
					if printErr := printActors(cmd, agent, all); printErr != nil {
						return printErr
					}
				}
				return nil
			},
		}, nil
	})
}

func newLeaksCmd() *cobra.Command {
	command := &cobra.Command{
		Use:          "leaks",
		Short:        "Search the server for goroutines that can never finish",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := managerClient(cmd)
			if err != nil {
				return err
			}
			conn, err := c.DialWebSocket(cmd.Context(), clitypes.DiagnosticsRuntimeStream(), nil)
			if err != nil {
				return fmt.Errorf("failed to search for leaked goroutines: %w", err)
			}
			request, err := json.Marshal(types.DiagnosticsCommand{ID: "leaks", Type: "leakScan"})
			if err == nil {
				err = conn.Write(cmd.Context(), websocket.MessageText, request)
			}
			if err != nil {
				return errors.Join(fmt.Errorf("failed to search for leaked goroutines: %w", err), conn.CloseNow())
			}
			var report types.GoroutineLeakReport
			err = cmdutil.ReadStream(cmd.Context(), conn, func(_ websocket.MessageType, frame []byte) error {
				var message types.DiagnosticsMessage
				if decodeErr := json.Unmarshal(frame, &message); decodeErr != nil {
					return fmt.Errorf("failed to decode diagnostics: %w", decodeErr)
				}
				if message.Type != "result" {
					return nil
				}
				if message.Error != "" {
					return fmt.Errorf("failed to search for leaked goroutines: %s", message.Error)
				}
				report = kit.FromPtr(message.LeakReport)
				return errOneUpdate
			})
			if !errors.Is(err, errOneUpdate) {
				return cmp.Or(err, cmd.Context().Err(), errors.New("the server closed the connection before the search finished"))
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(report)
			}
			if report.Count == 0 {
				output.Success("No leaked goroutines found")
				return nil
			}
			output.Warning("%s found", output.Count(report.Count, "leaked goroutines"))
			return output.PrintText(report.Profile + "\n")
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

func newLogsCmd() *cobra.Command {
	var filter logFilter
	command := &cobra.Command{
		Use:   "logs",
		Short: "Show the log of the Arcane server",
		Long: fmt.Sprintf(`Show the recent log of the Arcane server, or follow it with --follow until you press Ctrl+C.
The server keeps the last %d lines. With --json, each line is one JSON object.`, serverLogCapacity),
		Example:      "  arcane-cli admin diagnostics logs --level warn\n  arcane-cli admin diagnostics logs --follow --search backup",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			limit := serverLogCapacity
			if filter.tail != "all" {
				parsed, err := strconv.Atoi(filter.tail)
				if err != nil || parsed < 0 {
					return fmt.Errorf("invalid --tail %q: must be a number or all", filter.tail)
				}
				limit = parsed
			}
			c, err := managerClient(cmd)
			if err != nil {
				return err
			}
			return printServerLogs(cmd, c, filter, limit)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	command.Flags().BoolVarP(&filter.follow, "follow", "f", false, "Keep streaming new lines until interrupted")
	command.Flags().StringVar(&filter.tail, "tail", "100", "Number of recent lines to show, or all")
	command.Flags().StringVar(&filter.search, "search", "", "Only show lines whose message contains this text")
	cmdutil.EnumVarP(command, command.Flags(), &filter.level, "level", "", "", "Only show lines of this level or worse", logLevels...)
	return command
}

func printServerLogs(cmd *cobra.Command, c *client.Client, filter logFilter, limit int) error {
	conn, err := c.DialWebSocket(cmd.Context(), clitypes.DiagnosticsStream("logs"), nil)
	if err != nil {
		return fmt.Errorf("failed to read the server log: %w", err)
	}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	printer := &logPrinter{cmd: cmd, filter: filter, limit: limit}
	flush := func() {
		printer.mu.Lock()
		defer printer.mu.Unlock()
		printer.printHistory()
		if printer.err != nil || !filter.follow {
			cancel()
		}
	}
	deadline := time.AfterFunc(5*serverLogPause, flush)
	defer deadline.Stop()
	pause := time.AfterFunc(5*serverLogPause, flush)
	defer pause.Stop()
	received := 0
	err = cmdutil.ReadStream(ctx, conn, func(_ websocket.MessageType, frame []byte) error {
		var entry logs.Entry
		if decodeErr := json.Unmarshal(frame, &entry); decodeErr != nil {
			return fmt.Errorf("failed to decode a server log line: %w", decodeErr)
		}
		received++
		if received == serverLogCapacity {
			defer flush()
		} else if received < serverLogCapacity {
			pause.Reset(serverLogPause)
		}
		return printer.add(entry)
	})
	flush()
	return cmp.Or(err, printer.err)
}

func (p *logPrinter) add(entry logs.Entry) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	level := func(name string) int {
		return slices.IndexFunc(logLevels, func(known string) bool { return strings.HasPrefix(strings.ToLower(name), known) })
	}
	if p.filter.level != "" && level(entry.Level) < level(p.filter.level) ||
		!strings.Contains(strings.ToLower(entry.Message), strings.ToLower(p.filter.search)) {
		return nil
	}
	if p.live {
		return cmp.Or(p.err, p.print(entry))
	}
	p.history = append(p.history, entry)
	return nil
}

func (p *logPrinter) printHistory() {
	if p.live {
		return
	}
	p.live = true
	for _, entry := range p.history[max(len(p.history)-p.limit, 0):] {
		if p.err = p.print(entry); p.err != nil {
			return
		}
	}
	p.history = nil
}

func (p *logPrinter) print(entry logs.Entry) error {
	if cmdutil.JSONOutputEnabled(p.cmd) {
		return cmdutil.PrintJSONLine(entry)
	}
	line := fmt.Sprintf("%s  %-5s  %s", output.Time(entry.Time), entry.Level, entry.Message)
	return output.Line(strings.Join(append([]string{line}, logAttributes("", entry.Attrs)...), "  "))
}

func logAttributes(prefix string, values map[string]any) []string {
	var parts []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		text := fmt.Sprint(values[key])
		switch value := values[key].(type) {
		case map[string]any:
			parts = append(parts, logAttributes(prefix+key+".", value)...)
			continue
		case float64:
			text = strconv.FormatFloat(value, 'f', -1, 64)
			if key == "duration" {
				text = output.Duration(time.Duration(value))
			}
		}
		parts = append(parts, prefix+key+"="+text)
	}
	return parts
}

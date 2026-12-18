package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	charmLog "charm.land/log/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/help"
	"getarcane.dev/cli/v3/internal/logger"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runstate"
	runtimectx "getarcane.dev/cli/v3/internal/runtime"
	"getarcane.dev/cli/v3/pkg/activities"
	"getarcane.dev/cli/v3/pkg/admin"
	"getarcane.dev/cli/v3/pkg/agents"
	"getarcane.dev/cli/v3/pkg/auth"
	"getarcane.dev/cli/v3/pkg/completion"
	configClient "getarcane.dev/cli/v3/pkg/config"
	"getarcane.dev/cli/v3/pkg/containers"
	"getarcane.dev/cli/v3/pkg/doctor"
	"getarcane.dev/cli/v3/pkg/generate"
	"getarcane.dev/cli/v3/pkg/gitops"
	"getarcane.dev/cli/v3/pkg/images"
	"getarcane.dev/cli/v3/pkg/jobs"
	"getarcane.dev/cli/v3/pkg/networks"
	"getarcane.dev/cli/v3/pkg/podman"
	"getarcane.dev/cli/v3/pkg/projects"
	"getarcane.dev/cli/v3/pkg/registries"
	"getarcane.dev/cli/v3/pkg/repos"
	"getarcane.dev/cli/v3/pkg/selfupdate"
	"getarcane.dev/cli/v3/pkg/settings"
	"getarcane.dev/cli/v3/pkg/system"
	"getarcane.dev/cli/v3/pkg/templates"
	"getarcane.dev/cli/v3/pkg/updater"
	"getarcane.dev/cli/v3/pkg/variables"
	"getarcane.dev/cli/v3/pkg/version"
	"getarcane.dev/cli/v3/pkg/volumes"
	"getarcane.dev/cli/v3/pkg/vulnerabilities"
	"getarcane.dev/cli/v3/pkg/webhooks"
)

type invocation struct {
	command *cli.Command // nil at the root
	path    []string
	flags   cli.Flags
	globals []string
	rest    []string
}

const rootName = "arcane-cli"

// Run executes the CLI with args and returns its exit code.
func Run(ctx context.Context, args []string) (int, error) {
	flags := cli.Flags{
		cmdutil.Enum(cli.Flag[string]{Name: "log-level", Default: "info", Usage: "Log level"}, "debug", "info", "warn", "error", "fatal"),
		cli.Flag[string]{Name: "config", Short: "c", Usage: "Path to config file (default ~/.config/arcanecli.yml)"},
		cmdutil.Enum(cli.Flag[string]{Name: "output", Default: "text", Usage: "Output mode"}, "text", "json"),
		cli.Flag[string]{Name: "agent", Usage: "Limit this invocation to one agent ID (default: all agents)"},
		cli.Flag[bool]{Name: "yes", Short: "y", Usage: "Automatic yes to prompts"},
		cli.Flag[bool]{Name: "no-color", Usage: "Disable colored output"},
		cli.Flag[time.Duration]{Name: "request-timeout", Usage: "HTTP request timeout override (e.g. 30s, 2m)"},
		cli.Flag[bool]{Name: "json", Usage: "Alias for --output json"},
		cli.Flag[bool]{Name: "log-json", Usage: "Log in JSON format"},
	}
	commands := Commands()
	instrumentCommandTree(commands, nil, flags)
	rootHelp := help.Page{
		Program: rootName,
		Command: &cli.Command{
			Name:     rootName,
			Help:     "Arcane CLI - The official command line interface for Arcane",
			Commands: slices.Concat(commands, cli.Commands{&cli.Command{Name: "help", Usage: "[command]", Synopsis: "Help about any command"}}),
		},
		Flags: slices.Concat(flags, cli.Flags{cli.Flag[bool]{Name: "version", Short: "v", Usage: "Print version information"}}),
	}
	page := func(inv invocation) help.Page {
		if inv.command == nil {
			return rootHelp
		}
		return commandHelp(inv.path, inv.command, flags)
	}

	inv := resolve(commands, flags, args)
	if inv.command == nil && len(inv.rest) > 0 {
		switch {
		case inv.rest[0] == "help":
			topic := resolve(commands, flags, inv.rest[1:])
			if topic.command == nil && len(topic.rest) > 0 {
				_, _ = fmt.Fprintf(os.Stderr, "Unknown help topic %#q\n", topic.rest)
				help.Write(os.Stderr, rootHelp)
				return 0, nil
			}
			help.Write(os.Stdout, page(topic))
			return 0, nil
		case !strings.HasPrefix(inv.rest[0], "-"):
			return 1, fmt.Errorf("unknown command %q for %q", inv.rest[0], rootName)
		}
	}
	// The library prints help in its own layout, so answer help requests here.
	if errors.Is(cli.NewFlagSet(inv.flags...).Parse(slices.Concat(inv.globals, inv.rest)), cli.ErrHelp) {
		help.Write(os.Stdout, page(inv))
		return 0, nil
	}

	versionText := rootName + " version " + config.Version
	if len(config.Revision) >= 7 {
		versionText += " (" + config.Revision[:7] + ")"
	}
	return (&cli.CLI{
		Name:         rootName,
		Version:      versionText,
		Args:         slices.Concat(inv.path, inv.globals, inv.rest),
		ErrorWriter:  io.Discard,
		Autocomplete: true,
		Flags:        flags,
		Commands:     commands,
		Before:       prepare,
		Action: func(*cli.Context) error {
			help.Write(os.Stdout, rootHelp)
			return nil
		},
	}).Run(ctx)
}

// Commands returns the top-level command tree.
func Commands() cli.Commands {
	generateCmd := generate.Command()
	cmdutil.SetScope(cmdutil.ScopeGlobal, generateCmd)
	return cli.Commands{
		configClient.Command(), completion.NewCommand(), doctor.Command(), generateCmd, version.Command(), auth.Command(),
		containers.Command(), images.Command(vulnerabilities.Command()), volumes.Command(), networks.Command(), projects.Command(), agents.Command(),
		registries.Command(), repos.Command(), templates.Command(), settings.Command(), jobs.Command(), system.Command(),
		updater.Command(), selfupdate.Command(), admin.Command(), gitops.Command(), variables.Command(), variables.SecretsCommand(), activities.Command(),
		webhooks.Command(), podman.Command(),
	}
}

func Execute() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt) //nolint:forbidigo // CLI process context.
	// Restore default handling after the first interrupt so a second one exits.
	context.AfterFunc(ctx, cancel)
	code, err := Run(ctx, os.Args[1:])
	cancel()
	if err != nil {
		output.WriteError(colorprofile.NewWriter(os.Stderr, os.Environ()), err)
		os.Exit(1)
	}
	os.Exit(code)
}

// prepare loads config and runtime state before any command runs.
func prepare(cmd *cli.Context) error {
	if configPath := cmd.Flag[string]("config"); configPath != "" {
		if err := config.SetConfigPath(configPath); err != nil {
			return err
		}
	}

	// Command flags can shadow global ones (config set --log-level, admin --agent scopes).
	commandFlags := cli.NewFlagSet(cmd.Command.Flags...)
	global := func(name string) bool {
		_, shadowed := commandFlags.Value[any](name)
		return !shadowed
	}
	jsonMode := cmd.Flag[bool]("json") || cmd.Flag[string]("output") == "json"
	noColor, assumeYes := cmd.Flag[bool]("no-color"), cmd.Flag[bool]("yes")
	envOverride := kit.Ternary(global("agent"), cmd.Flag[string]("agent"), "")
	requestTimeout := cmd.Flag[time.Duration]("request-timeout")
	runtimeMode := kit.Ternary(jsonMode, runtimectx.OutputModeJSON, runtimectx.OutputModeText)
	output.Configure(os.Stdout, os.Stderr, jsonMode, noColor, cmd.Command.Synopsis)

	app, err := runtimectx.New(cmd.Ctx, runtimectx.Options{
		EnvOverride:    envOverride,
		OutputMode:     runtimeMode,
		AssumeYes:      assumeYes,
		NoColor:        noColor,
		RequestTimeout: requestTimeout,
	})
	if err != nil {
		return err
	}
	logLevel, logLevelSet := "info", global("log-level") && cmd.Flags.IsSet("log-level")
	if global("log-level") {
		logLevel = cmd.Flag[string]("log-level")
	}
	if cfg := app.Config(); !logLevelSet && cfg != nil && cfg.LogLevel != "" {
		logLevel = cfg.LogLevel
	}
	logger.Setup(os.Stderr, logLevel, cmd.Flag[bool]("log-json"))
	cmd.Ctx = context.WithValue(cmd.Ctx, runtimectx.AppContextKey, app)
	runstate.Set(runstate.State{
		EnvOverride:    envOverride,
		OutputMode:     string(runtimeMode),
		AssumeYes:      assumeYes,
		NoColor:        noColor,
		RequestTimeout: requestTimeout,
	})
	return nil
}

// commandHelp lists only global and own flags: a parent's flags are accepted by
// its subcommands, but they do nothing there.
func commandHelp(path []string, cmd *cli.Command, global cli.Flags) help.Page {
	return help.Page{Program: rootName, Path: path, Command: cmd, Flags: slices.Concat(global, cmd.Flags)}
}

// resolve finds the command args name. Global flags may sit before or between
// the command words (`--config x agents list`), which the library cannot resolve,
// so they are collected into globals; everything after the path stays untouched.
func resolve(commands cli.Commands, global cli.Flags, args []string) invocation {
	takesValue := make(map[string]bool)
	for _, def := range global {
		flag := cmdutil.DescribeFlag(def)
		takesValue["--"+flag.Name] = !flag.Bool
		if flag.Short != "" {
			takesValue["-"+flag.Short] = !flag.Bool
		}
	}
	inv := invocation{flags: global}
	for i := 0; i < len(args); i++ {
		name, _, inline := strings.Cut(args[i], "=")
		if value, isGlobal := takesValue[name]; isGlobal {
			end := min(i+kit.Ternary(value && !inline, 2, 1), len(args))
			inv.globals = append(inv.globals, args[i:end]...)
			i = end - 1
			continue
		}
		next := lookupCommand(commands, args[i])
		if next == nil {
			inv.rest = args[i:]
			break
		}
		inv.command, inv.path, inv.flags = next, append(inv.path, next.Name), slices.Concat(inv.flags, next.Flags)
		commands = next.Commands
	}
	return inv
}

func lookupCommand(commands cli.Commands, word string) *cli.Command {
	var aliased *cli.Command
	for _, def := range commands {
		cmd, ok := def.(*cli.Command)
		if !ok {
			continue
		}
		if cmd.Name == word {
			return cmd
		}
		if aliased == nil && slices.Contains(cmd.Aliases, word) {
			aliased = cmd
		}
	}
	return aliased
}

// instrumentCommandTree prints help for bare command groups and wraps runnable
// commands with debug logging and agent scoping.
func instrumentCommandTree(commands cli.Commands, path []string, global cli.Flags) {
	for _, def := range commands {
		cmd, ok := def.(*cli.Command)
		if !ok {
			continue
		}
		cmdPath := slices.Concat(path, []string{cmd.Name})
		instrumentCommandTree(cmd.Commands, cmdPath, global)

		if cmd.Run == nil {
			cmd.Run = func(*cli.Context) error {
				help.Write(os.Stdout, commandHelp(cmdPath, cmd, global))
				return nil
			}
			continue
		}
		run := cmd.Run
		action := cmp.Or(strings.TrimSpace(cmd.Synopsis), "Running command")
		cmd.Run = func(command *cli.Context) error {
			charmLog.Default().Debug(action, "command", strings.Join(slices.Concat([]string{rootName}, command.CommandPath), " "), "arg_count", len(command.Args))
			return cmdutil.RunScoped(command, run)
		}
	}
}

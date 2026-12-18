package cli

import (
	"cmp"
	"context"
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

func NewRootCommand(args []string) *cli.CLI {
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

	imagesCmd := images.Command()
	imagesCmd.Commands = append(imagesCmd.Commands, vulnerabilities.Command())
	generateCmd := generate.Command()
	cmdutil.SetScope(cmdutil.ScopeGlobal, generateCmd)
	versionText := "arcane-cli version " + config.Version
	if len(config.Revision) >= 7 {
		versionText += " (" + config.Revision[:7] + ")"
	}
	root := &cli.CLI{
		Name:         "arcane-cli",
		Version:      versionText,
		Args:         hoistGlobalFlags(args, flags),
		ErrorWriter:  io.Discard,
		Autocomplete: true,
		Flags:        flags,
		Commands: cli.Commands{
			configClient.Command(), completion.NewCommand(), doctor.Command(), generateCmd, version.Command(), auth.Command(),
			containers.Command(), imagesCmd, volumes.Command(), networks.Command(), projects.Command(), agents.Command(),
			registries.Command(), repos.Command(), templates.Command(), settings.Command(), jobs.Command(), system.Command(),
			updater.Command(), selfupdate.Command(), admin.Command(), gitops.Command(), variables.Command(), variables.SecretsCommand(), activities.Command(),
			webhooks.Command(), podman.Command(),
		},
		HelpFunc: func(name string, commands map[string]*cli.Command) string {
			return "Arcane CLI - The official command line interface for Arcane\n\n" + cli.BasicHelpFunc(name)(name, commands)
		},
		Before: func(cmd *cli.Context) error {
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
		},
		Action: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			help := *cmd.CLI
			help.Args = []string{"--help"}
			_, err := help.Run(cmd.Ctx)
			return err
		},
	}
	instrumentCommandTree(root.Name, root.Commands, nil, flags)
	return root
}

func Execute() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt) //nolint:forbidigo // CLI process context.
	// Restore default handling after the first interrupt so a second one exits.
	context.AfterFunc(ctx, cancel)
	code, err := NewRootCommand(os.Args[1:]).Run(ctx)
	cancel()
	if err != nil {
		output.WriteError(colorprofile.NewWriter(os.Stderr, os.Environ()), err)
		os.Exit(1)
	}
	os.Exit(code)
}

// hoistGlobalFlags moves global flags after the command path, because the library
// resolves commands only from the leading words (`--config x agents list`).
func hoistGlobalFlags(args []string, flags cli.Flags) []string {
	takesValue := make(map[string]bool)
	for _, def := range flags {
		switch flag := def.(type) {
		case cli.Flag[bool]:
			takesValue["--"+flag.Name], takesValue["-"+flag.Short] = false, false
		case cli.Flag[string]:
			takesValue["--"+flag.Name], takesValue["-"+flag.Short] = true, true
		case cli.Flag[time.Duration]:
			takesValue["--"+flag.Name], takesValue["-"+flag.Short] = true, true
		}
	}
	delete(takesValue, "-")
	rest := make([]string, 0, len(args))
	var hoisted []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return slices.Concat(rest, hoisted, args[i:])
		}
		name, _, inline := strings.Cut(args[i], "=")
		value, known := takesValue[name]
		if !known {
			rest = append(rest, args[i])
			continue
		}
		end := min(i+kit.Ternary(value && !inline, 2, 1), len(args))
		hoisted = append(hoisted, args[i:end]...)
		i = end - 1
	}
	return slices.Concat(rest, hoisted)
}

// instrumentCommandTree renders full help, prints help for bare command groups,
// and wraps runnable commands with debug logging and agent scoping.
// A command's Usage holds its argument synopsis and Help its long description.
func instrumentCommandTree(name string, commands cli.Commands, path []string, inherited cli.Flags) {
	for _, def := range commands {
		cmd, ok := def.(*cli.Command)
		if !ok {
			continue
		}
		cmdPath := slices.Concat(path, []string{cmd.Name})
		flags := slices.Concat(inherited, cmd.Flags)
		subcommands := make(map[string]*cli.Command, len(cmd.Commands))
		for _, child := range cmd.Commands {
			if sub, isCommand := child.(*cli.Command); isCommand {
				subcommands[sub.Name] = sub
			}
		}
		instrumentCommandTree(name, cmd.Commands, cmdPath, flags)

		if cmd.Usage != "" {
			cmd.Usage = strings.Join(slices.Concat([]string{name}, cmdPath, []string{cmd.Usage, "[options]"}), " ")
		}
		help := cli.FormatCommandHelp(name, cmdPath, &cli.Command{
			Synopsis: cmp.Or(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(cmd.Help), "\n", "\n  "), "\n  \n", "\n\n"), cmd.Synopsis),
			Usage:    cmd.Usage,
			Aliases:  cmd.Aliases,
		}, cli.NewFlagSet(flags...), subcommands)
		if cmd.Help != "" {
			cmd.Help = help
		}

		if cmd.Run == nil {
			cmd.Run = func(*cli.Context) error {
				_, err := fmt.Fprintln(os.Stdout, help)
				return err
			}
			continue
		}
		run := cmd.Run
		action := cmp.Or(strings.TrimSpace(cmd.Synopsis), "Running command")
		cmd.Run = func(command *cli.Context) error {
			charmLog.Default().Debug(action, "command", strings.Join(slices.Concat([]string{name}, command.CommandPath), " "), "arg_count", len(command.Args))
			return cmdutil.RunScoped(command, run)
		}
	}
}

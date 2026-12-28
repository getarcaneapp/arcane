package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"time"

	"charm.land/fang/v2"
	"charm.land/lipgloss/v2"
	charmLog "charm.land/log/v2"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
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
	"getarcane.dev/cli/v3/pkg/plugin"
	"getarcane.dev/cli/v3/pkg/podman"
	"getarcane.dev/cli/v3/pkg/ports"
	"getarcane.dev/cli/v3/pkg/projects"
	"getarcane.dev/cli/v3/pkg/registries"
	"getarcane.dev/cli/v3/pkg/repos"
	"getarcane.dev/cli/v3/pkg/search"
	"getarcane.dev/cli/v3/pkg/selfupdate"
	"getarcane.dev/cli/v3/pkg/settings"
	"getarcane.dev/cli/v3/pkg/swarm"
	"getarcane.dev/cli/v3/pkg/system"
	"getarcane.dev/cli/v3/pkg/templates"
	"getarcane.dev/cli/v3/pkg/updater"
	"getarcane.dev/cli/v3/pkg/variables"
	"getarcane.dev/cli/v3/pkg/version"
	"getarcane.dev/cli/v3/pkg/volumes"
	"getarcane.dev/cli/v3/pkg/vulnerabilities"
	"getarcane.dev/cli/v3/pkg/webhooks"
)

type (
	rootOptions struct {
		logLevel, configPath, outputMode, envOverride  string
		logJSON, showVersion, assumeYes, noColor, json bool
		requestTimeout                                 time.Duration
	}
)

func NewRootCommand() *cobra.Command {
	opts := &rootOptions{}
	root := &cobra.Command{
		Use:  "arcane-cli",
		Long: "Arcane CLI - The official command line interface for Arcane",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if opts.configPath != "" {
				if err := config.SetConfigPath(opts.configPath); err != nil {
					return err
				}
			}

			jsonMode := opts.json || opts.outputMode == "json"
			runtimeMode := kit.Ternary(jsonMode, runtimectx.OutputModeJSON, runtimectx.OutputModeText)
			output.Configure(cmd.OutOrStdout(), cmd.ErrOrStderr(), jsonMode, opts.noColor, cmd.Short)

			app, err := runtimectx.New(cmd.Context(), runtimectx.Options{
				EnvOverride:    opts.envOverride,
				OutputMode:     runtimeMode,
				AssumeYes:      opts.assumeYes,
				NoColor:        opts.noColor,
				RequestTimeout: opts.requestTimeout,
			})
			if err != nil {
				return err
			}
			if cfg := app.Config(); !cmd.Flags().Changed("log-level") && cfg != nil && cfg.LogLevel != "" {
				opts.logLevel = cfg.LogLevel
			}
			logger.Setup(cmd.ErrOrStderr(), opts.logLevel, opts.logJSON)
			cmd.SetContext(context.WithValue(cmd.Context(), runtimectx.AppContextKey, app))
			runstate.Set(runstate.State{
				EnvOverride:    opts.envOverride,
				OutputMode:     string(runtimeMode),
				AssumeYes:      opts.assumeYes,
				NoColor:        opts.noColor,
				RequestTimeout: opts.requestTimeout,
			})
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !opts.showVersion {
				return cmd.Help()
			}
			_, _ = fmt.Fprintf(output.Stdout(), "Arcane CLI version: %s\n", config.Version)
			_, _ = fmt.Fprintf(output.Stdout(), "Git revision: %s\n", config.Revision)
			_, _ = fmt.Fprintf(output.Stdout(), "Go version: %s\n", runtime.Version())
			_, _ = fmt.Fprintf(output.Stdout(), "OS/Arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
			return nil
		},
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}

	flags := root.PersistentFlags()
	cmdutil.EnumVarP(root, flags, &opts.logLevel, "log-level", "", "info", "Log level", "debug", "info", "warn", "error", "fatal")
	flags.StringVarP(&opts.configPath, "config", "c", "", "Path to config file (default ~/.config/arcanecli.yml)")
	cmdutil.EnumVarP(root, flags, &opts.outputMode, "output", "", "text", "Output mode", "text", "json")
	flags.StringVar(&opts.envOverride, "agent", "", "Limit this invocation to one agent, by name or ID (default: all agents)")
	flags.BoolVarP(&opts.assumeYes, "yes", "y", false, "Answer yes to every prompt")
	flags.BoolVar(&opts.noColor, "no-color", false, "Disable colored output")
	flags.DurationVar(&opts.requestTimeout, "request-timeout", 0, "Timeout for each HTTP request (e.g. 30s, 2m)")
	flags.BoolVar(&opts.json, "json", false, "Alias for --output json")
	flags.BoolVar(&opts.logJSON, "log-json", false, "Log in JSON format")
	root.Flags().BoolVarP(&opts.showVersion, "version", "v", false, "Print version information")

	imagesCmd := images.Command()
	imagesCmd.AddCommand(vulnerabilities.Command())
	generateCmd := generate.Command()
	cmdutil.SetScope(cmdutil.ScopeGlobal, generateCmd)
	root.AddCommand(
		swarm.Command(),
		configClient.Command(), completion.NewCommand(root), doctor.Command(), generateCmd, version.Command(), auth.Command(),
		containers.Command(), imagesCmd, volumes.Command(), networks.Command(), projects.Command(), agents.Command(),
		registries.Command(), repos.Command(), templates.Command(), settings.Command(), jobs.Command(), system.Command(),
		updater.Command(), selfupdate.Command(), admin.Command(), gitops.Command(), variables.Command(), variables.SecretsCommand(), activities.Command(),
		webhooks.Command(), podman.Command(), plugin.Command(),
		search.Command(),
		ports.Command(),
	)
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return fmt.Errorf("%w\n\nRun `%s --help` to see the available flags", err, cmd.CommandPath())
	})
	instrumentCommandTree(root)
	return root
}

func Execute() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt) //nolint:forbidigo // CLI process context.
	// Restore default handling after the first interrupt so a second one exits.
	context.AfterFunc(ctx, cancel)
	if err := fang.Execute(
		ctx,
		NewRootCommand(),
		fang.WithColorSchemeFunc(func(c lipgloss.LightDarkFunc) fang.ColorScheme {
			defaults := fang.DefaultColorScheme(c)
			base := c(lipgloss.Color("#1f2937"), lipgloss.Color("#e5e7eb"))
			title := c(lipgloss.Color("#6d28d9"), lipgloss.Color("#a78bfa"))
			return fang.ColorScheme{
				Base:           base,
				Title:          title,
				Description:    base,
				Codeblock:      c(lipgloss.Color("#f5f3ff"), lipgloss.Color("#241b35")),
				Program:        title,
				Command:        c(lipgloss.Color("#7c3aed"), lipgloss.Color("#c4b5fd")),
				DimmedArgument: c(lipgloss.Color("#64748b"), lipgloss.Color("#94a3b8")),
				Comment:        c(lipgloss.Color("#64748b"), lipgloss.Color("#cbd5e1")),
				Flag:           title,
				FlagDefault:    c(lipgloss.Color("#64748b"), lipgloss.Color("#cbd5e1")),
				Argument:       base,
				Help:           base,
				Dash:           base,
				QuotedString:   defaults.QuotedString,
				ErrorHeader:    defaults.ErrorHeader,
				ErrorDetails:   defaults.ErrorDetails,
			}
		}),
		fang.WithErrorHandler(func(w io.Writer, _ fang.Styles, err error) {
			if exitErr, ok := errors.AsType[*cmdutil.ExitError](err); ok && exitErr.Err == nil {
				return
			}
			if statusErr, ok := errors.AsType[*client.StatusError](err); ok && strings.Contains(statusErr.Error(), "Unauthorized") {
				err = fmt.Errorf("%w\n\nSign in with `arcane-cli auth login`, or set a key with `arcane-cli config set api-key <key>`", err)
			}
			if errors.Is(err, context.Canceled) {
				err = errors.New("cancelled")
			}
			output.WriteError(w, err)
		}),
		fang.WithVersion(config.Version),
		fang.WithCommit(config.Revision),
	); err != nil {
		cancel()
		if exitErr, ok := errors.AsType[*cmdutil.ExitError](err); ok {
			os.Exit(exitErr.Code)
		}
		os.Exit(1)
	}
	cancel()
}

func instrumentCommandTree(cmd *cobra.Command) {
	for _, child := range cmd.Commands() {
		instrumentCommandTree(child)
	}

	if cmd.RunE == nil && cmd.Run == nil {
		cmd.Run = func(*cobra.Command, []string) {}
		cmd.Args = func(group *cobra.Command, args []string) error {
			if len(args) == 0 {
				return pflag.ErrHelp
			}
			group.SuggestionsMinimumDistance = 2
			message := fmt.Sprintf("unknown command %q for %q", args[0], group.CommandPath())
			if suggestions := group.SuggestionsFor(args[0]); len(suggestions) > 0 {
				message += "\n\nDid you mean this?\n\t" + strings.Join(suggestions, "\n\t")
			}
			return errors.New(message)
		}
		return
	}

	if cmd.Annotations == nil {
		cmd.Annotations = make(map[string]string)
	}
	if cmd.Annotations["arcane:logging-wrapped"] == "true" {
		return
	}
	cmd.Annotations["arcane:logging-wrapped"] = "true"

	preRun := cmd.PreRunE
	cmd.PreRunE = func(command *cobra.Command, args []string) error {
		if err := cmp.Or(command.ValidateRequiredFlags(), command.ValidateFlagGroups()); err != nil {
			return flagError(command, err)
		}
		if preRun == nil {
			return nil
		}
		return preRun(command, args)
	}
	if cmd.Args != nil {
		validateArgs := cmd.Args
		cmd.Args = func(command *cobra.Command, args []string) error {
			if err := validateArgs(command, args); err != nil {
				return argumentError(command, args, err)
			}
			return nil
		}
	}

	action := cmp.Or(strings.TrimSpace(cmd.Short), "Running command")

	if cmd.RunE != nil {
		originalRunE := cmd.RunE
		cmd.RunE = func(command *cobra.Command, args []string) error {
			charmLog.Default().Debug(action, "command", command.CommandPath(), "arg_count", len(args))
			if !command.HasParent() {
				return originalRunE(command, args)
			}
			return cmdutil.RunScoped(command, args, originalRunE)
		}
	}

	if cmd.Run != nil {
		originalRun := cmd.Run
		cmd.Run = func(command *cobra.Command, args []string) {
			charmLog.Default().Debug(action, "command", command.CommandPath(), "arg_count", len(args))
			originalRun(command, args)
		}
	}
}

func flagError(cmd *cobra.Command, err error) error {
	message := err.Error()
	list := message[strings.LastIndexAny(message, "[(")+1:]
	list, _, _ = strings.Cut(list, "]")
	var names []string
	for name := range strings.FieldsSeq(strings.NewReplacer(`s) "`, "", `", "`, " ", `" not set`, "").Replace(list)) {
		names = append(names, "--"+name)
	}
	switch {
	case strings.HasPrefix(message, "required flag"), strings.Contains(message, "must all be set"):
		message = "missing " + strings.Join(names, ", ")
	case strings.HasPrefix(message, "at least one of the flags"):
		message = "pass at least one of " + strings.Join(names, ", ")
		if len(names) > 5 {
			message = "pass at least one option, such as " + strings.Join(names[:2], " or ")
		}
		if cmd.Name() == "update" {
			message = "nothing to change; " + message
		}
	case strings.Contains(message, "none of the others can be"):
		message = "flags " + strings.Join(names, " and ") + " cannot be used together"
	}
	return fmt.Errorf("%s\n\nUsage: %s\nRun `%s --help` to see the available flags", message, cmd.UseLine(), cmd.CommandPath())
}

func argumentError(cmd *cobra.Command, args []string, err error) error {
	names := strings.Fields(cmd.Use)[1:]
	required := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !strings.HasPrefix(name, "<") })
	unknownCommand := strings.HasPrefix(err.Error(), "unknown command ")
	switch {
	case !unknownCommand && !strings.Contains(err.Error(), "arg(s)"):
	case len(args) < len(required):
		err = fmt.Errorf("missing %s", strings.Join(required[len(args):], " "))
	case unknownCommand && cmd.HasSubCommands():
	case len(args) > len(names):
		err = fmt.Errorf("unexpected argument %q", args[len(names)])
	}
	return fmt.Errorf("%w\n\nUsage: %s", err, cmd.UseLine())
}

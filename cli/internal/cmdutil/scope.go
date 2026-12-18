package cmdutil

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/prompt"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	mergedScopeKey struct{}

	mergedScope struct {
		names    map[string]string
		failures []types.EnvironmentFailure
		mutation bool
	}

	MergedOptions struct {
		Mutation bool
	}

	// CommandScope is the agent scope a command runs in. Commands set it from
	// their Before hook, so the deepest command in the invoked chain wins.
	CommandScope struct {
		Name string
		// Flag names a bool flag that must be set for the command to run across agents.
		Flag string
		// MergedActionFlag names a bool flag that turns the command into a merged mutation.
		MergedActionFlag string
	}

	environmentResult struct {
		EnvironmentID   string         `json:"agentId"`
		EnvironmentName string         `json:"agentName"`
		Error           string         `json:"error,omitempty"`
		Result          jsontext.Value `json:"result,omitempty"`
	}
)

const (
	ScopeRead         = "read"
	ScopeMerged       = "merged"
	ScopeMergedAction = "merged-action"
	ScopeAll          = "all"
	ScopeDestination  = "destination"
	ScopeResource     = "resource"
	ScopeGlobal       = "global"
)

func SetResource[D, S any](ref ResourceRef[D, S], commands ...*cli.Command) {
	SetScope(ScopeResource, commands...)
	for _, cmd := range commands {
		run := cmd.Run
		cmd.Run = func(command *cli.Context) error {
			app, _ := runtime.From(command.Ctx)
			if !app.AllEnvironments() {
				return run(command)
			}
			defer app.SelectEnvironment("")
			c, err := ClientFromCommand(command)
			if err != nil {
				return err
			}
			resolved, _, resolveErr := ref.Resolve(command.Ctx, c, command.Args[0], false)
			if resolveErr != nil {
				return resolveErr
			}
			if ref.IdentifierOf != nil {
				command.Args = slices.Concat([]string{ref.IdentifierOf(*resolved)}, command.Args[1:])
			}
			return run(command)
		}
	}
}

// SetScope records scope from each command's Before hook, keeping any existing hook.
func SetScope(scope string, commands ...*cli.Command) {
	for _, cmd := range commands {
		before := cmd.Before
		cmd.Before = func(command *cli.Context) error {
			command.SetState(CommandScope{Name: scope, Flag: "", MergedActionFlag: ""})
			if before == nil {
				return nil
			}
			return before(command)
		}
	}
}

func Scope(cmd *cli.Context) CommandScope {
	scope, _ := cmd.State[CommandScope]()
	return scope
}

func RunScoped(cmd *cli.Context, run cli.ActionFunc) error {
	scope := Scope(cmd)
	if scope.Name == "" {
		return fmt.Errorf("%s has no agent scope", strings.Join(append([]string{cmd.CLI.Name}, cmd.CommandPath...), " "))
	}
	app, ok := runtime.From(cmd.Ctx)
	if !ok || !app.AllEnvironments() {
		return run(cmd)
	}
	if scope.Flag != "" && !cmd.Flag[bool](scope.Flag) {
		return run(cmd)
	}
	if scope.Name == ScopeGlobal {
		return run(cmd)
	}
	if scope.Name == ScopeResource {
		return run(cmd)
	}
	if mutation := scope.Name == ScopeMergedAction || cmd.Flag[bool](scope.MergedActionFlag); scope.Name == ScopeMerged || mutation {
		return RunMerged(cmd, run, MergedOptions{Mutation: mutation})
	}
	if scope.Name != ScopeDestination {
		return RunEnvironments(cmd, run, scope.Name == ScopeAll)
	}
	environments, err := app.Environments(cmd.Ctx)
	if err != nil {
		return err
	}
	if len(environments) == 0 {
		return errors.New("no enabled agents available")
	}
	if JSONOutputEnabled(cmd) || !prompt.IsInteractive() {
		return errors.New("an agent destination is required; pass --agent <id>")
	}
	options := make([]string, len(environments))
	for i, env := range environments {
		options[i] = fmt.Sprintf("%s (%s)", cmp.Or(env.Name, env.ID), env.ID)
	}
	choice, selectErr := prompt.Select("agent", options)
	if selectErr != nil {
		return selectErr
	}
	app.SelectEnvironment(environments[choice].ID)
	defer app.SelectEnvironment("")
	return run(cmd)
}

func RunMerged(cmd *cli.Context, run cli.ActionFunc, opts MergedOptions) error {
	app, _ := runtime.From(cmd.Ctx)
	environments, discoveryErr := app.Environments(cmd.Ctx)
	if discoveryErr != nil {
		return discoveryErr
	}
	if len(environments) == 0 {
		return RunEnvironments(cmd, run, opts.Mutation)
	}
	if opts.Mutation {
		confirmed, confirmErr := ConfirmOrCancel(cmd, ConfirmOptions{
			Label: fmt.Sprintf("%s in all %d agents?", cmd.Command.Synopsis, len(environments)),
			Force: cmd.Flag[bool]("force"),
		})
		if confirmErr != nil || !confirmed {
			return confirmErr
		}
		app.AllConfirmed = true
		defer func() {
			app.AllConfirmed = false
		}()
	}
	limit := kit.Ternary(opts.Mutation, len(environments), 64)
	// The limit is at least 2, so only more environments need it.
	if !opts.Mutation && len(environments) > 2 {
		c, clientErr := ClientFromCommand(cmd)
		if clientErr != nil {
			return clientErr
		}
		publicSettings, settingsErr := c.DoJSON[types.SettingsSnapshot](cmd.Ctx, http.MethodGet, clitypes.SettingsPublic("0"), nil)
		if settingsErr != nil {
			return fmt.Errorf("failed to read the agent limit: %w", settingsErr)
		}
		for _, setting := range publicSettings.Settings {
			if parsed, parseErr := strconv.Atoi(setting.Value); setting.Key == "allEnvironmentsLimit" && parseErr == nil && parsed > 0 {
				limit = parsed
			}
		}
	}
	merged := &mergedScope{
		names:    make(map[string]string, len(environments)),
		mutation: opts.Mutation,
	}
	ids := make([]string, 0, min(limit, len(environments)))
	for i, env := range environments {
		merged.names[env.ID] = cmp.Or(env.Name, env.ID)
		if i < limit {
			ids = append(ids, env.ID)
			continue
		}
		merged.failures = append(merged.failures, types.EnvironmentFailure{
			Environment: types.EnvironmentRef{ID: env.ID, Name: merged.names[env.ID]},
			Message:     fmt.Sprintf("not included: more than %d agents are shown at once", limit),
		})
	}
	commandContext := cmd.Ctx
	cmd.Ctx = context.WithValue(commandContext, mergedScopeKey{}, merged)
	defer func() { cmd.Ctx = commandContext }()
	app.SelectEnvironment(strings.Join(ids, ","))
	defer app.SelectEnvironment("")
	runErr := run(cmd)
	failures := make([]error, len(merged.failures))
	for i, failure := range merged.failures {
		failures[i] = fmt.Errorf("%s (%s): %s", cmp.Or(merged.names[failure.Environment.ID], failure.Environment.Name), failure.Environment.ID, failure.Message)
		if !JSONOutputEnabled(cmd) {
			_, _ = fmt.Fprintln(output.Stderr(), failures[i])
		}
	}
	return errors.Join(runErr, errors.Join(failures...))
}

func RunEnvironments(cmd *cli.Context, run cli.ActionFunc, mutation bool) error {
	app, _ := runtime.From(cmd.Ctx)
	if !app.AllEnvironments() {
		return run(cmd)
	}
	environments, discoveryErr := app.Environments(cmd.Ctx)
	if discoveryErr != nil {
		return discoveryErr
	}
	if mutation && len(environments) == 0 {
		return errors.New("no enabled agents available")
	}
	if mutation && !cmd.Flag[bool]("force") {
		confirmed, confirmErr := ConfirmOrCancel(cmd, ConfirmOptions{Label: fmt.Sprintf("%s in all %d agents?", cmd.Command.Synopsis, len(environments))})
		if confirmErr != nil {
			return confirmErr
		}
		if !confirmed {
			return nil
		}
	}
	if mutation {
		app.AllConfirmed = true
		defer func() { app.AllConfirmed = false }()
	}
	jsonMode := JSONOutputEnabled(cmd)
	combined := &tableOutput{}
	commandContext := cmd.Ctx
	if !jsonMode {
		cmd.Ctx = context.WithValue(commandContext, tableContextKey{}, combined)
		defer func() { cmd.Ctx = commandContext }()
	}
	stdout, stderr := output.Stdout(), output.Stderr()
	defer output.Configure(stdout, stderr, jsonMode, app.NoColor, cmd.Command.Synopsis)
	defer app.SelectEnvironment("")
	result := struct {
		Environments []environmentResult `json:"agents"`
		Success      bool                `json:"success"`
	}{Success: true, Environments: make([]environmentResult, len(environments))}
	var failures []error
	var details []struct{ environment, body string }
	for i, env := range environments {
		entry := &result.Environments[i]
		entry.EnvironmentID, entry.EnvironmentName = env.ID, cmp.Or(env.Name, env.ID)
		if err := cmd.Ctx.Err(); err != nil {
			entry.Error = "not started: " + err.Error()
			failures = append(failures, fmt.Errorf("%s (%s): %w", entry.EnvironmentName, env.ID, err))
			continue
		}
		app.SelectEnvironment(env.ID)
		var buffer bytes.Buffer
		combined.environment = entry.EnvironmentName
		output.Configure(&buffer, stderr, jsonMode, app.NoColor, cmd.Command.Synopsis)
		runErr := run(cmd)
		if !jsonMode && buffer.Len() > 0 {
			details = append(details, struct{ environment, body string }{fmt.Sprintf("%s (%s)", entry.EnvironmentName, env.ID), buffer.String()})
		}
		if jsonMode {
			entry.Result = bytes.Clone(bytes.TrimSpace(buffer.Bytes()))
			if !entry.Result.IsValid() {
				runErr = cmp.Or(runErr, errors.New("command did not produce a valid JSON result"))
			}
		}
		if runErr != nil {
			entry.Result = nil
			entry.Error = runErr.Error()
			failures = append(failures, fmt.Errorf("%s (%s): %w", entry.EnvironmentName, env.ID, runErr))
			if !jsonMode {
				_, _ = fmt.Fprintf(stderr, "%s (%s): %v\n", entry.EnvironmentName, env.ID, runErr)
			}
		}
	}
	result.Success = len(failures) == 0
	output.Configure(stdout, stderr, jsonMode, app.NoColor, cmd.Command.Synopsis)
	cmd.Ctx = commandContext
	if jsonMode {
		if err := PrintJSON(result); err != nil {
			failures = append(failures, err)
		}
		return errors.Join(failures...)
	}
	if combined.headers != nil {
		if err := PrintTable(cmd, combined.headers, combined.rows, combined.summary); err != nil {
			failures = append(failures, err)
		}
	}
	for _, detail := range details {
		output.Header("%s", detail.environment)
		if _, err := fmt.Fprint(stdout, detail.body); err != nil {
			failures = append(failures, err)
		}
	}
	if len(environments) == 0 {
		output.Info("No enabled agents")
	}
	return errors.Join(failures...)
}

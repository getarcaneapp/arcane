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

	"github.com/spf13/cobra"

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

func SetResource[D, S any](ref ResourceRef[D, S], commands ...*cobra.Command) {
	SetScope(ScopeResource, commands...)
	for _, cmd := range commands {
		if cmd.Annotations["arcane:resource-wrapped"] == "true" {
			continue
		}
		cmd.Annotations["arcane:resource-wrapped"] = "true"
		run := cmd.RunE
		cmd.RunE = func(command *cobra.Command, args []string) error {
			app, _ := runtime.From(command.Context())
			if !app.AllEnvironments() {
				return run(command, args)
			}
			defer app.SelectEnvironment("")
			c, err := ClientFromCommand(command)
			if err != nil {
				return err
			}
			resolved, _, resolveErr := ref.Resolve(command.Context(), c, args[0], false)
			if resolveErr != nil {
				return resolveErr
			}
			resolvedArgs := slices.Clone(args)
			if ref.IdentifierOf != nil {
				resolvedArgs[0] = ref.IdentifierOf(*resolved)
			}
			return run(command, resolvedArgs)
		}
	}
}

func SetScope(scope string, commands ...*cobra.Command) {
	for _, cmd := range commands {
		if cmd.Annotations == nil {
			cmd.Annotations = make(map[string]string)
		}
		cmd.Annotations["arcane:scope"] = scope
	}
}

func Scope(cmd *cobra.Command) string {
	for current := cmd; current != nil; current = current.Parent() {
		if scope := current.Annotations["arcane:scope"]; scope != "" {
			return scope
		}
	}
	return ""
}

func RunScoped(cmd *cobra.Command, args []string, run func(*cobra.Command, []string) error) error {
	scope := Scope(cmd)
	if scope == "" {
		return fmt.Errorf("%s has no agent scope", cmd.CommandPath())
	}
	app, ok := runtime.From(cmd.Context())
	if !ok || !app.AllEnvironments() {
		return run(cmd, args)
	}
	if flag := cmd.Annotations["arcane:scope-flag"]; flag != "" {
		enabled, _ := cmd.Flags().GetBool(flag)
		if !enabled {
			return run(cmd, args)
		}
	}
	if scope == ScopeGlobal {
		return run(cmd, args)
	}
	if scope == ScopeResource {
		return run(cmd, args)
	}
	actionFlag, _ := cmd.Flags().GetBool(cmd.Annotations["arcane:merged-action-flag"])
	if mutation := scope == ScopeMergedAction || actionFlag; scope == ScopeMerged || mutation {
		return RunMerged(cmd, args, run, MergedOptions{Mutation: mutation})
	}
	if scope != ScopeDestination {
		return RunEnvironments(cmd, args, run, scope == ScopeAll)
	}
	environments, err := app.Environments(cmd.Context())
	if err != nil {
		return err
	}
	if len(environments) == 0 {
		return errors.New("no enabled agents available")
	}
	if len(environments) == 1 {
		app.SelectEnvironment(environments[0].ID)
		defer app.SelectEnvironment("")
		return run(cmd, args)
	}
	options := make([]string, len(environments))
	for i, env := range environments {
		options[i] = fmt.Sprintf("%s (%s)", cmp.Or(env.Name, env.ID), env.ID)
	}
	if JSONOutputEnabled(cmd) || !prompt.IsInteractive() {
		return fmt.Errorf("this command works on one agent; pass --agent with one of these:\n%s", strings.Join(options, "\n"))
	}
	choice, selectErr := prompt.Select("agent", options)
	if selectErr != nil {
		return selectErr
	}
	app.SelectEnvironment(environments[choice].ID)
	defer app.SelectEnvironment("")
	return run(cmd, args)
}

func RunMerged(cmd *cobra.Command, args []string, run func(*cobra.Command, []string) error, opts MergedOptions) error {
	app, _ := runtime.From(cmd.Context())
	environments, discoveryErr := app.Environments(cmd.Context())
	if discoveryErr != nil {
		return discoveryErr
	}
	if len(environments) == 0 {
		return RunEnvironments(cmd, args, run, opts.Mutation)
	}
	if opts.Mutation {
		force, _ := cmd.Flags().GetBool("force")
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		confirmed, confirmErr := ConfirmOrCancel(cmd, ConfirmOptions{
			Label: agentsPrompt(cmd, environments),
			Force: force || dryRun,
		})
		if confirmErr != nil || !confirmed {
			return confirmErr
		}
		app.AllConfirmed = true
		defer func() {
			app.AllConfirmed = false
		}()
	}
	limit := len(environments)
	if !opts.Mutation {
		var limitErr error
		if limit, limitErr = AgentLimit(cmd, len(environments)); limitErr != nil {
			return limitErr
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
	commandContext := cmd.Context()
	cmd.SetContext(context.WithValue(commandContext, mergedScopeKey{}, merged))
	defer cmd.SetContext(commandContext)
	app.SelectEnvironment(strings.Join(ids, ","))
	defer app.SelectEnvironment("")
	runErr := run(cmd, args)
	failures := make([]error, len(merged.failures))
	for i, failure := range merged.failures {
		failures[i] = fmt.Errorf("%s (%s): %s", cmp.Or(merged.names[failure.Environment.ID], failure.Environment.Name), failure.Environment.ID, failure.Message)
	}
	return errors.Join(runErr, errors.Join(failures...))
}

func agentsPrompt(cmd *cobra.Command, environments []types.Environment) string {
	action := cmp.Or(cmd.Annotations["arcane:prompt"], cmd.Short)
	if len(environments) == 1 {
		return fmt.Sprintf("%s on %s?", action, cmp.Or(environments[0].Name, environments[0].ID))
	}
	return fmt.Sprintf("%s on all %d agents?", action, len(environments))
}

func AgentLimit(cmd *cobra.Command, wanted int) (int, error) {
	if wanted <= 2 {
		return 2, nil
	}
	c, err := ClientFromCommand(cmd)
	if err != nil {
		return 0, err
	}
	publicSettings, err := c.DoJSON[types.SettingsSnapshot](cmd.Context(), http.MethodGet, clitypes.SettingsPublic("0"), nil)
	if err != nil {
		return 0, fmt.Errorf("failed to read the agent limit: %w", err)
	}
	for _, setting := range publicSettings.Settings {
		if parsed, parseErr := strconv.Atoi(setting.Value); setting.Key == "allEnvironmentsLimit" && parseErr == nil && parsed > 0 {
			return parsed, nil
		}
	}
	return 64, nil
}

func RunEnvironments(cmd *cobra.Command, args []string, run func(*cobra.Command, []string) error, mutation bool) error {
	app, _ := runtime.From(cmd.Context())
	if !app.AllEnvironments() {
		return run(cmd, args)
	}
	environments, discoveryErr := app.Environments(cmd.Context())
	if discoveryErr != nil {
		return discoveryErr
	}
	if mutation && len(environments) == 0 {
		return errors.New("no enabled agents available")
	}
	skip, _ := cmd.Flags().GetBool("force")
	if mutation && !skip {
		confirmed, confirmErr := ConfirmOrCancel(cmd, ConfirmOptions{Label: agentsPrompt(cmd, environments)})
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
	commandContext := cmd.Context()
	if !jsonMode {
		cmd.SetContext(context.WithValue(commandContext, tableContextKey{}, combined))
		defer cmd.SetContext(commandContext)
	}
	stdout, stderr := output.Stdout(), output.Stderr()
	defer output.Configure(stdout, stderr, jsonMode, app.NoColor, cmd.Short)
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
		if err := cmd.Context().Err(); err != nil {
			entry.Error = "not started: " + err.Error()
			failures = append(failures, fmt.Errorf("%s (%s): %w", entry.EnvironmentName, env.ID, err))
			continue
		}
		app.SelectEnvironment(env.ID)
		var buffer bytes.Buffer
		combined.environment = entry.EnvironmentName
		output.Configure(&buffer, stderr, jsonMode, app.NoColor, cmd.Short)
		runErr := run(cmd, args)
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
		}
	}
	result.Success = len(failures) == 0
	output.Configure(stdout, stderr, jsonMode, app.NoColor, cmd.Short)
	cmd.SetContext(commandContext)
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

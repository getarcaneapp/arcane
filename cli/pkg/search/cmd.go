package search

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var resourceTypes = []string{
	"container", "project", "image", "image-build", "volume", "network", "backup", "gitops-sync", "webhook",
	"swarm-service", "swarm-stack", "swarm-node", "swarm-config", "swarm-secret",
	"podman-pod", "podman-quadlet", "podman-secret",
	"template", "registry", "git-repository", "variable", "agent", "s3-destination", "user", "group", "role", "api-key",
}

func Command() *cobra.Command {
	var opts struct {
		types []string
		limit int
	}
	cmd := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:          "search <text>",
		Short:        "Search containers, projects, images and every other resource",
		Long:         "Search every resource you may see, on every enabled agent. Use --agent to search one agent only.\n\nResource types: " + strings.Join(resourceTypes, ", "),
		Example:      "  arcane-cli search nginx\n  arcane-cli search web --type container,project",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, name := range opts.types {
				if !slices.Contains(resourceTypes, name) {
					return fmt.Errorf("unknown resource type %q; use one of %s", name, strings.Join(resourceTypes, ", "))
				}
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			names := map[string]string{}
			agents := []string{c.EnvID()}
			if app, ok := runtime.From(cmd.Context()); ok && app.AllEnvironments() {
				environments, environmentsErr := app.Environments(cmd.Context())
				if environmentsErr != nil {
					return environmentsErr
				}
				agents = make([]string, len(environments))
				for i, env := range environments {
					agents[i], names[env.ID] = env.ID, env.Name
				}
			}
			query := url.Values{
				"query":        {args[0]},
				"environments": {strings.Join(agents, ",")},
				"types":        {strings.Join(opts.types, ",")},
				"limit":        {strconv.Itoa(opts.limit)},
			}
			result, err := c.GetJSON[[]types.ResourceSearchResult](cmd.Context(), clitypes.Search()+"?"+query.Encode())
			if err != nil {
				return fmt.Errorf("failed to search: %w", err)
			}
			failures := make([]error, len(result.FailedEnvironments))
			for i, failure := range result.FailedEnvironments {
				failures[i] = fmt.Errorf("%s (%s): %s", cmp.Or(names[failure.Environment.ID], failure.Environment.Name), failure.Environment.ID, failure.Message)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return errors.Join(append(failures, cmdutil.PrintJSON(result))...)
			}
			rows := make([][]string, len(result.Data))
			for i, item := range result.Data {
				rows[i] = []string{item.Type, item.Name, item.Detail, cmp.Or(names[item.EnvironmentID], item.EnvironmentID), item.ID}
			}
			printErr := cmdutil.PrintTable(cmd, []string{"TYPE", "NAME", "DETAIL", "AGENT", "ID"}, rows, cmdutil.TableSummary{Resource: "resources"})
			return errors.Join(append(failures, printErr)...)
		},
	}
	cmd.Flags().StringSliceVar(&opts.types, "type", nil, "Only these resource types, such as container,project")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 8, "Number of results for each type, up to 50")
	_ = cmd.RegisterFlagCompletionFunc("type", cobra.FixedCompletions(resourceTypes, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

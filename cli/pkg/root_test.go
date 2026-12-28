package cli

import (
	"slices"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
)

func TestEveryRunnableCommandHasScope(t *testing.T) {
	scopes := []string{
		cmdutil.ScopeRead,
		cmdutil.ScopeMerged,
		cmdutil.ScopeMergedAction,
		cmdutil.ScopeAll,
		cmdutil.ScopeDestination,
		cmdutil.ScopeResource,
		cmdutil.ScopeGlobal,
	}
	var missing []string
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, child := range cmd.Commands() {
			if child.RunE != nil && !slices.Contains(scopes, cmdutil.Scope(child)) {
				missing = append(missing, child.CommandPath())
			}
			walk(child)
		}
	}
	walk(NewRootCommand())
	require.Empty(t, missing)
}

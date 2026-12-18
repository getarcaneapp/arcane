package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/ofkm/cli"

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
	var walk func(cli.Commands, []*cli.Command)
	walk = func(commands cli.Commands, chain []*cli.Command) {
		for _, def := range commands {
			child, ok := def.(*cli.Command)
			require.True(t, ok)
			path := slices.Concat(chain, []*cli.Command{child})
			// Scopes are recorded by Before hooks along the invoked chain; argument checks may fail here.
			ctx := &cli.Context{Ctx: t.Context(), Flags: cli.NewFlagSet()}
			for _, cmd := range path {
				if cmd.Before != nil {
					_ = cmd.Before(ctx)
				}
			}
			if len(child.Commands) == 0 && !slices.Contains(scopes, cmdutil.Scope(ctx).Name) {
				names := make([]string, len(path))
				for i, cmd := range path {
					names[i] = cmd.Name
				}
				missing = append(missing, strings.Join(names, " "))
			}
			walk(child.Commands, path)
		}
	}
	walk(Commands(), nil)
	require.Empty(t, missing)
}

func TestResolveKeepsCommandFlagValues(t *testing.T) {
	global := cli.Flags{cli.Flag[bool]{Name: "json"}, cli.Flag[string]{Name: "config", Short: "c"}}
	inv := resolve(Commands(), global, []string{"-c", "x", "auth", "--json", "password", "--new", "--json", "--current", "old"})
	require.Equal(t, []string{"auth", "password"}, inv.path)
	require.Equal(t, []string{"-c", "x", "--json"}, inv.globals)
	require.Equal(t, []string{"--new", "--json", "--current", "old"}, inv.rest)
}

package gitops

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	historyOptions struct {
		limit int
	}

	resolveOptions struct {
		strategy string
		force    bool
	}
)

func newPreviewCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "preview",
		Synopsis: "Preview the files the next push to Git would change",
		Usage:    "<sync-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run:      runPreview,
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newHistoryCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "history",
		Synopsis: "List Git revisions that changed the pushed project files",
		Usage:    "<sync-id|name>",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of revisions to show (max 200)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			return (&historyOptions{limit: cmd.Flag[int]("limit")}).run(cmd)
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newResolveCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "resolve",
		Synopsis: "Resolve a push conflict that needs attention",
		Usage:    "<sync-id|name>",
		Help: "Resolve a conflict on a gitops sync that pushes to Git.\n\n" +
			"use_arcane keeps the Arcane copies of the conflicting files and pushes them to Git.\n" +
			"use_repository replaces the conflicting project files with the repository copies (bidirectional syncs only).\n" +
			"On a bidirectional sync, files changed on only one side merge normally with either strategy.",
		Flags: cli.Flags{
			cmdutil.Enum(cli.Flag[string]{Name: "strategy", Default: types.GitOpsBackupConflictUseArcane, Usage: "Which copy of the conflicting files wins"},
				types.GitOpsBackupConflictUseArcane, types.GitOpsBackupConflictUseRepository,
			),
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Resolve without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			return (&resolveOptions{strategy: cmd.Flag[string]("strategy"), force: cmd.Flag[bool]("force")}).run(cmd)
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func runPreview(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
	if err != nil {
		return err
	}

	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsBackupPreview]{
		Method:         http.MethodGet,
		Path:           clitypes.GitOpsSyncBackupPreview(c.EnvID(), resolved.ID),
		FailureMessage: "failed to preview gitops push",
		Render: func(data types.GitOpsBackupPreview) error {
			output.Header("GitOps Push Preview")
			output.KeyValue("State", data.State)
			output.KeyValue("Remote Commit", cmp.Or(data.RemoteCommit, "-"))
			rows := make([][]string, 0, len(data.Changes)+len(data.Conflicts))
			for _, change := range data.Changes {
				rows = append(rows, []string{change.Path, change.Change, "false"})
			}
			for _, conflict := range data.Conflicts {
				rows = append(rows, []string{conflict.Path, conflict.Change, "true"})
			}
			return output.Table([]string{"PATH", "CHANGE", "CONFLICT"}, rows)
		},
	})
}

func (o *historyOptions) run(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
	if err != nil {
		return err
	}

	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsBackupHistoryResponse]{
		Method:         http.MethodGet,
		Path:           cmdutil.AppendQuery(clitypes.GitOpsSyncBackupHistory(c.EnvID(), resolved.ID), url.Values{"limit": []string{strconv.Itoa(o.limit)}}),
		FailureMessage: "failed to list gitops push history",
		Render: func(data types.GitOpsBackupHistoryResponse) error {
			rows := make([][]string, len(data.Entries))
			for i, entry := range data.Entries {
				rows[i] = []string{
					entry.Commit[:min(len(entry.Commit), 12)],
					entry.Date.Format("2006-01-02 15:04:05"),
					entry.Author,
					entry.Message,
					strconv.Itoa(len(entry.Files)),
				}
			}
			return output.Table([]string{"COMMIT", "DATE", "AUTHOR", "MESSAGE", "FILES"}, rows)
		},
	})
}

func (o *resolveOptions) run(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
	if err != nil {
		return err
	}

	confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
		Label: fmt.Sprintf(
			kit.Ternary(
				o.strategy == types.GitOpsBackupConflictUseRepository,
				"Replace the conflicting project files with the repository copies for gitops sync %s?",
				"Overwrite the conflicting files in Git with the Arcane copies for gitops sync %s?",
			),
			cmp.Or(resolved.Name, resolved.ID),
		),
		Force: o.force,
	})
	if err != nil || !confirmed {
		return err
	}

	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSyncResult]{
		Method:         http.MethodPost,
		Path:           clitypes.GitOpsSyncBackupResolve(c.EnvID(), resolved.ID),
		Body:           types.GitOpsResolveBackupConflictRequest{Strategy: o.strategy},
		FailureMessage: "failed to resolve gitops push conflict",
		Render: func(data types.GitOpsSyncResult) error {
			if data.Success {
				output.Success("Conflict resolved: %s", data.Message)
				return nil
			}
			return fmt.Errorf("resolve failed: %s", strings.TrimSpace(data.Message+" "+kit.FromPtr(data.Error)))
		},
	})
}

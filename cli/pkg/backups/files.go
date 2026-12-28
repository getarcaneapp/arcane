package backups

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	BrowseOptions struct {
		search string
		limit  int
		start  int
		all    bool
	}

	BrowseRequest struct {
		Body   any
		Method string
		Path   string
		Folder string
	}

	RestoreSelection struct {
		search   string
		paths    []string
		allFiles bool
	}
)

func newBrowseCmd() *cobra.Command {
	var (
		opts BrowseOptions
		key  recoveryKeyOptions
	)
	cmd := &cobra.Command{
		Use:   "browse <backup-id> [folder]",
		Short: "List the project files in a system backup",
		Long: `List the project files a system backup holds, one folder at a time, or search all of them with --search.
Restore some of them with "arcane-cli admin backups restore <backup-id> --path <path>".

Only backups that include projects have files to list: the ones made by older versions of Arcane, and the safety
backups taken before restoring from those. Newer backups hold Arcane's own data; see "arcane-cli projects".

Use --agent for a backup that another agent keeps.`,
		Example: `  arcane-cli admin backups browse 1a2b3c4d
  arcane-cli admin backups browse 1a2b3c4d demo
  arcane-cli admin backups browse 1a2b3c4d --search compose.yaml`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveSystemBackup(cmd, args[0])
			if err != nil {
				return err
			}
			recoveryKey, err := key.read(cmd)
			if err != nil {
				return err
			}
			folder := ""
			if len(args) == 2 {
				folder = args[1]
			}
			return opts.Run(cmd, c, BrowseRequest{
				Method: http.MethodPost,
				Path:   clitypes.BackupFilesBrowse(c.EnvID(), backup.ID),
				Folder: folder,
				Body:   types.SystemBackupRecoveryKey{RecoveryKey: recoveryKey},
			})
		},
	}
	opts.AddFlags(cmd)
	key.addFlags(cmd)
	return cmd
}

func (opts *BrowseOptions) AddFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show files, anywhere in the backup, whose path contains this text")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 100, "Number of files to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
}

func (opts *BrowseOptions) Run(cmd *cobra.Command, c *client.Client, request BrowseRequest) error {
	path, err := cmdutil.ApplyPaginationParams(cmd, request.Path, cmdutil.ListParams{
		Resource:        "backup files",
		Limit:           opts.limit,
		FallbackDefault: 100,
		Start:           opts.start,
		All:             opts.all,
	})
	if err != nil {
		return fmt.Errorf("failed to build pagination query: %w", err)
	}
	body, err := c.DoRaw(cmd.Context(), request.Method, cmdutil.AppendQuery(path, url.Values{
		"path":   {strings.Trim(filepath.ToSlash(request.Folder), "/")},
		"search": {opts.search},
	}), request.Body)
	if err != nil {
		return fmt.Errorf("failed to list backup files: %w", err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintRawJSON(body)
	}
	var result types.Paginated[types.BackupFileEntry]
	if err = json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}
	rows := make([][]string, len(result.Data))
	for i, entry := range result.Data {
		rows[i] = []string{entry.Path, kit.Ternary(entry.IsDirectory, "folder", "file")}
	}
	return cmdutil.PrintTable(cmd, []string{"PATH", "TYPE"}, rows, cmdutil.TableSummary{
		Resource:  "files",
		Total:     result.Pagination.TotalItems,
		Paginated: true,
	})
}

func (selection *RestoreSelection) AddFlags(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&selection.paths, "path", nil, "Restore only this file or folder from the backup (repeatable)")
	cmd.Flags().StringVar(&selection.search, "search", "", "Restore only the files whose path contains this text")
	cmd.Flags().BoolVar(&selection.allFiles, "all-files", false, "Restore every file in the backup and keep the files that are not in it")
	cmd.MarkFlagsMutuallyExclusive("path", "search", "all-files")
}

func (selection *RestoreSelection) Selected() bool {
	return len(selection.paths) > 0 || selection.search != "" || selection.allFiles
}

func (selection *RestoreSelection) Request() types.BackupRestoreSelection {
	return types.BackupRestoreSelection{
		Search:    selection.search,
		Paths:     selection.paths,
		SelectAll: len(selection.paths) == 0,
	}
}

func (selection *RestoreSelection) String() string {
	switch {
	case len(selection.paths) > 0:
		return strings.Join(selection.paths, ", ")
	case selection.search != "":
		return fmt.Sprintf("every file whose path contains %q", selection.search)
	}
	return "every file"
}

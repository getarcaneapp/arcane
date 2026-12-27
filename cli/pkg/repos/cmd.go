package repos

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var RepoRef = cmdutil.ResourceRef[types.GitRepository, types.GitRepository]{
	Singular: "repository",
	Plural:   "repositories",
	IDHint:   "the repository ID",
	ListCmd:  "arcane-cli repos list",
	GetPath:  func(_, identifier string) string { return clitypes.GitRepository(identifier) },
	ListPath: func(string) string { return clitypes.GitRepositories() },
	Matches: func(item types.GitRepository, identifierLower, original string) bool {
		return strings.EqualFold(item.Name, original) || strings.EqualFold(item.ID, original) ||
			strings.HasPrefix(strings.ToLower(item.ID), identifierLower) || strings.Contains(strings.ToLower(item.Name), identifierLower)
	},
	Label: func(match types.GitRepository) string {
		return fmt.Sprintf("%s (%s)", match.Name, match.ID)
	},
	Promote: func(match types.GitRepository) *types.GitRepository { return &match },
	Exact: func(item types.GitRepository, _, original string) bool {
		return strings.EqualFold(item.Name, original) || strings.EqualFold(item.ID, original)
	},
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "repos",
		Aliases:     []string{"repo", "git-repositories", "git-repos"},
		Short:       "Manage git repositories",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newUpdateCmd())
	cmd.AddCommand(newDeleteCmd())
	cmd.AddCommand(newTestCmd())
	cmd.AddCommand(newBranchesCmd())
	cmd.AddCommand(newFilesCmd(), newCredentialsCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		limit int
		start int
		all   bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List git repositories",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.GitRepository]{
				Query:    opts.Query(),
				Resource: "repositories",
				Endpoint: clitypes.GitRepositories(),
				Params:   cmdutil.ListParams{Resource: "repos", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "URL", "AUTH TYPE", "ENABLED", "CREATED"},
				Row: func(repo types.GitRepository) []string {
					return []string{
						repo.ID,
						repo.Name,
						repo.URL,
						repo.AuthType,
						kit.Ternary(repo.Enabled, "Yes", "No"),
						output.Time(repo.CreatedAt),
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of repositories to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	opts.Register(cmd, "name, URL or description", "name", "url", "provider", "authType", "enabled", "description")
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <repository>",
		Short:        "Get git repository details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			resolved, _, err := RepoRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			output.Header("Repository Details")
			output.KeyValue("ID", resolved.ID)
			output.KeyValue("Name", resolved.Name)
			output.KeyValue("URL", resolved.URL)
			output.KeyValue("Provider", resolved.Provider)
			output.KeyValue("Auth Type", resolved.AuthType)
			output.KeyValue("Credential ID", kit.FromPtr(resolved.CredentialID))
			output.KeyValue("Username", resolved.Username)
			output.KeyValue("SSH host key check", resolved.SSHHostKeyVerification)
			if resolved.CommitAuthorName != "" || resolved.CommitAuthorEmail != "" {
				output.KeyValue("Commit Author", strings.TrimSpace(resolved.CommitAuthorName+" <"+resolved.CommitAuthorEmail+">"))
			}
			output.KeyValue("Signing Key", resolved.HasSigningKey)
			output.KeyValue("Description", kit.FromPtr(resolved.Description))
			output.KeyValue("Enabled", resolved.Enabled)
			output.KeyValue("Created", resolved.CreatedAt)
			output.KeyValue("Updated", resolved.UpdatedAt)
			return nil
		},
	}
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <repository>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a git repository",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			resolved, _, err := RepoRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete repository %s from Arcane, with its saved token or keys? The Git repository itself does not change.", resolved.Name),
				Path:           clitypes.GitRepository(resolved.ID),
				Body:           nil,
				FailureMessage: "failed to delete repository",
				SuccessMessage: fmt.Sprintf("Repository %s deleted", resolved.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return cmd
}

func newTestCmd() *cobra.Command {
	var branch string
	cmd := &cobra.Command{
		Use:          "test <repository>",
		Short:        "Test git repository connection",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			resolved, _, err := RepoRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           cmdutil.AppendQuery(clitypes.GitRepositoryAction(resolved.ID, "test"), url.Values{"branch": {branch}}),
				FailureMessage: "repository connection test failed",
				Render: func(types.MessageResponse) error {
					output.Success("Connected to repository %s", resolved.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "", "Branch to test (default: the repository's default branch)")
	return cmd
}

func newBranchesCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "branches <repository>",
		Short:        "List branches for a git repository",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			resolved, _, err := RepoRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitBranchesResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.GitRepositoryBranches(resolved.ID),
				FailureMessage: "failed to list branches",
				Render: func(data types.GitBranchesResponse) error {
					headers := []string{"BRANCH", "DEFAULT"}
					rows := make([][]string, len(data.Branches))
					for i, branch := range data.Branches {
						rows[i] = []string{branch.Name, kit.Ternary(branch.IsDefault, "Yes", "No")}
					}
					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "branches"})
				},
			})
		},
	}
}

func newFilesCmd() *cobra.Command {
	var opts struct {
		branch string
		path   string
	}
	cmd := &cobra.Command{
		Use:          "files <repository>",
		Short:        "List files in a git repository",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			resolved, _, err := RepoRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			path := clitypes.GitRepositoryFiles(resolved.ID)
			params := url.Values{}
			if opts.branch != "" {
				params.Set("branch", opts.branch)
			}
			if opts.path != "" {
				params.Set("path", opts.path)
			}
			if len(params) > 0 {
				path = cmdutil.AppendQuery(path, params)
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsBrowseResponse]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to list files",
				Render: func(data types.GitOpsBrowseResponse) error {
					files := data.Files
					headers := []string{"NAME", "TYPE", "PATH", "SIZE"}
					rows := make([][]string, len(files))
					for i, node := range files {
						size := ""
						if node.Type == types.FileTreeNodeTypeFile {
							size = output.Bytes(node.Size)
						}
						rows[i] = []string{
							node.Name,
							string(node.Type),
							node.Path,
							size,
						}
					}

					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "files"})
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.branch, "branch", "", "Branch to browse (required)")
	_ = cmd.MarkFlagRequired("branch")
	cmd.Flags().StringVar(&opts.path, "path", "", "Path within repository")
	return cmd
}

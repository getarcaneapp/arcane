package repos

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var repoRef = cmdutil.ResourceRef[types.GitRepository, types.GitRepository]{
	Singular: "repository",
	Plural:   "repositories",
	IDHint:   "the repository ID",
	ListCmd:  "arcane repos list",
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

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "repos",
		Aliases:  []string{"repo", "git-repositories", "git-repos"},
		Synopsis: "Manage git repositories",
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd(),
			newGetCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
			newTestCmd(),
			newBranchesCmd(),
			newFilesCmd(),
			newCredentialsCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List git repositories",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of repositories to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit int
				start int
				all   bool
			}{
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.GitRepository]{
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
						strconv.FormatBool(repo.Enabled),
						repo.CreatedAt.Format("2006-01-02 15:04:05"),
					}
				},
			})
		},
	}
	return cmd
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a git repository",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Repository name", Required: true},
			cli.Flag[string]{Name: "url", Usage: "Repository URL", Required: true},
			cmdutil.Enum(cli.Flag[string]{Name: "provider", Usage: "Git provider used for web links; empty detects it from the URL"}, "", "github", "gitlab", "gitea", "bitbucket"),
			cmdutil.Enum(cli.Flag[string]{Name: "auth-type", Usage: "Authentication type"}, "none", "http", "ssh"),
			cli.Flag[string]{Name: "token", Usage: "Token for HTTP authentication"},
			cli.Flag[string]{Name: "username", Usage: "Username for HTTP authentication"},
			cli.Flag[string]{Name: "ssh-key", Usage: "Path to SSH key file"},
			cmdutil.Enum(cli.Flag[string]{Name: "ssh-host-key-verification", Usage: "SSH host key verification"}, "strict", "accept_new", "skip"),
			cli.Flag[string]{Name: "author-name", Usage: "Author name for commits Arcane pushes"},
			cli.Flag[string]{Name: "author-email", Usage: "Author email for commits Arcane pushes"},
			cli.Flag[string]{Name: "signing-key", Usage: "Path to an armored OpenPGP private key used to sign commits"},
			cli.Flag[string]{Name: "signing-key-passphrase", Usage: "Passphrase for the signing key"},
			cli.Flag[string]{Name: "description", Usage: "Repository description"},
			cli.Flag[bool]{Name: "enabled", Default: true, Usage: "Enable the repository"},
			cli.Flag[string]{Name: "credential-id", Usage: "Saved Git credential ID"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			if !cmd.Flags.IsSet("auth-type") && !cmd.Flags.IsSet("credential-id") {
				return errors.New("at least one of the flags in the group [auth-type credential-id] is required")
			}
			return nil
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				credentialID     string
				name             string
				url              string
				provider         string
				authType         string
				token            string
				username         string
				sshKey           string
				sshHostKeyVerify string
				authorName       string
				authorEmail      string
				signingKey       string
				signingKeyPass   string
				description      string
				enabled          bool
			}{
				name:             cmd.Flag[string]("name"),
				url:              cmd.Flag[string]("url"),
				provider:         cmd.Flag[string]("provider"),
				authType:         cmd.Flag[string]("auth-type"),
				token:            cmd.Flag[string]("token"),
				username:         cmd.Flag[string]("username"),
				sshKey:           cmd.Flag[string]("ssh-key"),
				sshHostKeyVerify: cmd.Flag[string]("ssh-host-key-verification"),
				authorName:       cmd.Flag[string]("author-name"),
				authorEmail:      cmd.Flag[string]("author-email"),
				signingKey:       cmd.Flag[string]("signing-key"),
				signingKeyPass:   cmd.Flag[string]("signing-key-passphrase"),
				description:      cmd.Flag[string]("description"),
				enabled:          cmd.Flag[bool]("enabled"),
				credentialID:     cmd.Flag[string]("credential-id"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			var sshKey string
			if cmd.Flags.IsSet("ssh-key") {
				sshKeyPath, readFileErr := filepath.Abs(opts.sshKey)
				if readFileErr != nil {
					return fmt.Errorf("failed to read SSH key file: %w", readFileErr)
				}
				sshKeyData, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, sshKeyPath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read SSH key file: %w", readFileErr)
				}
				sshKey = string(sshKeyData)
			}
			var signingKey string
			if cmd.Flags.IsSet("signing-key") {
				signingKeyPath, readSigningKeyErr := filepath.Abs(opts.signingKey)
				if readSigningKeyErr != nil {
					return fmt.Errorf("failed to read signing key file: %w", readSigningKeyErr)
				}
				signingKeyData, readSigningKeyErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, signingKeyPath)
				if readSigningKeyErr != nil {
					return fmt.Errorf("failed to read signing key file: %w", readSigningKeyErr)
				}
				signingKey = string(signingKeyData)
			}

			req := types.GitRepository{
				Name:                   opts.name,
				URL:                    opts.url,
				Provider:               opts.provider,
				AuthType:               opts.authType,
				CredentialID:           kit.Ternary(opts.credentialID != "", &opts.credentialID, nil),
				Token:                  opts.token,
				Username:               opts.username,
				SSHHostKeyVerification: opts.sshHostKeyVerify,
				CommitAuthorName:       opts.authorName,
				CommitAuthorEmail:      opts.authorEmail,
				SigningKeyPassphrase:   opts.signingKeyPass,
				Description:            kit.Ternary(cmd.Flags.IsSet("description"), &opts.description, nil),
				Enabled:                opts.enabled,
				SSHKey:                 sshKey,
				SigningKey:             signingKey,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitRepository]{
				Method:         http.MethodPost,
				Path:           clitypes.GitRepositories(),
				Body:           req,
				FailureMessage: "failed to create repository",
				Render: func(data types.GitRepository) error {
					output.Success("Repository created successfully")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("URL", data.URL)
					output.KeyValue("Auth Type", data.AuthType)
					output.KeyValue("Enabled", data.Enabled)
					return nil
				},
			})
		},
	}
	return cmd
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get git repository details",
		Usage:    "<repository>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			resolved, _, err := repoRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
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
			if resolved.Provider != "" {
				output.KeyValue("Provider", resolved.Provider)
			}
			output.KeyValue("Auth Type", resolved.AuthType)
			if resolved.CredentialID != nil {
				output.KeyValue("Credential ID", *resolved.CredentialID)
			}
			if resolved.Username != "" {
				output.KeyValue("Username", resolved.Username)
			}
			if resolved.SSHHostKeyVerification != "" {
				output.KeyValue("SSH Host Key Verification", resolved.SSHHostKeyVerification)
			}
			if resolved.CommitAuthorName != "" || resolved.CommitAuthorEmail != "" {
				output.KeyValue("Commit Author", strings.TrimSpace(resolved.CommitAuthorName+" <"+resolved.CommitAuthorEmail+">"))
			}
			output.KeyValue("Signing Key", resolved.HasSigningKey)
			if resolved.Description != nil {
				output.KeyValue("Description", *resolved.Description)
			}
			output.KeyValue("Enabled", resolved.Enabled)
			output.KeyValue("Created", resolved.CreatedAt.Format("2006-01-02 15:04:05"))
			output.KeyValue("Updated", resolved.UpdatedAt.Format("2006-01-02 15:04:05"))
			return nil
		},
	}
}

func newUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update a git repository",
		Usage:    "<repository>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Repository name"},
			cli.Flag[string]{Name: "url", Usage: "Repository URL"},
			cmdutil.Enum(cli.Flag[string]{Name: "provider", Usage: "Git provider used for web links; empty detects it from the URL"}, "", "github", "gitlab", "gitea", "bitbucket"),
			cmdutil.Enum(cli.Flag[string]{Name: "auth-type", Usage: "Authentication type"}, "none", "http", "ssh"),
			cli.Flag[string]{Name: "token", Usage: "Token for HTTP authentication"},
			cli.Flag[string]{Name: "username", Usage: "Username for HTTP authentication"},
			cli.Flag[string]{Name: "ssh-key", Usage: "Path to SSH key file"},
			cmdutil.Enum(cli.Flag[string]{Name: "ssh-host-key-verification", Usage: "SSH host key verification"}, "strict", "accept_new", "skip"),
			cli.Flag[string]{Name: "author-name", Usage: "Author name for commits Arcane pushes"},
			cli.Flag[string]{Name: "author-email", Usage: "Author email for commits Arcane pushes"},
			cli.Flag[string]{Name: "signing-key", Usage: "Path to an armored OpenPGP private key used to sign commits (empty clears it)"},
			cli.Flag[string]{Name: "signing-key-passphrase", Usage: "Passphrase for the signing key"},
			cli.Flag[string]{Name: "description", Usage: "Repository description"},
			cli.Flag[bool]{Name: "enabled", Default: true, Usage: "Enable the repository"},
			cli.Flag[string]{Name: "credential-id", Usage: "Saved Git credential ID (empty to detach)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				credentialID     string
				name             string
				url              string
				provider         string
				authType         string
				token            string
				username         string
				sshKey           string
				sshHostKeyVerify string
				authorName       string
				authorEmail      string
				signingKey       string
				signingKeyPass   string
				description      string
				enabled          bool
			}{
				name:             cmd.Flag[string]("name"),
				url:              cmd.Flag[string]("url"),
				provider:         cmd.Flag[string]("provider"),
				authType:         cmd.Flag[string]("auth-type"),
				token:            cmd.Flag[string]("token"),
				username:         cmd.Flag[string]("username"),
				sshKey:           cmd.Flag[string]("ssh-key"),
				sshHostKeyVerify: cmd.Flag[string]("ssh-host-key-verification"),
				authorName:       cmd.Flag[string]("author-name"),
				authorEmail:      cmd.Flag[string]("author-email"),
				signingKey:       cmd.Flag[string]("signing-key"),
				signingKeyPass:   cmd.Flag[string]("signing-key-passphrase"),
				description:      cmd.Flag[string]("description"),
				enabled:          cmd.Flag[bool]("enabled"),
				credentialID:     cmd.Flag[string]("credential-id"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			resolved, _, err := repoRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			var sshKey string
			if cmd.Flags.IsSet("ssh-key") {
				sshKeyPath, readFileErr := filepath.Abs(opts.sshKey)
				if readFileErr != nil {
					return fmt.Errorf("failed to read SSH key file: %w", readFileErr)
				}
				sshKeyData, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, sshKeyPath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read SSH key file: %w", readFileErr)
				}
				sshKey = string(sshKeyData)
			}
			var signingKey string
			if cmd.Flags.IsSet("signing-key") && opts.signingKey != "" {
				signingKeyPath, readSigningKeyErr := filepath.Abs(opts.signingKey)
				if readSigningKeyErr != nil {
					return fmt.Errorf("failed to read signing key file: %w", readSigningKeyErr)
				}
				signingKeyData, readSigningKeyErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, signingKeyPath)
				if readSigningKeyErr != nil {
					return fmt.Errorf("failed to read signing key file: %w", readSigningKeyErr)
				}
				signingKey = string(signingKeyData)
			}

			req := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "name", key: "name", value: opts.name},
				{flag: "url", key: "url", value: opts.url},
				{flag: "provider", key: "provider", value: opts.provider},
				{flag: "auth-type", key: "authType", value: opts.authType},
				{flag: "credential-id", key: "credentialId", value: opts.credentialID},
				{flag: "token", key: "token", value: opts.token},
				{flag: "username", key: "username", value: opts.username},
				{flag: "ssh-key", key: "sshKey", value: sshKey},
				{flag: "ssh-host-key-verification", key: "sshHostKeyVerification", value: opts.sshHostKeyVerify},
				{flag: "author-name", key: "commitAuthorName", value: opts.authorName},
				{flag: "author-email", key: "commitAuthorEmail", value: opts.authorEmail},
				{flag: "signing-key", key: "signingKey", value: signingKey},
				{flag: "signing-key-passphrase", key: "signingKeyPassphrase", value: opts.signingKeyPass},
				{flag: "description", key: "description", value: opts.description},
				{flag: "enabled", key: "enabled", value: opts.enabled},
			} {
				if cmd.Flags.IsSet(field.flag) {
					req[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitRepository]{
				Method:         http.MethodPatch,
				Path:           clitypes.GitRepository(resolved.ID),
				Body:           req,
				FailureMessage: "failed to update repository",
				Render: func(data types.GitRepository) error {
					output.Success("Repository updated successfully")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("URL", data.URL)
					output.KeyValue("Auth Type", data.AuthType)
					output.KeyValue("Enabled", data.Enabled)
					return nil
				},
			})
		},
	}
	return cmd
}

func newDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a git repository",
		Usage:    "<repository>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			resolved, _, err := repoRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete repository %s (%s)?", resolved.Name, resolved.ID),
				Path:           clitypes.GitRepository(resolved.ID),
				Body:           nil,
				FailureMessage: "failed to delete repository",
				SuccessMessage: "Repository deleted successfully",
			})
		},
	}
	return cmd
}

func newTestCmd() *cli.Command {
	return &cli.Command{
		Name:     "test",
		Synopsis: "Test git repository connection",
		Usage:    "<repository>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			resolved, _, err := repoRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.GitRepositoryAction(resolved.ID, "test"),
				FailureMessage: "repository connection test failed",
				Render: func(types.MessageResponse) error {
					output.Success("%s", "Repository connection test successful")
					return nil
				},
			})
		},
	}
}

func newBranchesCmd() *cli.Command {
	return &cli.Command{
		Name:     "branches",
		Synopsis: "List branches for a git repository",
		Usage:    "<repository>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			resolved, _, err := repoRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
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
						isDefault := ""
						if branch.IsDefault {
							isDefault = "*"
						}
						rows[i] = []string{
							branch.Name,
							isDefault,
						}
					}

					if tableErr := output.Table(headers, rows); tableErr != nil {
						return tableErr
					}
					_, _ = fmt.Fprintf(output.Stdout(), "\nTotal: %d branches\n", len(data.Branches))
					return nil
				},
			})
		},
	}
}

func newFilesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "files",
		Synopsis: "List files in a git repository",
		Usage:    "<repository>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "branch", Usage: "Branch to browse (required)", Required: true},
			cli.Flag[string]{Name: "path", Usage: "Path within repository"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				branch string
				path   string
			}{
				branch: cmd.Flag[string]("branch"),
				path:   cmd.Flag[string]("path"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			resolved, _, err := repoRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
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
							size = strconv.FormatInt(node.Size, 10)
						}
						rows[i] = []string{
							node.Name,
							string(node.Type),
							node.Path,
							size,
						}
					}

					if tableErr := output.Table(headers, rows); tableErr != nil {
						return tableErr
					}
					_, _ = fmt.Fprintf(output.Stdout(), "\nTotal: %d entries\n", len(files))
					return nil
				},
			})
		},
	}
	return cmd
}

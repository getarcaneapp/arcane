package repos

import (
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	repositoryFlags struct {
		credential       string
		name             string
		url              string
		provider         string
		authType         string
		token            string
		tokenFile        string
		username         string
		sshKey           string
		sshHostKeyVerify string
		authorName       string
		authorEmail      string
		signingKey       string
		signingKeyPass   string
		signingPassFile  string
		description      string
		enabled          bool
	}

	flagField struct {
		value any
		flag  string
		key   string
	}
)

func (o *repositoryFlags) register(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&o.name, "name", "", "Repository name")
	flags.StringVar(&o.url, "url", "", "Repository URL")
	cmdutil.EnumVarP(cmd, flags, &o.provider, "provider", "", "", "Git provider used for web links; empty detects it from the URL", "", "github", "gitlab", "gitea", "bitbucket")
	cmdutil.EnumVarP(cmd, flags, &o.authType, "auth-type", "", "", "Authentication type", "none", "http", "ssh")
	flags.StringVar(&o.token, "token", "", "Token for HTTP authentication; other users can see it in the process list, so prefer --token-file")
	flags.StringVar(&o.tokenFile, "token-file", "", "File with the token for HTTP authentication (- for stdin)")
	flags.StringVar(&o.username, "username", "", "Username for HTTP authentication")
	flags.StringVar(&o.sshKey, "ssh-key", "", "Path to the private SSH key (- for stdin, empty clears it)")
	cmdutil.EnumVarP(cmd, flags, &o.sshHostKeyVerify, "ssh-host-key-verification", "", "", "How to verify the SSH host key", "strict", "accept_new", "skip")
	flags.StringVar(&o.authorName, "author-name", "", "Author name for commits Arcane pushes")
	flags.StringVar(&o.authorEmail, "author-email", "", "Author email for commits Arcane pushes")
	flags.StringVar(&o.signingKey, "signing-key", "", "Path to an armored OpenPGP private key used to sign commits (- for stdin, empty clears it)")
	flags.StringVar(&o.signingKeyPass, "signing-key-passphrase", "", "Passphrase for the signing key; prefer --signing-key-passphrase-file")
	flags.StringVar(&o.signingPassFile, "signing-key-passphrase-file", "", "File with the passphrase for the signing key (- for stdin)")
	flags.StringVar(&o.description, "description", "", "Repository description")
	flags.BoolVar(&o.enabled, "enabled", true, "Enable the repository")
	flags.StringVar(&o.credential, "credential-id", "", "Saved Git credential ID or name (empty to detach)")
	cmd.MarkFlagsMutuallyExclusive("token", "token-file")
	cmd.MarkFlagsMutuallyExclusive("signing-key-passphrase", "signing-key-passphrase-file")
	cmd.MarkFlagsMutuallyExclusive("credential-id", "token")
	cmd.MarkFlagsMutuallyExclusive("credential-id", "token-file")
	cmd.MarkFlagsMutuallyExclusive("credential-id", "ssh-key")
}

func readSecretFiles(cmd *cobra.Command, fields map[string]any, files []flagField) error {
	stdinFlag := ""
	for _, file := range files {
		path, _ := cmd.Flags().GetString(file.flag)
		if !cmd.Flags().Changed(file.flag) {
			continue
		}
		if path == "" {
			fields[file.key] = ""
			continue
		}
		if path == "-" && stdinFlag != "" {
			return errors.New("only one of --" + stdinFlag + " and --" + file.flag + " can read stdin")
		}
		if path == "-" {
			stdinFlag = file.flag
		}
		if strings.HasSuffix(file.flag, "-file") {
			value, err := cmdutil.ReadSecret(cmd, path, file.value.(string), file.flag)
			if err != nil {
				return err
			}
			fields[file.key] = value
			continue
		}
		data, err := cmdutil.ReadInput(cmd, path, file.value.(string))
		if err != nil {
			return err
		}
		fields[file.key] = string(data)
	}
	return nil
}

func (o *repositoryFlags) fields(cmd *cobra.Command, c *client.Client) (map[string]any, error) {
	credentialID := o.credential
	if _, err := uuid.Parse(o.credential); err != nil && o.credential != "" {
		credential, findErr := credentials.Find(cmd, c, o.credential)
		if findErr != nil {
			return nil, findErr
		}
		credentialID = credential.ID
	}
	fields := map[string]any{}
	for _, field := range []flagField{
		{flag: "name", key: "name", value: o.name},
		{flag: "url", key: "url", value: o.url},
		{flag: "provider", key: "provider", value: o.provider},
		{flag: "auth-type", key: "authType", value: o.authType},
		{flag: "credential-id", key: "credentialId", value: credentialID},
		{flag: "token", key: "token", value: o.token},
		{flag: "username", key: "username", value: o.username},
		{flag: "ssh-host-key-verification", key: "sshHostKeyVerification", value: o.sshHostKeyVerify},
		{flag: "author-name", key: "commitAuthorName", value: o.authorName},
		{flag: "author-email", key: "commitAuthorEmail", value: o.authorEmail},
		{flag: "signing-key-passphrase", key: "signingKeyPassphrase", value: o.signingKeyPass},
		{flag: "description", key: "description", value: o.description},
		{flag: "enabled", key: "enabled", value: o.enabled},
	} {
		if cmd.Flags().Changed(field.flag) {
			fields[field.key] = field.value
		}
	}
	return fields, readSecretFiles(cmd, fields, []flagField{
		{flag: "token-file", key: "token", value: "Token"},
		{flag: "ssh-key", key: "sshKey", value: "SSH key file"},
		{flag: "signing-key", key: "signingKey", value: "signing key file"},
		{flag: "signing-key-passphrase-file", key: "signingKeyPassphrase", value: "Signing key passphrase"},
	})
}

func printRepository(data types.GitRepository) {
	output.KeyValue("ID", data.ID)
	output.KeyValue("Name", data.Name)
	output.KeyValue("URL", data.URL)
	output.KeyValue("Auth Type", data.AuthType)
	output.KeyValue("Enabled", data.Enabled)
}

func newCreateCmd() *cobra.Command {
	var opts repositoryFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Add a git repository",
		Long:  "Add a Git repository to Arcane. With --auth-type http and no token, Arcane asks for the token.",
		Example: "  arcane-cli repos create --name shop --url https://github.com/myorg/shop.git --auth-type none\n" +
			"  arcane-cli repos create --name shop --url https://github.com/myorg/shop.git --auth-type http --username me --token-file ./token.txt\n" +
			"  arcane-cli repos create --name shop --url git@github.com:myorg/shop.git --auth-type ssh --ssh-key ~/.ssh/id_ed25519\n" +
			"  arcane-cli repos create --name shop --url https://github.com/myorg/shop.git --credential-id github",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			req, err := opts.fields(cmd, c)
			if err != nil {
				return err
			}
			req["enabled"] = opts.enabled
			if opts.authType == "http" && opts.credential == "" && req["token"] == nil && cmdutil.AllowPrompt(cmd) {
				token, tokenErr := cmdutil.ReadSecret(cmd, "", "Token", "token-file")
				if tokenErr != nil {
					return tokenErr
				}
				req["token"] = token
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitRepository]{
				Method:         http.MethodPost,
				Path:           clitypes.GitRepositories(),
				Body:           req,
				FailureMessage: "failed to create repository",
				Render: func(data types.GitRepository) error {
					output.Success("Repository %s created", data.Name)
					printRepository(data)
					return nil
				},
			})
		},
	}
	opts.register(cmd)
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("url")
	cmd.MarkFlagsOneRequired("auth-type", "credential-id")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts repositoryFlags
	cmd := &cobra.Command{
		Use:          "update <repository>",
		Short:        "Update a git repository",
		Long:         "Update a Git repository. Changing the URL needs the token or SSH key again.",
		Example:      "  arcane-cli repos update shop --token-file ./token.txt\n  arcane-cli repos update shop --enabled=false",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			req, err := opts.fields(cmd, c)
			if err != nil {
				return err
			}
			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one setting, such as --url")
			}
			resolved, _, err := RepoRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitRepository]{
				Method:         http.MethodPatch,
				Path:           clitypes.GitRepository(resolved.ID),
				Body:           req,
				FailureMessage: "failed to update repository",
				Render: func(data types.GitRepository) error {
					output.Success("Repository %s updated", data.Name)
					printRepository(data)
					return nil
				},
			})
		},
	}
	opts.register(cmd)
	return cmd
}

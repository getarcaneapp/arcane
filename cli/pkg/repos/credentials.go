package repos

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type credentialFlags struct {
	file           string
	name           string
	host           string
	authType       string
	username       string
	tokenFile      string
	sshKey         string
	passphraseFile string
}

const credentialHelp = "Set the credential with flags, or pass --file with a JSON object that has name, host, authType, username, token, sshKey and sshKeyPassphrase.\n" +
	"Without flags, the JSON is read from stdin."

var credentials = cmdutil.NamedResource[types.GitCredential]{
	Identify: func(item types.GitCredential) (string, string) { return item.ID, item.Name },
	Singular: "Git credential",
	Plural:   "Git credentials",
	ListPath: clitypes.GitCredentials(),
	ListCmd:  "arcane-cli repos credentials list",
}

func newCredentialsCmd() *cobra.Command {
	group := &cobra.Command{
		Use:     "credentials",
		Aliases: []string{"credential"},
		Short:   "Manage reusable Git credentials",
	}
	group.AddCommand(
		newCredentialListCmd(),
		newCredentialPublicKeyCmd(),
		newCredentialCreateCmd(),
		newCredentialUpdateCmd(),
		newCredentialDeleteCmd(),
	)
	return group
}

func newCredentialListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List Git credentials without secrets",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GitCredential]{
				Method:         http.MethodGet,
				Path:           clitypes.GitCredentials(),
				FailureMessage: "failed to list credentials",
				Render: func(items []types.GitCredential) error {
					rows := make([][]string, len(items))
					for i, item := range items {
						rows[i] = []string{
							item.ID,
							item.Name,
							item.AuthType,
							item.Host,
							strconv.FormatInt(item.RepositoryCount, 10),
							output.Time(item.UpdatedAt),
						}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "AUTH", "HOST", "REPOSITORIES", "UPDATED"}, rows, cmdutil.TableSummary{Resource: "Git credentials"})
				},
			})
		},
	}
}

func newCredentialPublicKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "public-key <credential>",
		Short:        "Print the credential's OpenSSH public key",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			credential, err := credentials.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[string]{
				Method:         http.MethodGet,
				Path:           clitypes.GitCredentialPublicKey(credential.ID),
				FailureMessage: "failed to get SSH public key",
				Render:         output.PrintText,
			})
		},
	}
}

func (o *credentialFlags) register(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&o.file, "file", "", "Path to a JSON file with the credential (- for stdin)")
	flags.StringVar(&o.name, "name", "", "Credential name")
	flags.StringVar(&o.username, "username", "", "Username for HTTP authentication")
	flags.StringVar(&o.tokenFile, "token-file", "", "File with the token for HTTP authentication (- for stdin)")
	flags.StringVar(&o.sshKey, "ssh-key", "", "Path to the private SSH key (- for stdin)")
	flags.StringVar(&o.passphraseFile, "ssh-key-passphrase-file", "", "File with the passphrase of the SSH key (- for stdin)")
}

func (o *credentialFlags) fields(cmd *cobra.Command) (map[string]any, error) {
	fields := map[string]any{}
	for _, field := range []flagField{
		{flag: "name", key: "name", value: o.name},
		{flag: "host", key: "host", value: o.host},
		{flag: "auth-type", key: "authType", value: o.authType},
		{flag: "username", key: "username", value: o.username},
	} {
		if cmd.Flags().Changed(field.flag) {
			fields[field.key] = field.value
		}
	}
	if err := readSecretFiles(cmd, fields, []flagField{
		{flag: "token-file", key: "token", value: "Token"},
		{flag: "ssh-key", key: "sshKey", value: "SSH key file"},
		{flag: "ssh-key-passphrase-file", key: "sshKeyPassphrase", value: "SSH key passphrase"},
	}); err != nil {
		return nil, err
	}
	if len(fields) > 0 && o.file != "" {
		return nil, errors.New("--file cannot be combined with other settings")
	}
	if len(fields) > 0 {
		return fields, nil
	}
	var data []byte
	if o.file != "" || !output.IsTerminal(cmd.InOrStdin()) {
		content, err := cmdutil.ReadInput(cmd, cmp.Or(o.file, "-"), "credential JSON")
		if err != nil {
			return nil, err
		}
		data = content
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("no credential settings; pass flags such as --name, or a JSON file with --file")
	}
	var input map[string]string
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, errors.New("the credential is not a JSON object with text values")
	}
	for key, value := range input {
		fields[key] = value
	}
	return fields, nil
}

func newCredentialCreateCmd() *cobra.Command {
	var opts credentialFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Git credential",
		Long:  "Create a Git credential that several repositories on one host can share.\n\n" + credentialHelp,
		Example: "  arcane-cli repos credentials create --name github --host github.com --auth-type http --username me --token-file ./token.txt\n" +
			"  arcane-cli repos credentials create --name deploy --host github.com --auth-type ssh --ssh-key ~/.ssh/id_ed25519\n" +
			"  arcane-cli repos credentials create --file credential.json",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fields, err := opts.fields(cmd)
			if err != nil {
				return err
			}
			if opts.authType == "http" && fields["token"] == nil {
				token, tokenErr := cmdutil.ReadSecret(cmd, "", "Token", "token-file")
				if tokenErr != nil {
					return tokenErr
				}
				fields["token"] = token
			}
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			return saveCredential(cmd, c, http.MethodPost, clitypes.GitCredentials(), fields)
		},
	}
	opts.register(cmd)
	cmd.Flags().StringVar(&opts.host, "host", "", "Git host with an optional port, such as github.com")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.authType, "auth-type", "", "", "Authentication type", "http", "ssh")
	return cmd
}

func newCredentialUpdateCmd() *cobra.Command {
	var opts credentialFlags
	cmd := &cobra.Command{
		Use:          "update <credential>",
		Short:        "Update a Git credential",
		Long:         "Update a Git credential. Its host and authentication type cannot change.\n\n" + credentialHelp,
		Example:      "  arcane-cli repos credentials update github --token-file ./token.txt\n  echo \"$TOKEN\" | arcane-cli repos credentials update github --token-file -",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := opts.fields(cmd)
			if err != nil {
				return err
			}
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			credential, err := credentials.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return saveCredential(cmd, c, http.MethodPatch, clitypes.GitCredential(credential.ID), fields)
		},
	}
	opts.register(cmd)
	return cmd
}

func saveCredential(cmd *cobra.Command, c *client.Client, method, path string, fields map[string]any) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitCredential]{
		Method:         method,
		Path:           path,
		Body:           fields,
		FailureMessage: "failed to save credential",
		Render: func(item types.GitCredential) error {
			output.Success("Credential %s saved", item.Name)
			output.KeyValue("ID", item.ID)
			return nil
		},
	})
}

func newCredentialDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <credential>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete an unused Git credential",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			credential, err := credentials.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Path:           clitypes.GitCredential(credential.ID),
				Force:          force,
				Prompt:         fmt.Sprintf("Delete Git credential %s? Arcane does not keep a copy of its token or key.", credential.Name),
				FailureMessage: "failed to delete credential",
				SuccessMessage: fmt.Sprintf("Credential %s deleted", credential.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

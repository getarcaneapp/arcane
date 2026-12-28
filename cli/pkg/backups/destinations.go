package backups

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type destinationOptions struct {
	sshKey string
	types.RemoteDestination
}

func newDestinationCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "destinations",
		Aliases: []string{"s3"},
		Short:   "Manage remote backup destinations",
	}
	cmd.AddCommand(newDestinationListCmd())
	cmd.AddCommand(newDestinationGetCmd())
	cmd.AddCommand(newDestinationCreateCmd())
	cmd.AddCommand(newDestinationUpdateCmd())
	cmd.AddCommand(newDestinationDeleteCmd())
	cmd.AddCommand(newDestinationTestCmd())
	return cmd
}

func newDestinationListCmd() *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List remote backup destinations",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			for name, value := range map[string]string{"search": opts.search, "sort": opts.sort, "order": opts.order} {
				if value != "" {
					query.Set(name, value)
				}
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.RemoteDestination]{
				Query:    query,
				Resource: "remote destinations",
				Endpoint: clitypes.BackupsDestinations(),
				Params:   cmdutil.ListParams{Resource: "remote destinations", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "TYPE", "BUCKET", "REGION", "ENDPOINT", "SSL"},
				Row: func(dest types.RemoteDestination) []string {
					return []string{
						dest.ID,
						dest.Name,
						dest.Type,
						dest.Bucket,
						dest.Region,
						cmp.Or(dest.Endpoint, kit.Ternary(dest.Type == types.RemoteDestinationTypeS3, "AWS S3", "")),
						kit.Ternary(dest.UseSSL, "Yes", "No"),
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show destinations whose name, endpoint or bucket contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "name", "type", "endpoint", "bucket", "region", "createdAt")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of destinations to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newDestinationGetCmd() *cobra.Command {
	var opts struct {
		inUse bool
	}
	cmd := &cobra.Command{
		Use:          "get <destination>",
		Short:        "Get remote destination details by name or ID",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := remoteDestinationRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			dest := *resolved

			if !opts.inUse {
				if cmdutil.JSONOutputEnabled(cmd) {
					return cmdutil.PrintJSON(dest)
				}
				printRemoteDestination(dest)
				return nil
			}

			usage, err := c.DoJSON[types.RemoteDestinationUsage](cmd.Context(), http.MethodGet, clitypes.BackupsDestinationInUse(resolved.ID), nil)
			if err != nil {
				return fmt.Errorf("failed to check remote destination usage: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Destination types.RemoteDestination `json:"destination"`
					InUse       bool                    `json:"inUse"`
				}{Destination: dest, InUse: usage.InUse})
			}

			printRemoteDestination(dest)
			output.KeyValue("In Use", kit.Ternary(usage.InUse, "Yes (referenced by backups, policies, or settings)", "No"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.inUse, "in-use", false, "Also report whether the destination is still referenced")
	return cmd
}

func printRemoteDestination(dest types.RemoteDestination) {
	output.Header("Remote Destination Details")
	output.KeyValue("ID", dest.ID)
	output.KeyValue("Name", dest.Name)
	output.KeyValue("Type", dest.Type)
	output.KeyValue("Bucket", dest.Bucket)
	output.KeyValue("Region", dest.Region)
	output.KeyValue("Endpoint", dest.Endpoint)
	output.KeyValue("Prefix", dest.Prefix)
	output.KeyValue("Access Key ID", dest.AccessKeyID)
	output.KeyValue("Host Key", dest.HostKey)
	output.KeyValue("Secret", kit.Ternary(dest.SecretConfigured, "Set", "Not set"))
	output.KeyValue("Use SSL", dest.UseSSL)
	output.KeyValue("Force Path Style", dest.ForcePathStyle)
	output.KeyValue("Created", dest.CreatedAt)
}

func newDestinationCreateCmd() *cobra.Command {
	var opts destinationOptions
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a remote backup destination",
		Long: `Save an S3-compatible bucket, an SFTP folder or a Google Drive folder to keep backups in. Arcane checks that
it can write, read and delete there before it saves the destination. The secret is prompted for, or read from
stdin, unless --secret-access-key or --ssh-key is set.

For SFTP, --endpoint is the server, --access-key-id the username and the secret the password. For Google Drive,
--access-key-id and the secret come from a Google OAuth client of the type TVs and Limited Input devices.`,
		Example: `  arcane-cli admin backups destinations create --name offsite --bucket arcane --region eu-west-1 --access-key-id AKIA...
  arcane-cli admin backups destinations create --name minio --endpoint minio.lan:9000 --use-ssl=false --force-path-style \
    --bucket arcane --access-key-id arcane < secret.txt
  arcane-cli admin backups destinations create --name nas --type sftp --endpoint nas.lan --access-key-id backup \
    --prefix /backups --ssh-key ~/.ssh/id_ed25519
  arcane-cli admin backups destinations create --name drive --type google_drive --access-key-id 123.apps.googleusercontent.com`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.Type == types.RemoteDestinationTypeS3 && opts.Bucket == "" {
				return errors.New("--bucket is required for S3")
			}
			if secretErr := opts.readSecret(cmd, c, types.RemoteDestination{}); secretErr != nil {
				return secretErr
			}
			dest, err := c.DoJSON[types.RemoteDestination](cmd.Context(), http.MethodPost, clitypes.BackupsDestinations(), opts.RemoteDestination)
			if err != nil {
				return fmt.Errorf("failed to create remote destination: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(dest)
			}

			output.Success("Remote destination %s created", dest.Name)
			printRemoteDestination(dest)
			return nil
		},
	}
	addConnectionFlags(cmd, &opts)
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("access-key-id")
	return cmd
}

func newDestinationUpdateCmd() *cobra.Command {
	var opts destinationOptions
	cmd := &cobra.Command{
		Use:   "update <destination>",
		Short: "Update a remote backup destination by name or ID",
		Long: `Change a saved destination. A change to the connection or the SFTP folder also needs the secret;
--secret-access-key - prompts for it or reads it from stdin. For Google Drive, that signs in to Google again.`,
		Example: `  arcane-cli admin backups destinations update offsite --name archive
  arcane-cli admin backups destinations update offsite --access-key-id AKIA... --secret-access-key -`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := remoteDestinationRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			if opts.SecretAccessKey != "" || opts.sshKey != "" {
				if secretErr := opts.readSecret(cmd, c, *resolved); secretErr != nil {
					return secretErr
				}
			}
			req := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "name", key: "name", value: opts.Name},
				{flag: "type", key: "type", value: opts.Type},
				{flag: "endpoint", key: "endpoint", value: opts.Endpoint},
				{flag: "bucket", key: "bucket", value: opts.Bucket},
				{flag: "region", key: "region", value: opts.Region},
				{flag: "access-key-id", key: "accessKeyId", value: opts.AccessKeyID},
				{flag: "secret-access-key", key: "secretAccessKey", value: opts.SecretAccessKey},
				{flag: "ssh-key", key: "secretAccessKey", value: opts.SecretAccessKey},
				{flag: "host-key", key: "hostKey", value: opts.HostKey},
				{flag: "prefix", key: "prefix", value: opts.Prefix},
				{flag: "use-ssl", key: "useSsl", value: opts.UseSSL},
				{flag: "force-path-style", key: "forcePathStyle", value: opts.ForcePathStyle},
			} {
				if cmd.Flags().Changed(field.flag) {
					req[field.key] = field.value
				}
			}
			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one flag, such as --name or --endpoint")
			}

			dest, err := c.DoJSON[types.RemoteDestination](cmd.Context(), http.MethodPatch, clitypes.BackupsDestination(resolved.ID), req)
			if err != nil {
				return fmt.Errorf("failed to update remote destination: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(dest)
			}

			output.Success("Remote destination %s updated", dest.Name)
			printRemoteDestination(dest)
			return nil
		},
	}
	addConnectionFlags(cmd, &opts)
	return cmd
}

func newDestinationDeleteCmd() *cobra.Command {
	var opts struct {
		force     bool
		localOnly bool
	}
	cmd := &cobra.Command{
		Use:     "delete <destination>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete a remote backup destination by name or ID",
		Long: `Delete a saved destination. The storage and what is in it are left alone. Arcane refuses while backups or
policies still use the destination.

Use --local-only when the storage is gone: Arcane then forgets the remote copies of all backups, here and on every
agent, and removes the records of backups that have no local copy. Take the destination out of all backup
policies first.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := remoteDestinationRef.Resolve(cmd.Context(), c, args[0], !opts.force && cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			prompt := fmt.Sprintf("Delete remote destination %s? What is stored there is not changed.", resolved.Name)
			path := clitypes.BackupsDestination(resolved.ID)
			if opts.localOnly {
				prompt = fmt.Sprintf("Delete remote destination %s and forget every backup copy in it? Backups without a local copy disappear from Arcane.", resolved.Name)
				path = cmdutil.AppendQuery(path, url.Values{"localOnly": {"true"}})
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         prompt,
				Path:           path,
				Body:           nil,
				FailureMessage: "failed to delete remote destination",
				SuccessMessage: fmt.Sprintf("Remote destination %s deleted", resolved.Name),
			})
		},
	}
	cmd.Flags().BoolVar(&opts.localOnly, "local-only", false, "Delete Arcane's records of the destination and its backups without contacting the storage")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newDestinationTestCmd() *cobra.Command {
	var opts destinationOptions
	cmd := &cobra.Command{
		Use:   "test [destination]",
		Short: "Test a remote destination connection",
		Long: `Check that Arcane can write, read and delete in a destination. Pass a saved destination by name or ID, add
connection flags to try changes to it without saving them, or pass only the flags for a new destination.`,
		Example: `  arcane-cli admin backups destinations test offsite
  arcane-cli admin backups destinations test offsite --bucket arcane2 --secret-access-key -`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			flagNames := []string{
				"name", "type", "endpoint", "bucket", "region", "access-key-id", "secret-access-key", "ssh-key", "host-key", "prefix", "use-ssl", "force-path-style",
			}
			connectionFlagsSet := slices.ContainsFunc(flagNames, cmd.Flags().Changed)

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved := &types.RemoteDestination{}
			switch {
			case len(args) == 1:
				if resolved, _, err = remoteDestinationRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd)); err != nil {
					return err
				}
			case opts.AccessKeyID == "":
				return errors.New("either a destination name or ID, or connection flags (--name, --type, --access-key-id, ...) are required")
			}
			if len(args) == 0 || opts.SecretAccessKey != "" || opts.sshKey != "" {
				if secretErr := opts.readSecret(cmd, c, *resolved); secretErr != nil {
					return secretErr
				}
			}
			testPath := clitypes.BackupsDestinationTest()
			var testBody any = opts.RemoteDestination
			if len(args) == 1 {
				testPath, testBody = clitypes.BackupsDestinationAction(resolved.ID, "test"), nil
				if connectionFlagsSet {
					changed := cmd.Flags().Changed
					testBody = types.RemoteDestination{
						Name:            kit.Ternary(changed("name"), opts.Name, resolved.Name),
						Type:            kit.Ternary(changed("type"), opts.Type, resolved.Type),
						Endpoint:        kit.Ternary(changed("endpoint"), opts.Endpoint, resolved.Endpoint),
						Bucket:          kit.Ternary(changed("bucket"), opts.Bucket, resolved.Bucket),
						Region:          kit.Ternary(changed("region"), opts.Region, resolved.Region),
						AccessKeyID:     kit.Ternary(changed("access-key-id"), opts.AccessKeyID, resolved.AccessKeyID),
						SecretAccessKey: opts.SecretAccessKey,
						HostKey:         kit.Ternary(changed("host-key"), opts.HostKey, resolved.HostKey),
						Prefix:          kit.Ternary(changed("prefix"), opts.Prefix, resolved.Prefix),
						UseSSL:          kit.Ternary(changed("use-ssl"), opts.UseSSL, resolved.UseSSL),
						ForcePathStyle:  kit.Ternary(changed("force-path-style"), opts.ForcePathStyle, resolved.ForcePathStyle),
					}
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           testPath,
				Body:           testBody,
				FailureMessage: "failed to test remote destination",
				Render: func(types.MessageResponse) error {
					output.Success("Connected to the remote destination")
					return nil
				},
			})
		},
	}
	addConnectionFlags(cmd, &opts)
	return cmd
}

func (o *destinationOptions) readSecret(cmd *cobra.Command, c *client.Client, saved types.RemoteDestination) error {
	if o.sshKey != "" {
		key, err := cmdutil.ReadInput(cmd, o.sshKey, "SSH key file")
		if err != nil {
			return err
		}
		o.SecretAccessKey = string(key)
		return nil
	}
	if o.SecretAccessKey == "" || o.SecretAccessKey == "-" {
		secret, err := output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Secret access key", "secret-access-key")
		if err != nil {
			return fmt.Errorf("failed to read secret access key: %w", err)
		}
		o.SecretAccessKey = secret
	}
	destinationType := kit.Ternary(saved.Type != "" && !cmd.Flags().Changed("type"), saved.Type, o.Type)
	if destinationType != types.RemoteDestinationTypeGoogleDrive {
		return nil
	}
	request := types.RemoteDestinationAuthorizationRequest{
		AccessKeyID:     cmp.Or(o.AccessKeyID, saved.AccessKeyID),
		SecretAccessKey: o.SecretAccessKey,
	}
	for {
		authorization, err := c.DoJSON[types.RemoteDestinationAuthorization](cmd.Context(), http.MethodPost, clitypes.BackupsDestinationAuthorize(), request)
		if err != nil {
			return fmt.Errorf("failed to sign in to Google Drive: %w", err)
		}
		if authorization.SecretAccessKey != "" {
			o.SecretAccessKey = authorization.SecretAccessKey
			return nil
		}
		if authorization.UserCode != "" {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Open %s, enter the code %s and allow access.\n", authorization.VerificationURL, authorization.UserCode)
		}
		request.DeviceCode = authorization.DeviceCode
	}
}

func addConnectionFlags(cmd *cobra.Command, opts *destinationOptions) {
	cmd.Flags().StringVar(&opts.Name, "name", "", "Destination name")
	cmdutil.EnumVarP(
		cmd, cmd.Flags(), &opts.Type, "type", "", types.RemoteDestinationTypeS3, "Storage type",
		types.RemoteDestinationTypeS3, types.RemoteDestinationTypeSFTP, types.RemoteDestinationTypeGoogleDrive,
	)
	cmd.Flags().StringVar(&opts.Endpoint, "endpoint", "", "S3 endpoint (empty for AWS S3) or SFTP server, with an optional port")
	cmd.Flags().StringVar(&opts.Bucket, "bucket", "", "Bucket name")
	cmd.Flags().StringVar(&opts.Region, "region", "", "Region (required for AWS S3)")
	cmd.Flags().StringVar(&opts.AccessKeyID, "access-key-id", "", "Access key ID, SFTP username or Google OAuth client ID")
	cmd.Flags().StringVar(&opts.SecretAccessKey, "secret-access-key", "", "Secret access key, SFTP password or Google OAuth client secret (- prompts for it or reads it from stdin)")
	cmd.Flags().StringVar(&opts.sshKey, "ssh-key", "", "Path to the private SSH key for SFTP (- for stdin)")
	cmd.Flags().StringVar(&opts.HostKey, "host-key", "", "SFTP server host key (empty saves the key the server presents)")
	cmd.MarkFlagsMutuallyExclusive("secret-access-key", "ssh-key")
	cmd.Flags().StringVar(&opts.Prefix, "prefix", "", "Object key prefix or folder")
	cmd.Flags().BoolVar(&opts.UseSSL, "use-ssl", true, "Use SSL for the connection")
	cmd.Flags().BoolVar(&opts.ForcePathStyle, "force-path-style", false, "Use path-style bucket addressing")
}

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

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newS3Cmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "s3",
		Short: "Manage S3 backup destinations",
	}
	cmd.AddCommand(newS3ListCmd())
	cmd.AddCommand(newS3GetCmd())
	cmd.AddCommand(newS3CreateCmd())
	cmd.AddCommand(newS3UpdateCmd())
	cmd.AddCommand(newS3DeleteCmd())
	cmd.AddCommand(newS3TestCmd())
	return cmd
}

func newS3ListCmd() *cobra.Command {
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
		Short:        "List S3 backup destinations",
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
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.S3Destination]{
				Query:    query,
				Resource: "S3 destinations",
				Endpoint: clitypes.BackupsS3(),
				Params:   cmdutil.ListParams{Resource: "s3 destinations", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "BUCKET", "REGION", "ENDPOINT", "SSL"},
				Row: func(dest types.S3Destination) []string {
					return []string{
						dest.ID,
						dest.Name,
						dest.Bucket,
						dest.Region,
						cmp.Or(dest.Endpoint, "AWS S3"),
						kit.Ternary(dest.UseSSL, "Yes", "No"),
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show destinations whose name, endpoint or bucket contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "name", "endpoint", "bucket", "region", "createdAt")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of destinations to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newS3GetCmd() *cobra.Command {
	var opts struct {
		inUse bool
	}
	cmd := &cobra.Command{
		Use:          "get <destination>",
		Short:        "Get S3 destination details by name or ID",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			dest := *resolved

			if !opts.inUse {
				if cmdutil.JSONOutputEnabled(cmd) {
					return cmdutil.PrintJSON(dest)
				}
				printS3Destination(dest)
				return nil
			}

			usage, err := c.DoJSON[types.S3DestinationUsage](cmd.Context(), http.MethodGet, clitypes.BackupsS3DestinationInUse(resolved.ID), nil)
			if err != nil {
				return fmt.Errorf("failed to check S3 destination usage: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Destination types.S3Destination `json:"destination"`
					InUse       bool                `json:"inUse"`
				}{Destination: dest, InUse: usage.InUse})
			}

			printS3Destination(dest)
			output.KeyValue("In Use", kit.Ternary(usage.InUse, "Yes (referenced by backups, policies, or settings)", "No"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.inUse, "in-use", false, "Also report whether the destination is still referenced")
	return cmd
}

func printS3Destination(dest types.S3Destination) {
	output.Header("S3 Destination Details")
	output.KeyValue("ID", dest.ID)
	output.KeyValue("Name", dest.Name)
	output.KeyValue("Bucket", dest.Bucket)
	output.KeyValue("Region", dest.Region)
	output.KeyValue("Endpoint", dest.Endpoint)
	output.KeyValue("Prefix", dest.Prefix)
	output.KeyValue("Access Key ID", dest.AccessKeyID)
	output.KeyValue("Secret", kit.Ternary(dest.SecretConfigured, "Set", "Not set"))
	output.KeyValue("Use SSL", dest.UseSSL)
	output.KeyValue("Force Path Style", dest.ForcePathStyle)
	output.KeyValue("Created", dest.CreatedAt)
}

func newS3CreateCmd() *cobra.Command {
	var opts types.S3Destination
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an S3 backup destination",
		Long: `Save an S3 or S3-compatible bucket to keep backups in. Arcane checks that it can write, read and delete
there before it saves the destination. The secret access key is prompted for, or read from stdin, unless
--secret-access-key is set.`,
		Example: `  arcane-cli admin backups s3 create --name offsite --bucket arcane --region eu-west-1 --access-key-id AKIA...
  arcane-cli admin backups s3 create --name minio --endpoint minio.lan:9000 --use-ssl=false --force-path-style \
    --bucket arcane --access-key-id arcane < secret.txt`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if secretErr := readS3Secret(cmd, &opts); secretErr != nil {
				return secretErr
			}
			dest, err := c.DoJSON[types.S3Destination](cmd.Context(), http.MethodPost, clitypes.BackupsS3(), opts)
			if err != nil {
				return fmt.Errorf("failed to create S3 destination: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(dest)
			}

			output.Success("S3 destination %s created", dest.Name)
			printS3Destination(dest)
			return nil
		},
	}
	addS3ConnectionFlags(cmd, &opts)
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("bucket")
	_ = cmd.MarkFlagRequired("access-key-id")
	return cmd
}

func newS3UpdateCmd() *cobra.Command {
	var opts types.S3Destination
	cmd := &cobra.Command{
		Use:   "update <destination>",
		Short: "Update an S3 backup destination by name or ID",
		Long: `Change a saved S3 destination. A change to the endpoint, bucket, region or access key also needs the secret
access key; --secret-access-key - prompts for it or reads it from stdin.`,
		Example: `  arcane-cli admin backups s3 update offsite --name archive
  arcane-cli admin backups s3 update offsite --access-key-id AKIA... --secret-access-key -`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			if opts.SecretAccessKey == "-" {
				if secretErr := readS3Secret(cmd, &opts); secretErr != nil {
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
				{flag: "endpoint", key: "endpoint", value: opts.Endpoint},
				{flag: "bucket", key: "bucket", value: opts.Bucket},
				{flag: "region", key: "region", value: opts.Region},
				{flag: "access-key-id", key: "accessKeyId", value: opts.AccessKeyID},
				{flag: "secret-access-key", key: "secretAccessKey", value: opts.SecretAccessKey},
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

			dest, err := c.DoJSON[types.S3Destination](cmd.Context(), http.MethodPatch, clitypes.BackupsS3Destination(resolved.ID), req)
			if err != nil {
				return fmt.Errorf("failed to update S3 destination: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(dest)
			}

			output.Success("S3 destination %s updated", dest.Name)
			printS3Destination(dest)
			return nil
		},
	}
	addS3ConnectionFlags(cmd, &opts)
	return cmd
}

func newS3DeleteCmd() *cobra.Command {
	var opts struct {
		force     bool
		localOnly bool
	}
	cmd := &cobra.Command{
		Use:     "delete <destination>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete an S3 backup destination by name or ID",
		Long: `Delete a saved S3 destination. The bucket and what is in it are left alone. Arcane refuses while backups or
policies still use the destination.

Use --local-only when the bucket is gone: Arcane then forgets the S3 copies of all backups, here and on every
agent, and removes the records of backups that have no local copy. Take the destination out of all backup
policies first.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Context(), c, args[0], !opts.force && cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			prompt := fmt.Sprintf("Delete S3 destination %s? The bucket %s is not changed.", resolved.Name, resolved.Bucket)
			path := clitypes.BackupsS3Destination(resolved.ID)
			if opts.localOnly {
				prompt = fmt.Sprintf("Delete S3 destination %s and forget every backup copy in it? Backups without a local copy disappear from Arcane.", resolved.Name)
				path = cmdutil.AppendQuery(path, url.Values{"localOnly": {"true"}})
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         prompt,
				Path:           path,
				Body:           nil,
				FailureMessage: "failed to delete S3 destination",
				SuccessMessage: fmt.Sprintf("S3 destination %s deleted", resolved.Name),
			})
		},
	}
	cmd.Flags().BoolVar(&opts.localOnly, "local-only", false, "Delete Arcane's records of the destination and its backups without contacting the bucket")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newS3TestCmd() *cobra.Command {
	var opts types.S3Destination
	cmd := &cobra.Command{
		Use:   "test [destination]",
		Short: "Test an S3 destination connection",
		Long: `Check that Arcane can write, read and delete in a bucket. Pass a saved destination by name or ID, add
connection flags to try changes to it without saving them, or pass only the flags for a new destination.`,
		Example: `  arcane-cli admin backups s3 test offsite
  arcane-cli admin backups s3 test offsite --bucket arcane2 --secret-access-key -`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			flagNames := []string{"name", "endpoint", "bucket", "region", "access-key-id", "secret-access-key", "prefix", "use-ssl", "force-path-style"}
			connectionFlagsSet := slices.ContainsFunc(flagNames, cmd.Flags().Changed)

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.SecretAccessKey == "-" || (len(args) == 0 && opts.Bucket != "") {
				if secretErr := readS3Secret(cmd, &opts); secretErr != nil {
					return secretErr
				}
			}
			testPath := clitypes.BackupsS3Test()
			var testBody any = opts
			if len(args) == 1 {
				resolved, _, resolveErr := s3DestinationRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
				if resolveErr != nil {
					return resolveErr
				}
				testPath, testBody = clitypes.BackupsS3DestinationAction(resolved.ID, "test"), nil
				if connectionFlagsSet {
					changed := cmd.Flags().Changed
					testBody = types.S3Destination{
						Name:            kit.Ternary(changed("name"), opts.Name, resolved.Name),
						Endpoint:        kit.Ternary(changed("endpoint"), opts.Endpoint, resolved.Endpoint),
						Bucket:          kit.Ternary(changed("bucket"), opts.Bucket, resolved.Bucket),
						Region:          kit.Ternary(changed("region"), opts.Region, resolved.Region),
						AccessKeyID:     kit.Ternary(changed("access-key-id"), opts.AccessKeyID, resolved.AccessKeyID),
						SecretAccessKey: opts.SecretAccessKey,
						Prefix:          kit.Ternary(changed("prefix"), opts.Prefix, resolved.Prefix),
						UseSSL:          kit.Ternary(changed("use-ssl"), opts.UseSSL, resolved.UseSSL),
						ForcePathStyle:  kit.Ternary(changed("force-path-style"), opts.ForcePathStyle, resolved.ForcePathStyle),
					}
				}
			} else if opts.Bucket == "" {
				return errors.New("either a destination name or ID, or connection flags (--name, --bucket, --region, ...) are required")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           testPath,
				Body:           testBody,
				FailureMessage: "failed to test S3 destination",
				Render: func(types.MessageResponse) error {
					output.Success("Connected to the S3 destination")
					return nil
				},
			})
		},
	}
	addS3ConnectionFlags(cmd, &opts)
	return cmd
}

func readS3Secret(cmd *cobra.Command, dest *types.S3Destination) error {
	if dest.SecretAccessKey != "" && dest.SecretAccessKey != "-" {
		return nil
	}
	secret, err := output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Secret access key", "secret-access-key")
	if err != nil {
		return fmt.Errorf("failed to read secret access key: %w", err)
	}
	dest.SecretAccessKey = secret
	return nil
}

func addS3ConnectionFlags(cmd *cobra.Command, opts *types.S3Destination) {
	cmd.Flags().StringVar(&opts.Name, "name", "", "Destination name")
	cmd.Flags().StringVar(&opts.Endpoint, "endpoint", "", "S3 endpoint (empty for AWS S3)")
	cmd.Flags().StringVar(&opts.Bucket, "bucket", "", "Bucket name")
	cmd.Flags().StringVar(&opts.Region, "region", "", "Region (required for AWS S3)")
	cmd.Flags().StringVar(&opts.AccessKeyID, "access-key-id", "", "Access key ID")
	cmd.Flags().StringVar(&opts.SecretAccessKey, "secret-access-key", "", "Secret access key (- prompts for it or reads it from stdin)")
	cmd.Flags().StringVar(&opts.Prefix, "prefix", "", "Object key prefix")
	cmd.Flags().BoolVar(&opts.UseSSL, "use-ssl", true, "Use SSL for the connection")
	cmd.Flags().BoolVar(&opts.ForcePathStyle, "force-path-style", false, "Use path-style bucket addressing")
}

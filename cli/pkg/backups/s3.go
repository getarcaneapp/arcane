package backups

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newS3Cmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "s3",
		Synopsis: "Manage S3 backup destinations",
		Commands: cli.Commands{
			newS3ListCmd(),
			newS3GetCmd(),
			newS3CreateCmd(),
			newS3UpdateCmd(),
			newS3DeleteCmd(),
			newS3TestCmd(),
		},
	}
	return cmd
}

func newS3ListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List S3 backup destinations",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of destinations to show"},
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

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.S3Destination]{
				Resource: "S3 destinations",
				Endpoint: clitypes.BackupsS3(),
				Params:   cmdutil.ListParams{Resource: "s3 destinations", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "BUCKET", "REGION", "ENDPOINT", "SSL", "SECRET"},
				Row: func(dest types.S3Destination) []string {
					return []string{
						dest.ID,
						dest.Name,
						dest.Bucket,
						dest.Region,
						dest.Endpoint,
						strconv.FormatBool(dest.UseSSL),
						kit.Ternary(dest.SecretConfigured, "Set", "Not set"),
					}
				},
			})
		},
	}
	return cmd
}

func newS3GetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "get",
		Synopsis: "Get S3 destination details by name or ID",
		Usage:    "<destination>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "in-use", Usage: "Also report whether the destination is still referenced"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				inUse bool
			}{
				inUse: cmd.Flag[bool]("in-use"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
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

			usage, err := c.DoJSON[types.S3DestinationUsage](cmd.Ctx, http.MethodGet, clitypes.BackupsS3DestinationInUse(resolved.ID), nil)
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
			if usage.InUse {
				output.KeyValue("In Use", "Yes (referenced by backups, policies, or settings)")
			} else {
				output.KeyValue("In Use", "No")
			}
			return nil
		},
	}
	return cmd
}

func printS3Destination(dest types.S3Destination) {
	output.Header("S3 Destination Details")
	output.KeyValue("ID", dest.ID)
	output.KeyValue("Name", dest.Name)
	output.KeyValue("Bucket", dest.Bucket)
	output.KeyValue("Region", dest.Region)
	if dest.Endpoint != "" {
		output.KeyValue("Endpoint", dest.Endpoint)
	}
	if dest.Prefix != "" {
		output.KeyValue("Prefix", dest.Prefix)
	}
	output.KeyValue("Access Key ID", dest.AccessKeyID)
	output.KeyValue("Secret Configured", dest.SecretConfigured)
	output.KeyValue("Use SSL", dest.UseSSL)
	output.KeyValue("Force Path Style", dest.ForcePathStyle)
	output.KeyValue("Created", dest.CreatedAt.Format("2006-01-02 15:04"))
}

func newS3CreateCmd() *cli.Command {
	return &cli.Command{
		Name:     "create",
		Synopsis: "Create an S3 backup destination",
		Flags:    s3ConnectionFlags("name", "bucket", "region", "access-key-id", "secret-access-key"),
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := s3DestinationFromFlags(cmd)
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			dest, err := c.DoJSON[types.S3Destination](cmd.Ctx, http.MethodPost, clitypes.BackupsS3(), opts)
			if err != nil {
				return fmt.Errorf("failed to create S3 destination: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(dest)
			}

			output.Success("S3 destination %s created successfully", dest.Name)
			printS3Destination(dest)
			return nil
		},
	}
}

func newS3UpdateCmd() *cli.Command {
	return &cli.Command{
		Name:     "update",
		Synopsis: "Update an S3 backup destination by name or ID",
		Usage:    "<destination>",
		Flags:    s3ConnectionFlags(),
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := s3DestinationFromFlags(cmd)
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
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
				if cmd.Flags.IsSet(field.flag) {
					req[field.key] = field.value
				}
			}
			if len(req) == 0 {
				return errors.New("no updates provided (set at least one flag)")
			}

			dest, err := c.DoJSON[types.S3Destination](cmd.Ctx, http.MethodPatch, clitypes.BackupsS3Destination(resolved.ID), req)
			if err != nil {
				return fmt.Errorf("failed to update S3 destination: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(dest)
			}

			output.Success("S3 destination %s updated successfully", dest.Name)
			printS3Destination(dest)
			return nil
		},
	}
}

func newS3DeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete an S3 backup destination by name or ID",
		Usage:    "<destination>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Delete without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Ctx, c, cmd.Args[0], !opts.force && cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete S3 destination %s?", resolved.Name),
				Path:           clitypes.BackupsS3Destination(resolved.ID),
				Body:           nil,
				FailureMessage: "failed to delete S3 destination",
				SuccessMessage: fmt.Sprintf("S3 destination %s deleted successfully", resolved.Name),
			})
		},
	}
	return cmd
}

func newS3TestCmd() *cli.Command {
	return &cli.Command{
		Name:     "test",
		Synopsis: "Test an S3 destination connection",
		Usage:    "[destination]",
		Help: `Test a saved S3 destination by name or ID, or an unsaved configuration by
passing the connection flags (--name, --bucket, --region, ...) with no argument.`,
		Flags:  s3ConnectionFlags(),
		Before: cmdutil.MaximumNArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := s3DestinationFromFlags(cmd)
			flagNames := []string{"name", "endpoint", "bucket", "region", "access-key-id", "secret-access-key", "prefix", "use-ssl", "force-path-style"}
			connectionFlagsSet := slices.ContainsFunc(flagNames, cmd.Flags.IsSet)

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			testPath := clitypes.BackupsS3Test()
			var testBody any = opts
			if len(cmd.Args) == 1 {
				if connectionFlagsSet {
					return errors.New("pass either a saved destination name or ID, or the connection flags, not both")
				}
				resolved, _, resolveErr := s3DestinationRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
				if resolveErr != nil {
					return resolveErr
				}
				testPath, testBody = clitypes.BackupsS3DestinationAction(resolved.ID, "test"), nil
			} else if opts.Bucket == "" {
				return errors.New("either a destination name or ID, or connection flags (--name, --bucket, --region, ...) are required")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           testPath,
				Body:           testBody,
				FailureMessage: "failed to test S3 destination",
				Render:         func(types.MessageResponse) error { output.Success("%s", "S3 connection test succeeded"); return nil },
			})
		},
	}
}

// s3ConnectionFlags declares the destination connection flags, marking the named ones required.
func s3ConnectionFlags(required ...string) cli.Flags {
	return cli.Flags{
		cli.Flag[string]{Name: "name", Usage: "Destination name", Required: slices.Contains(required, "name")},
		cli.Flag[string]{Name: "endpoint", Usage: "S3 endpoint (empty for AWS S3)"},
		cli.Flag[string]{Name: "bucket", Usage: "Bucket name", Required: slices.Contains(required, "bucket")},
		cli.Flag[string]{Name: "region", Usage: "Region", Required: slices.Contains(required, "region")},
		cli.Flag[string]{Name: "access-key-id", Usage: "Access key ID", Required: slices.Contains(required, "access-key-id")},
		cli.Flag[string]{Name: "secret-access-key", Usage: "Secret access key", Required: slices.Contains(required, "secret-access-key")},
		cli.Flag[string]{Name: "prefix", Usage: "Object key prefix"},
		cli.Flag[bool]{Name: "use-ssl", Default: true, Usage: "Use SSL for the connection"},
		cli.Flag[bool]{Name: "force-path-style", Usage: "Use path-style bucket addressing"},
	}
}

func s3DestinationFromFlags(cmd *cli.Context) types.S3Destination {
	return types.S3Destination{
		Name:            cmd.Flag[string]("name"),
		Endpoint:        cmd.Flag[string]("endpoint"),
		Bucket:          cmd.Flag[string]("bucket"),
		Region:          cmd.Flag[string]("region"),
		AccessKeyID:     cmd.Flag[string]("access-key-id"),
		SecretAccessKey: cmd.Flag[string]("secret-access-key"),
		Prefix:          cmd.Flag[string]("prefix"),
		UseSSL:          cmd.Flag[bool]("use-ssl"),
		ForcePathStyle:  cmd.Flag[bool]("force-path-style"),
	}
}

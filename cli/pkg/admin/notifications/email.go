package notifications

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var sampleTypes = []string{
	"simple", "image-update", "batch-image-update", "vulnerability-found", "prune-report",
	"auto-heal", "metrics-alert", "risk-alert", "container-event", "deployment-successful", "deployment-failed",
}

func newEmailCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "email",
		Short: "Work with the email template",
		Long: `Work with the email template.

Save a template with ` + "`arcane-cli admin notifications settings set`" + `: put subjectTemplate and bodyTemplate in the config of the email provider.`,
	}
	command.AddCommand(newEmailDefaultCmd(), newEmailPreviewCmd())
	return command
}

func newEmailDefaultCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "default [output-file]",
		Short:        "Print Arcane's own email template",
		Long:         "Print the body of Arcane's own email template, or write it to a file. The subject goes to standard error, so you can pipe the body. Use it as a starting point for your own template.",
		Example:      "  arcane-cli admin notifications email default body.html",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EmailTemplate]{
				Method:         http.MethodGet,
				Path:           clitypes.NotificationsEmailTemplateDefault(),
				FailureMessage: "failed to get the default email template",
				Render: func(data types.EmailTemplate) error {
					if len(args) == 0 || args[0] == "-" {
						_, _ = fmt.Fprintf(output.Stderr(), "Subject: %s\n", data.SubjectTemplate)
						return output.PrintText(data.BodyTemplate + "\n")
					}
					saved, saveErr := cmdutil.SaveBody(cmd, cmdutil.SaveSpec{
						OutputFile:   args[0],
						AbsolutePath: true,
					}, strings.NewReader(data.BodyTemplate), int64(len(data.BodyTemplate)))
					if saveErr != nil {
						return saveErr
					}
					if printErr := cmdutil.PrintSaved(cmd, saved); printErr != nil {
						return printErr
					}
					output.KeyValue("Subject", data.SubjectTemplate)
					return nil
				},
			})
		},
	}
}

func newEmailPreviewCmd() *cobra.Command {
	var opts struct {
		subject string
		body    string
		output  string
		sample  string
	}
	command := &cobra.Command{
		Use:          "preview",
		Short:        "Render an email template with sample data",
		Example:      "  arcane-cli admin notifications email preview --subject '[Arcane] {{.Subject}}' --body-file body.html -o preview.html",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmp.Or(opts.subject, opts.body) == "" {
				return errors.New("pass --subject, --body-file, or both")
			}
			var body []byte
			if opts.body != "" {
				var readErr error
				if body, readErr = cmdutil.ReadInput(cmd, opts.body, "email template"); readErr != nil {
					return readErr
				}
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EmailTemplatePreview]{
				Method: http.MethodPost,
				Path:   clitypes.NotificationsEmailTemplatePreview(),
				Body: types.EmailTemplatePreviewRequest{
					EmailTemplate: types.EmailTemplate{
						SubjectTemplate: opts.subject,
						BodyTemplate:    string(body),
					},
					Type: opts.sample,
				},
				FailureMessage: "failed to render the email template",
				Render: func(data types.EmailTemplatePreview) error {
					if opts.output == "" || opts.output == "-" {
						_, _ = fmt.Fprintf(output.Stderr(), "Subject: %s\n", data.Subject)
						return output.PrintText(data.HTML + "\n")
					}
					saved, saveErr := cmdutil.SaveBody(cmd, cmdutil.SaveSpec{
						OutputFile:   opts.output,
						AbsolutePath: true,
					}, strings.NewReader(data.HTML), int64(len(data.HTML)))
					if saveErr != nil {
						return saveErr
					}
					if printErr := cmdutil.PrintSaved(cmd, saved); printErr != nil {
						return printErr
					}
					output.KeyValue("Subject", data.Subject)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.subject, "subject", "", "Subject template; {{.Subject}} is Arcane's own subject")
	command.Flags().StringVar(&opts.body, "body-file", "", "File with the HTML body template, or - for standard input")
	command.Flags().StringVarP(&opts.output, "output-file", "o", "", "Write the rendered HTML to this file, or - for standard output")
	cmdutil.EnumVarP(command, command.Flags(), &opts.sample, "type", "", "simple", "Notification that fills the preview", sampleTypes...)
	return command
}

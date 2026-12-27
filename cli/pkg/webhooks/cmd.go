package webhooks

import (
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var webhookRef = cmdutil.ResourceRef[types.Webhook, types.Webhook]{
	EnvironmentScoped: true,
	Singular:          "webhook", Plural: "webhooks",
	IDHint: "the webhook ID", ListCmd: "arcane-cli webhooks list",
	GetPath: nil, ListPath: clitypes.Webhooks,
	Matches: func(item types.Webhook, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	Label:        func(item types.Webhook) string { return item.Name + " (" + item.ID + ")" },
	Promote:      func(item types.Webhook) *types.Webhook { return &item },
	IdentifierOf: func(item types.Webhook) string { return item.ID },
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "webhooks",
		Aliases: []string{"webhook", "wh"},
		Short:   "Manage inbound webhooks",
	}
	cmdutil.SetScope(cmdutil.ScopeResource, command)
	command.AddCommand(newListCmd())
	command.AddCommand(newCreateCmd())
	command.AddCommand(newUpdateCmd())
	command.AddCommand(newDeleteCmd())
	command.AddCommand(newTriggerCmd())
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		limitFlag int
		startFlag int
		allFlag   bool
	}
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List webhooks",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Webhook]{
				Resource: "webhooks",
				Endpoint: clitypes.Webhooks(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "webhooks",
					Limit:           opts.limitFlag,
					FallbackDefault: 20,
					Start:           opts.startFlag,
					All:             opts.allFlag,
				},
				Headers: []string{"ID", "NAME", "ACTION", "TARGET", "TOKEN", "ENABLED", "LAST TRIGGERED"},
				Row:     webhookRow,
			})
		},
	}
	command.Flags().IntVarP(&opts.limitFlag, "limit", "n", 20, "Number of webhooks to show")
	command.Flags().IntVar(&opts.startFlag, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.allFlag, "all", "a", false, cmdutil.AllFlagUsage)
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	return command
}

func webhookRow(item types.Webhook) []string {
	lastTriggered := output.Time(kit.FromPtr(item.LastTriggeredAt))
	target := item.TargetType
	if name := targetDescription(item.WebhookTargets, cmp.Or(item.TargetName, item.TargetID)); name != "" {
		target += "/" + name
	}
	return []string{
		item.ID,
		item.Name,
		item.ActionType,
		target,
		item.TokenPrefix,
		kit.Ternary(item.Enabled, "Yes", "No"),
		lastTriggered,
	}
}

func targetDescription(targets types.WebhookTargets, name string) string {
	switch targets.TargetMode {
	case "all":
		name = "all"
	case "repository":
		name = "repository:" + targets.RepositoryID
	case "selected":
		if len(targets.ResourceIDs) > 1 || name == "" {
			name = strings.Join(targets.ResourceIDs, ",")
		}
	}
	if targets.Branch != "" {
		name += " branch=" + targets.Branch
	}
	if targets.ChangedFilesOnly {
		name += " changed-files-only"
	}
	if targets.SkipDisabled {
		name += " skip-disabled"
	}
	return name
}

func addTargetFlags(command *cobra.Command, opts *types.Webhook) {
	flags := command.Flags()
	cmdutil.EnumVarP(command, flags, &opts.TargetMode, "target-mode", "", "", "Project or GitOps scope on this agent", "selected", "all", "repository")
	flags.StringVar(&opts.TargetID, "target-id", "", "Single container, project, GitOps sync, or provider ID")
	flags.StringSliceVar(&opts.ResourceIDs, "resource-ids", nil, "Selected project or GitOps sync IDs (comma-separated or repeated)")
	flags.StringVar(&opts.RepositoryID, "repository-id", "", "Git repository ID for repository mode")
	flags.StringVar(&opts.Branch, "branch", "", "Limit GitOps syncs to this branch (empty for any branch)")
	flags.BoolVar(&opts.ChangedFilesOnly, "changed-files-only", false, "Only sync when managed files change")
	flags.BoolVar(&opts.SkipDisabled, "skip-disabled", false, "Skip GitOps syncs with automatic sync or repository disabled")
	command.MarkFlagsMutuallyExclusive("target-id", "resource-ids", "repository-id")
}

func newCreateCmd() *cobra.Command {
	var opts types.Webhook
	command := &cobra.Command{
		Use:          "create",
		Short:        "Create a webhook",
		Example:      `  arcane-cli webhooks create --name deploy-shop --target project --action redeploy --target-id <project-id>`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.WebhookCreated]{
				Method:         http.MethodPost,
				Path:           clitypes.Webhooks(c.EnvID()),
				FailureMessage: "failed to create webhook",
				Body:           opts,
				Render: func(data types.WebhookCreated) error {
					output.Success("Webhook %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Target Type", data.TargetType)
					output.KeyValue("Action", data.ActionType)
					if target := targetDescription(data.WebhookTargets, data.TargetID); target != "" {
						output.KeyValue("Target", target)
					}
					if data.Token != "" {
						output.Warning("Copy the token now. It will not be shown again.")
						output.KeyValue("Token", data.Token)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, command)
	command.Flags().StringVar(&opts.Name, "name", "", "Webhook name")
	cmdutil.EnumVarP(command, command.Flags(), &opts.TargetType, "target", "", "", "Target type", "container", "project", "updater", "gitops", "provider")
	cmdutil.EnumVarP(command, command.Flags(), &opts.ActionType, "action", "", "", "Action to run", "update", "start", "stop", "restart", "redeploy", "up", "down", "run", "sync", "refresh")
	addTargetFlags(command, &opts)
	_ = command.MarkFlagRequired("name")
	_ = command.MarkFlagRequired("target")
	_ = command.MarkFlagRequired("action")
	return command
}

func newUpdateCmd() *cobra.Command {
	var opts types.Webhook
	command := &cobra.Command{
		Use:          "update <webhook-id>",
		Short:        "Update a webhook",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "enabled", key: "enabled", value: opts.Enabled},
				{flag: "target-mode", key: "targetMode", value: opts.TargetMode},
				{flag: "target-id", key: "targetId", value: opts.TargetID},
				{flag: "resource-ids", key: "resourceIds", value: opts.ResourceIDs},
				{flag: "repository-id", key: "repositoryId", value: opts.RepositoryID},
				{flag: "branch", key: "branch", value: opts.Branch},
				{flag: "changed-files-only", key: "changedFilesOnly", value: opts.ChangedFilesOnly},
				{flag: "skip-disabled", key: "skipDisabled", value: opts.SkipDisabled},
			} {
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}
			if len(body) == 0 {
				return errors.New("no fields to update: specify --enabled or target options")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
				Method:         http.MethodPatch,
				Path:           clitypes.Webhook(c.EnvID(), args[0]),
				Body:           body,
				FailureMessage: "failed to update webhook",
				Render: func(jsontext.Value) error {
					output.Success("Webhook %s updated", args[0])
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(webhookRef, command)
	command.Flags().BoolVar(&opts.Enabled, "enabled", true, "Whether the webhook is active")
	addTargetFlags(command, &opts)
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <webhook-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a webhook",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete webhook %s?", args[0]),
				Path:           clitypes.Webhook(c.EnvID(), args[0]),
				FailureMessage: "failed to delete webhook",
				SuccessMessage: fmt.Sprintf("Webhook %s deleted", args[0]),
			})
		},
	}
	cmdutil.SetResource(webhookRef, command)
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Delete without confirmation")
	return command
}

func newTriggerCmd() *cobra.Command {
	command := &cobra.Command{
		Use:          "trigger <token>",
		Short:        "Trigger a webhook by token",
		Long:         "Trigger a webhook by its token. The token is the sole authentication mechanism; no login is required. The server accepts the trigger and runs the action in the background.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.UnauthClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
				Method:         http.MethodPost,
				Path:           clitypes.WebhookTrigger(args[0]),
				FailureMessage: "failed to trigger webhook",
				Render: func(jsontext.Value) error {
					output.Success("Webhook trigger accepted; the action is running in the background")
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

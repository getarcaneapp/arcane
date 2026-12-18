package webhooks

import (
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var webhookRef = cmdutil.ResourceRef[types.Webhook, types.Webhook]{
	EnvironmentScoped: true,
	Singular:          "webhook", Plural: "webhooks",
	IDHint: "the identifier", ListCmd: "arcane-cli webhooks list",
	GetPath: nil, ListPath: clitypes.Webhooks,
	Matches: func(item types.Webhook, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	Label:        func(item types.Webhook) string { return item.Name + " (" + item.ID + ")" },
	Promote:      func(item types.Webhook) *types.Webhook { return &item },
	IdentifierOf: func(item types.Webhook) string { return item.ID },
}

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "webhooks",
		Aliases:  []string{"webhook", "wh"},
		Synopsis: "Manage inbound webhooks",
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
			newTriggerCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, command)
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List webhooks",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of webhooks to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limitFlag int
				startFlag int
				allFlag   bool
			}{
				limitFlag: cmd.Flag[int]("limit"),
				startFlag: cmd.Flag[int]("start"),
				allFlag:   cmd.Flag[bool]("all"),
			}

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
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	return command
}

func webhookRow(item types.Webhook) []string {
	lastTriggered := "-"
	if item.LastTriggeredAt != nil {
		lastTriggered = item.LastTriggeredAt.Format(time.RFC3339)
	}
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

func targetFlags() cli.Flags {
	return cli.Flags{
		cmdutil.Enum(cli.Flag[string]{Name: "target-mode", Usage: "Project or GitOps scope on this agent"}, "selected", "all", "repository"),
		cli.Flag[string]{Name: "target-id", Usage: "Single container, project, GitOps sync, or provider ID"},
		cli.Flag[[]string]{Name: "resource-ids", Usage: "Selected project or GitOps sync IDs (comma-separated or repeated)"},
		cli.Flag[string]{Name: "repository-id", Usage: "Git repository ID for repository mode"},
		cli.Flag[string]{Name: "branch", Usage: "Limit GitOps syncs to this branch (empty for any branch)"},
		cli.Flag[bool]{Name: "changed-files-only", Usage: "Only sync when managed files change"},
		cli.Flag[bool]{Name: "skip-disabled", Usage: "Skip GitOps syncs with automatic sync or repository disabled"},
	}
}

func webhookFromFlags(cmd *cli.Context) types.Webhook {
	return types.Webhook{
		Name:       cmd.Flag[string]("name"),
		TargetType: cmd.Flag[string]("target"),
		ActionType: cmd.Flag[string]("action"),
		TargetID:   cmd.Flag[string]("target-id"),
		WebhookTargets: types.WebhookTargets{ //exhaustruct:enforce
			TargetMode:       cmd.Flag[string]("target-mode"),
			RepositoryID:     cmd.Flag[string]("repository-id"),
			Branch:           cmd.Flag[string]("branch"),
			ResourceIDs:      cmdutil.CommaValues(cmd.Flag[[]string]("resource-ids")),
			ChangedFilesOnly: cmd.Flag[bool]("changed-files-only"),
			SkipDisabled:     cmd.Flag[bool]("skip-disabled"),
		},
		Enabled: cmd.Flag[bool]("enabled"),
	}
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create a webhook",
		Flags: append(cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Webhook name", Required: true},
			cmdutil.Enum(cli.Flag[string]{Name: "target", Usage: "Target type", Required: true}, "container", "project", "updater", "gitops", "provider"),
			cmdutil.Enum(cli.Flag[string]{Name: "action", Usage: "Action to run", Required: true}, "update", "start", "stop", "restart", "redeploy", "up", "down", "run", "sync", "refresh"),
		}, targetFlags()...),
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			return cmdutil.ExclusiveFlags(cmd, "target-id", "resource-ids", "repository-id")
		},
		Run: func(cmd *cli.Context) error {
			opts := webhookFromFlags(cmd)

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
					output.Success("Webhook %s created successfully", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Target Type", data.TargetType)
					output.KeyValue("Action", data.ActionType)
					if target := targetDescription(data.WebhookTargets, data.TargetID); target != "" {
						output.KeyValue("Target", target)
					}
					if data.Token != "" {
						output.Warning("Store this token securely — it will not be shown again")
						output.KeyValue("Token", data.Token)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, command)
	return command
}

func newUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update a webhook",
		Usage:    "<webhook-id>",
		Flags: append(cli.Flags{
			cli.Flag[bool]{Name: "enabled", Default: true, Usage: "Whether the webhook is active"},
		}, targetFlags()...),
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.ExactArgs(1)(cmd); err != nil {
				return err
			}
			return cmdutil.ExclusiveFlags(cmd, "target-id", "resource-ids", "repository-id")
		},
		Run: func(cmd *cli.Context) error {
			opts := webhookFromFlags(cmd)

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
				if cmd.Flags.IsSet(field.flag) {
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
				Path:           clitypes.Webhook(c.EnvID(), cmd.Args[0]),
				Body:           body,
				FailureMessage: "failed to update webhook",
				Render: func(jsontext.Value) error {
					output.Success("Webhook %s updated", cmd.Args[0])
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(webhookRef, command)
	return command
}

func newDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a webhook",
		Usage:    "<webhook-id>",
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
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete webhook %s?", cmd.Args[0]),
				Path:           clitypes.Webhook(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to delete webhook",
				SuccessMessage: fmt.Sprintf("Webhook %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(webhookRef, command)
	return command
}

func newTriggerCmd() *cli.Command {
	command := &cli.Command{
		Name:     "trigger",
		Synopsis: "Trigger a webhook by token",
		Usage:    "<token>",
		Help:     "Trigger a webhook by its token. The token is the sole authentication mechanism; no login is required. The server accepts the trigger and runs the action in the background.",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.UnauthClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
				Method:         http.MethodPost,
				Path:           clitypes.WebhookTrigger(cmd.Args[0]),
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

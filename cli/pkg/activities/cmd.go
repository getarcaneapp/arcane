package activities

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var activityRef = cmdutil.ResourceRef[types.ActivityDetail, types.Activity]{
	EnvironmentScoped: true,
	Singular:          "activity", Plural: "activities",
	IDHint: "the identifier", ListCmd: "arcane-cli activities list",
	GetPath: clitypes.Activity, ListPath: clitypes.Activities,
	Matches: func(item types.Activity, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	IdentifierOf: func(item types.ActivityDetail) string { return item.Activity.ID },
	Label:        func(item types.Activity) string { return item.ID },
	Promote:      func(item types.Activity) *types.ActivityDetail { return &types.ActivityDetail{Activity: item} },
}

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "activities",
		Aliases:  []string{"activity", "act"},
		Synopsis: "Track background activities",
		Commands: cli.Commands{
			newListCmd(),
			newGetCmd(),
			newCancelCmd(),
			newClearCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List background activities",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 50, Usage: "Number of activities to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cmdutil.Enum(cli.Flag[types.ActivityStatus]{Name: "status", Usage: "Filter by status"},
				types.ActivityStatusQueued, types.ActivityStatusRunning, types.ActivityStatusSuccess, types.ActivityStatusFailed,
				types.ActivityStatusCancelled,
			),
			cmdutil.Enum(cli.Flag[types.ActivityType]{Name: "type", Usage: "Filter by activity type"},
				types.ActivityTypeJobRun, types.ActivityTypeImagePull, types.ActivityTypeImageBuild, types.ActivityTypeImageUpdateCheck,
				types.ActivityTypeProjectPull, types.ActivityTypeProjectBuild, types.ActivityTypeProjectDeploy, types.ActivityTypeProjectRedeploy,
				types.ActivityTypeProjectDown, types.ActivityTypeProjectRestart, types.ActivityTypeProjectDestroy, types.ActivityTypeContainerStart,
				types.ActivityTypeContainerStop, types.ActivityTypeContainerRestart, types.ActivityTypeContainerRedeploy,
				types.ActivityTypeContainerEdit, types.ActivityTypeContainerDelete, types.ActivityTypeContainerKill, types.ActivityTypeContainerPause,
				types.ActivityTypeContainerUnpause, types.ActivityTypeVulnerabilityScan, types.ActivityTypeImagePatch, types.ActivityTypeAutoUpdate,
				types.ActivityTypeSystemPrune, types.ActivityTypeResourceAction,
			),
			cli.Flag[string]{Name: "resource-type", Usage: "Filter by resource type"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				status       types.ActivityStatus
				activityType types.ActivityType
				resourceType string
				limit        int
				start        int
				all          bool
			}{
				limit:        cmd.Flag[int]("limit"),
				start:        cmd.Flag[int]("start"),
				all:          cmd.Flag[bool]("all"),
				status:       cmd.Flag[types.ActivityStatus]("status"),
				activityType: cmd.Flag[types.ActivityType]("type"),
				resourceType: cmd.Flag[string]("resource-type"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.status != "" {
				query.Set("status", string(opts.status))
			}
			if opts.activityType != "" {
				query.Set("type", string(opts.activityType))
			}
			if opts.resourceType != "" {
				query.Set("resourceType", opts.resourceType)
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Activity]{
				Resource: "activities",
				Endpoint: clitypes.Activities(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "activities", Limit: opts.limit, FallbackDefault: 50, Start: opts.start, All: opts.all},
				Query:    query,
				Headers:  []string{"ID", "TYPE", "STATUS", "RESOURCE", "STARTED", "PROGRESS", "MESSAGE"},
				Row: func(item types.Activity) []string {
					resource := resourceLabel(item)
					progress := "-"
					if item.Progress != nil {
						progress = strconv.Itoa(*item.Progress) + "%"
					}
					return []string{
						item.ID,
						string(item.Type),
						string(item.Status),
						resource,
						item.StartedAt.Format(time.RFC3339),
						progress,
						cmp.Or(item.LatestMessage, item.Step, kit.FromPtr(item.Error)),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newGetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "get",
		Synopsis: "Get background activity details",
		Usage:    "<activity-id>",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "messages", Default: 500, Usage: "Maximum output messages to return"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				messages int
			}{
				messages: cmd.Flag[int]("messages"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := cmdutil.AppendQuery(
				clitypes.Activity(c.EnvID(), cmd.Args[0]),
				url.Values{"limit": []string{strconv.Itoa(opts.messages)}},
			)
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ActivityDetail]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to get activity",
				Render: func(data types.ActivityDetail) error {
					item := data.Activity
					output.Header("Activity Details")
					output.KeyValue("ID", item.ID)
					output.KeyValue("Type", string(item.Type))
					output.KeyValue("Status", string(item.Status))
					resource := resourceLabel(item)
					if resource != "" {
						output.KeyValue("Resource", resource)
					}
					if item.Progress != nil {
						output.KeyValue("Progress", strconv.Itoa(*item.Progress)+"%")
					}
					if item.Step != "" {
						output.KeyValue("Step", item.Step)
					}
					if item.StartedBy != nil {
						output.KeyValue("Started By", cmp.Or(item.StartedBy.DisplayName, item.StartedBy.Username))
					}
					output.KeyValue("Started", item.StartedAt.Format(time.RFC3339))
					if item.EndedAt != nil {
						output.KeyValue("Ended", item.EndedAt.Format(time.RFC3339))
					}
					if item.DurationMs != nil {
						output.KeyValue("Duration", (time.Duration(*item.DurationMs) * time.Millisecond).String())
					}
					if kit.FromPtr(item.Error) != "" {
						output.KeyValue("Error", *item.Error)
					}

					if len(data.Messages) > 0 {
						output.Header("Messages")
						for _, msg := range data.Messages {
							_, _ = fmt.Fprintf(output.Stdout(), "%s [%s] %s\n", msg.CreatedAt.Format(time.RFC3339), msg.Level, msg.Message)
						}
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(activityRef, cmd)
	return cmd
}

func newCancelCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "cancel",
		Synopsis: "Cancel a running background activity",
		Usage:    "<activity-id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Cancel without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Are you sure you want to cancel activity %s?", cmd.Args[0]), Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Activity]{
				Method:         http.MethodPost,
				Path:           clitypes.ActivityAction(c.EnvID(), cmd.Args[0], "cancel"),
				FailureMessage: "failed to cancel activity",
				Render: func(data types.Activity) error {
					output.Success("Cancellation requested for activity %s (status: %s)", data.ID, data.Status)
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(activityRef, cmd)
	return cmd
}

func newClearCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "clear",
		Synopsis: "Clear finished activity history",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Clear without confirmation"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to clear the finished activity history?", Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ActivityClearHistoryResult]{
				Method:         http.MethodDelete,
				Path:           clitypes.ActivitiesHistory(c.EnvID()),
				FailureMessage: "failed to clear activity history",
				Render: func(data types.ActivityClearHistoryResult) error {
					output.Success("Cleared %d finished activities", data.Deleted)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func resourceLabel(item types.Activity) string {
	resource := cmp.Or(kit.FromPtr(item.ResourceName), kit.FromPtr(item.ResourceID))
	resourceType := kit.FromPtr(item.ResourceType)
	switch {
	case resourceType == "":
		return resource
	case resource == "":
		return resourceType
	default:
		return resourceType + "/" + resource
	}
}

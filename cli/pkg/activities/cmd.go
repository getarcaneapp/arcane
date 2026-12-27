package activities

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var activityRef = cmdutil.ResourceRef[types.ActivityDetail, types.Activity]{
	EnvironmentScoped: true,
	Singular:          "activity", Plural: "activities",
	IDHint: "the activity ID", ListCmd: "arcane-cli activities list",
	GetPath: clitypes.Activity, ListPath: clitypes.Activities,
	Matches: func(item types.Activity, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	IdentifierOf: func(item types.ActivityDetail) string { return item.Activity.ID },
	Label:        func(item types.Activity) string { return item.ID },
	Promote:      func(item types.Activity) *types.ActivityDetail { return &types.ActivityDetail{Activity: item} },
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "activities",
		Aliases: []string{"activity", "act"},
		Short:   "Track background activities",
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	cmd.AddCommand(newListCmd(), newGetCmd(), newCancelCmd(), newClearCmd(), newWatchCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		search       string
		sort         string
		order        string
		status       types.ActivityStatus
		activityType types.ActivityType
		resourceType string
		limit        int
		start        int
		all          bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List background activities",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.search != "" {
				query.Set("search", opts.search)
			}
			if opts.sort != "" {
				query.Set("sort", opts.sort)
			}
			if opts.order != "" {
				query.Set("order", opts.order)
			}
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
					progress := ""
					if item.Progress != nil {
						progress = strconv.Itoa(*item.Progress) + "%"
					}
					return []string{
						item.ID,
						strings.ReplaceAll(string(item.Type), "_", " "),
						string(item.Status),
						resource,
						output.Time(item.StartedAt),
						progress,
						cmp.Or(item.LatestMessage, item.Step, kit.FromPtr(item.Error)),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 50, "Number of activities to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.status, "status", "", "", "Filter by status",
		types.ActivityStatusQueued, types.ActivityStatusRunning, types.ActivityStatusSuccess, types.ActivityStatusFailed, types.ActivityStatusCancelled)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.activityType, "type", "", "", "Only show activities of this type",
		types.ActivityTypeJobRun, types.ActivityTypeImagePull, types.ActivityTypeImageBuild, types.ActivityTypeImageUpdateCheck,
		types.ActivityTypeProjectPull, types.ActivityTypeProjectBuild, types.ActivityTypeProjectDeploy, types.ActivityTypeProjectRedeploy,
		types.ActivityTypeProjectDown, types.ActivityTypeProjectRestart, types.ActivityTypeProjectDestroy, types.ActivityTypeProjectJobRun, types.ActivityTypeContainerStart,
		types.ActivityTypeContainerStop, types.ActivityTypeContainerRestart, types.ActivityTypeContainerRedeploy, types.ActivityTypeContainerEdit,
		types.ActivityTypeContainerDelete, types.ActivityTypeContainerKill, types.ActivityTypeContainerPause, types.ActivityTypeContainerUnpause,
		types.ActivityTypeVulnerabilityScan, types.ActivityTypeImagePatch, types.ActivityTypeAutoUpdate, types.ActivityTypeSystemPrune,
		types.ActivityTypeResourceAction)
	cmd.Flags().StringVar(&opts.resourceType, "resource-type", "", "Only show activities of this kind of resource")
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show activities whose type, resource, message or error contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "startedAt", "endedAt", "durationMs", "type", "status", "resourceType", "resourceName")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	return cmd
}

func newGetCmd() *cobra.Command {
	var opts struct {
		messages int
	}
	cmd := &cobra.Command{
		Use:          "get <activity-id>",
		Short:        "Get background activity details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := cmdutil.AppendQuery(
				clitypes.Activity(c.EnvID(), args[0]),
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
					output.KeyValue("Type", strings.ReplaceAll(string(item.Type), "_", " "))
					output.KeyValue("Status", string(item.Status))
					output.KeyValue("Resource", resourceLabel(item))
					if item.Progress != nil {
						output.KeyValue("Progress", strconv.Itoa(*item.Progress)+"%")
					}
					output.KeyValue("Step", item.Step)
					if by := item.StartedBy; by != nil {
						if by.Username == by.UserID {
							if user, userErr := c.GetJSON[types.User](cmd.Context(), clitypes.User(by.UserID)); userErr == nil {
								by.DisplayName, by.Username = kit.FromPtr(user.Data.DisplayName), user.Data.Username
							}
						}
						output.KeyValue("Started By", cmp.Or(by.DisplayName, by.Username))
					}
					output.KeyValue("Started", item.StartedAt)
					output.KeyValue("Ended", item.EndedAt)
					if item.DurationMs != nil {
						output.KeyValue("Duration", output.Duration(time.Duration(*item.DurationMs)*time.Millisecond))
					}
					output.KeyValue("Error", kit.FromPtr(item.Error))

					if len(data.Messages) > 0 {
						output.Header("Messages")
						for _, msg := range data.Messages {
							if printErr := output.PrintText(fmt.Sprintf("  %s [%s] %s\n", output.Time(msg.CreatedAt), msg.Level, msg.Message)); printErr != nil {
								return printErr
							}
						}
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(activityRef, cmd)
	cmd.Flags().IntVar(&opts.messages, "messages", 500, "Maximum output messages to return")
	return cmd
}

func newCancelCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "cancel <activity-id>",
		Short:        "Cancel a running background activity",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Are you sure you want to cancel activity %s?", args[0]), Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Activity]{
				Method:         http.MethodPost,
				Path:           clitypes.ActivityAction(c.EnvID(), args[0], "cancel"),
				FailureMessage: "failed to cancel activity",
				Render: func(data types.Activity) error {
					output.Success("Cancellation requested for activity %s (status: %s)", data.ID, data.Status)
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(activityRef, cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newClearCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "clear",
		Short:        "Clear finished activity history",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
					output.Success("Cleared %s", output.Count(int(data.Deleted), "finished activities"))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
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

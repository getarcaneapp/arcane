package projects

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newRevisionsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "revisions",
		Aliases: []string{"revision", "history"},
		Short:   "Work with earlier versions of a project's Compose files",
		Long:    "Arcane keeps the previous Compose files each time they are changed. List them, look at one, or put one back.",
	}
	cmd.AddCommand(
		newRevisionsListCmd(),
		newRevisionsGetCmd(),
		newRevisionsRestoreCmd(),
	)
	return cmd
}

func newRevisionsListCmd() *cobra.Command {
	var opts struct {
		limit int
		start int
		all   bool
	}
	cmd := &cobra.Command{
		Use:          "list <project-id|name>",
		Aliases:      []string{"ls"},
		Short:        "List earlier versions of a project's Compose files, newest first",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ProjectRevision]{
				Resource: "revisions",
				Endpoint: clitypes.ProjectRevisions(c.EnvID(), project.ID),
				Params: cmdutil.ListParams{
					Resource:        "revisions",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"ID", "REPLACED", "BY", "REASON"},
				Row: func(revision types.ProjectRevision) []string {
					return []string{
						revision.ID[:min(len(revision.ID), 8)],
						revision.CreatedAt.Format(time.RFC3339),
						revision.CreatedBy,
						revisionReason(revision.Source),
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of revisions to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newRevisionsGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <project-id|name> <revision-id>",
		Short:        "Show an earlier version of a project's Compose files",
		Example:      `  arcane-cli projects revisions get demo 1f0c2a9b`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			revisionID, err := resolveListedID(cmd, c, clitypes.ProjectRevisions(c.EnvID(), project.ID), args[1])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectRevisionDetail]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectRevision(c.EnvID(), project.ID, revisionID),
				FailureMessage: "failed to get project revision",
				Render: func(data types.ProjectRevisionDetail) error {
					output.Header("Project Revision")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Project", project.Name)
					output.KeyValue("Replaced", data.CreatedAt.Format(time.RFC3339))
					output.KeyValue("By", data.CreatedBy)
					output.KeyValue("Reason", revisionReason(data.Source))
					output.KeyValue("Can Be Restored", kit.Ternary(data.RestoreSupported, "Yes", "No"))
					output.Header("%s", data.ComposeFileName)
					if printErr := output.PrintText(strings.TrimRight(data.ComposeContent, "\n") + "\n"); printErr != nil {
						return printErr
					}
					if data.OverrideContent == nil {
						return nil
					}
					output.Header("%s", kit.FromPtr(data.OverrideFileName))
					return output.PrintText(strings.TrimRight(*data.OverrideContent, "\n") + "\n")
				},
			})
		},
	}
}

func newRevisionsRestoreCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "restore <project-id|name> <revision-id>",
		Short:        "Put back an earlier version of a project's Compose files",
		Long:         "Replace a project's Compose files with an earlier version. The current files are kept as a new revision. Running containers change at the next deploy.",
		Example:      `  arcane-cli projects revisions restore demo 1f0c2a9b`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			revisionID, err := resolveListedID(cmd, c, clitypes.ProjectRevisions(c.EnvID(), project.ID), args[1])
			if err != nil {
				return err
			}
			revision, err := c.GetJSON[types.ProjectRevisionDetail](cmd.Context(), clitypes.ProjectRevision(c.EnvID(), project.ID, revisionID))
			if err != nil {
				return fmt.Errorf("failed to get project revision: %w", err)
			}
			if !revision.Data.RestoreSupported {
				return errors.New("this revision cannot be restored: the project is archived, managed by Git, or now uses other Compose files")
			}
			current, err := c.GetJSON[struct {
				ComposeContent   string `json:"composeContent"`
				ComposeHash      string `json:"composeHash"`
				OverrideContent  string `json:"overrideContent"`
				OverrideFileName string `json:"overrideFileName"`
			}](cmd.Context(), clitypes.ProjectCompose(c.EnvID(), project.ID))
			if err != nil {
				return fmt.Errorf("failed to get the current Compose files: %w", err)
			}
			if current.Data.ComposeContent == revision.Data.ComposeContent &&
				current.Data.OverrideContent == kit.FromPtr(revision.Data.OverrideContent) &&
				current.Data.OverrideFileName == kit.FromPtr(revision.Data.OverrideFileName) {
				return fmt.Errorf("project %s already has the Compose files of this revision", project.Name)
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Replace the Compose files of project %s with revision %s?", project.Name, revisionID),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.CreateProjectResponse]{
				Method: http.MethodPatch,
				Path:   clitypes.Project(c.EnvID(), project.ID),
				Body: map[string]any{
					"composeContent":      revision.Data.ComposeContent,
					"overrideContent":     revision.Data.OverrideContent,
					"expectedComposeHash": current.Data.ComposeHash,
					"restoreRevisionId":   revisionID,
					"removeOverride":      current.Data.OverrideFileName != "" && revision.Data.OverrideFileName == nil,
				},
				FailureMessage: "failed to restore project revision",
				Render: func(types.CreateProjectResponse) error {
					output.Success("Compose files of project %s restored", project.Name)
					output.Info("Apply them with `arcane-cli projects up %s`", project.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func revisionReason(source string) string {
	switch source {
	case "manual":
		return "edited"
	case "image_update":
		return "image update"
	case "restore":
		return "revision restored"
	}
	return source
}

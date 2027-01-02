package projects

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type projectServices struct {
	RuntimeServices []struct {
		Health        *string  `json:"health"`
		Name          string   `json:"name"`
		Image         string   `json:"image"`
		Status        string   `json:"status"`
		ContainerName string   `json:"containerName"`
		Ports         []string `json:"ports"`
	} `json:"runtimeServices"`
}

func newComposeCmd() *cobra.Command {
	var override, env bool
	cmd := &cobra.Command{
		Use:   "compose <project-id|name>",
		Short: "Print a project's Compose file",
		Long:  "Print a project's Compose file, its override file, or its .env file. --json also has the included files and the resolved services.",
		Example: `  arcane-cli projects compose demo > compose.yaml
  arcane-cli projects compose demo --env`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectEdit]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectCompose(c.EnvID(), project.ID),
				FailureMessage: "failed to get the Compose file",
				Render: func(data types.ProjectEdit) error {
					content, name := data.ComposeContent, "Compose file"
					switch {
					case override:
						content, name = data.OverrideContent, "Compose override file"
					case env:
						content, name = data.EnvContent, ".env file"
					}
					if content == nil {
						return fmt.Errorf("project %s has no %s", project.Name, name)
					}
					return output.PrintText(*content)
				},
			})
		},
	}
	cmd.Flags().BoolVar(&override, "override", false, "Print the Compose override file")
	cmd.Flags().BoolVar(&env, "env", false, "Print the .env file")
	cmd.MarkFlagsMutuallyExclusive("override", "env")
	return cmd
}

func newServicesCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "services <project-id|name>",
		Short:        "List a project's services and their containers",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[projectServices]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectRuntime(c.EnvID(), project.ID),
				FailureMessage: "failed to list project services",
				Render: func(data projectServices) error {
					if len(data.RuntimeServices) == 0 {
						output.Info("Project %s has no services", project.Name)
						return nil
					}
					rows := make([][]string, len(data.RuntimeServices))
					for i, service := range data.RuntimeServices {
						status := service.Status
						if health := kit.FromPtr(service.Health); health != "" {
							status += " (" + health + ")"
						}
						rows[i] = []string{
							service.Name,
							status,
							service.Image,
							cmp.Or(service.ContainerName, "not created"),
							strings.Join(slices.Compact(slices.Sorted(slices.Values(service.Ports))), ", "),
						}
					}
					return output.Table([]string{"SERVICE", "STATUS", "IMAGE", "CONTAINER", "PORTS"}, rows)
				},
			})
		},
	}
}

func newJobsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "jobs <project-id|name>",
		Short:        "List a project's Compose jobs",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			compose, err := c.GetJSON[struct {
				Jobs []types.ProjectJob `json:"jobs"`
			}](cmd.Context(), clitypes.ProjectCompose(c.EnvID(), project.ID))
			if err != nil {
				return fmt.Errorf("failed to list project jobs: %w", err)
			}
			jobs := compose.Data.Jobs
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(jobs)
			}
			if len(jobs) == 0 {
				output.Info("Project %s has no Compose jobs", project.Name)
				return nil
			}
			rows := make([][]string, len(jobs))
			for i, job := range jobs {
				schedules := make([]string, len(job.Schedules))
				for j, schedule := range job.Schedules {
					schedules[j] = strings.TrimSpace(schedule.Cron + " " + schedule.Timezone)
				}
				runnable := kit.Ternary(job.ManualAllowed, "Yes", "No")
				if job.Disabled {
					runnable = "No (inactive profile)"
				}
				rows[i] = []string{
					job.Name,
					job.Image,
					cmp.Or(strings.Join(schedules, ", "), "none"),
					runnable,
				}
			}
			return output.Table([]string{"JOB", "IMAGE", "SCHEDULE", "CAN RUN NOW"}, rows)
		},
	}
}

func newDirectoriesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "directories",
		Aliases:      []string{"dirs"},
		Short:        "List the directories projects are stored in",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ProjectsDirectoryStatus]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectsDirectories(c.EnvID()),
				FailureMessage: "failed to list projects directories",
				Render: func(data []types.ProjectsDirectoryStatus) error {
					rows := make([][]string, len(data))
					for i, directory := range data {
						status := "available"
						switch {
						case directory.Error != "":
							status = directory.Error
						case !directory.Enabled:
							status = "disabled"
						case !directory.Exists:
							status = "missing"
						case directory.NotMounted:
							status = "not mounted into the Arcane container"
						}
						rows[i] = []string{
							directory.ContainerPath,
							directory.Path,
							kit.Ternary(directory.Primary, "Yes", "No"),
							status,
						}
					}
					return cmdutil.PrintTable(cmd, []string{"PATH", "CONFIGURED AS", "PRIMARY", "STATUS"}, rows)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newReferencesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "references",
		Aliases:      []string{"refs"},
		Short:        "List only the names and IDs of all projects, including archived ones",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ProjectReference]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectsReferences(c.EnvID()),
				FailureMessage: "failed to list project names",
				Render: func(data []types.ProjectReference) error {
					rows := make([][]string, len(data))
					for i, project := range data {
						rows[i] = []string{project.Name, project.ID}
					}
					return cmdutil.PrintTable(cmd, []string{"NAME", "ID"}, rows, cmdutil.TableSummary{Resource: "projects", Total: int64(len(data))})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newUpdatesGetCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:          "get <project-id|name>",
		Short:        "Show which of a project's images have updates",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			if check {
				c.SetTimeout(30 * time.Minute)
				if _, checkErr := c.PostJSON[types.ProjectUpdateInfo](cmd.Context(), clitypes.UpdaterProjectCheck(c.EnvID(), project.ID), struct{}{}); checkErr != nil {
					return fmt.Errorf("failed to check project updates: %w", checkErr)
				}
			}

			updates, err := c.GetJSON[struct {
				UpdateInfo *types.ProjectUpdateInfo `json:"updateInfo"`
			}](cmd.Context(), clitypes.ProjectUpdates(c.EnvID(), project.ID))
			if err != nil {
				return fmt.Errorf("failed to get project updates: %w", err)
			}
			info := updates.Data.UpdateInfo
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(info)
			}
			if info == nil || info.CheckedImageCount == 0 && info.ErrorCount == 0 {
				output.Info("The images of project %s have not been checked yet; run `arcane-cli projects updates get %s --check`", project.Name, project.Name)
				return nil
			}
			return renderUpdateInfo(project.Name, *info)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "Ask the registries for new images first")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func renderUpdateInfo(name string, info types.ProjectUpdateInfo) error {
	rows := make([][]string, 0, len(info.ServiceUpdates))
	for _, service := range slices.Sorted(maps.Keys(info.ServiceUpdates)) {
		update := info.ServiceUpdates[service]
		status, current, latest, checked := "not checked", "", "", ""
		if image := update.UpdateInfo; image != nil {
			current, latest, checked = image.CurrentVersion, image.LatestVersion, image.CheckTime.Format(time.RFC3339)
			status = kit.Ternary(image.HasUpdate, "update available", kit.Ternary(image.Skipped, "skipped", "up to date"))
			if reason := cmp.Or(image.Error, image.BlockedReason); reason != "" {
				status = reason
			}
		}
		rows = append(rows, []string{service, update.ImageRef, status, current, latest, checked})
	}
	if err := output.Table([]string{"SERVICE", "IMAGE", "STATUS", "CURRENT", "LATEST", "CHECKED"}, rows); err != nil {
		return err
	}
	if info.HasUpdate {
		output.Info("Update the project with `arcane-cli projects upgrade %s`", name)
	}
	return nil
}

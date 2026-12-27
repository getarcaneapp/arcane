package agents

import (
	"cmp"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "agents",
		Aliases:     []string{"agent"},
		Short:       "Manage agents",
	}
	command.AddCommand(newListCmd())
	command.AddCommand(newGetCmd())
	command.AddCommand(newTestCmd())
	command.AddCommand(newTunnelCmd())
	command.AddCommand(newDeleteCmd())
	command.AddCommand(newUpdateCmd())
	command.AddCommand(newVersionCmd())
	command.AddCommand(newCreateCmd())
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		limit int
		start int
		all   bool
	}
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List agents",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Environment]{
				Resource: "agents",
				Endpoint: clitypes.Environments(),
				Params:   cmdutil.ListParams{Resource: "agents", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "API URL", "STATUS", "ENABLED"},
				Row: func(env types.Environment) []string {
					return []string{
						env.ID,
						env.Name,
						env.ApiUrl,
						env.Status,
						kit.Ternary(env.Enabled, "Yes", "No"),
					}
				},
			})
		},
	}
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of agents to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete agent %s?", args[0]),
				Path:           clitypes.Environment(args[0]),
				FailureMessage: "failed to delete agent",
				SuccessMessage: fmt.Sprintf("Agent %s deleted", args[0]),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <id>",
		Short:        "Get agent details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodGet,
				Path:           clitypes.Environment(args[0]),
				FailureMessage: "failed to get agent",
				Body:           nil,
				Render: func(data types.Environment) error {
					output.Header("Agent Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("API URL", data.ApiUrl)
					output.KeyValue("Status", data.Status)
					output.KeyValue("Enabled", data.Enabled)
					return nil
				},
			})
		},
	}
}

func newTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "test <id>",
		Short:        "Test agent connection",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentTest]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentTest(args[0]),
				FailureMessage: "failed to test agent",
				Render: func(data types.EnvironmentTest) error {
					message := cmp.Or(kit.FromPtr(data.Message), "Agent "+args[0]+" is "+data.Status)
					if data.Status != "online" {
						output.Warning("%s", message)
						return nil
					}
					output.Success("%s", message)
					return nil
				},
			})
		},
	}
}

func newTunnelCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "tunnel",
		Short: "Manage agent tunnels",
	}
	command.AddCommand(newTunnelRestartCmd())
	return command
}

func newTunnelRestartCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "restart <id>",
		Short:        "Restart the tunnel to an agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentTunnelRestart]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentTunnelRestart(args[0]),
				FailureMessage: "failed to restart agent tunnel",
				Render: func(data types.EnvironmentTunnelRestart) error {
					if !data.Reconnected {
						output.Warning("Tunnel of agent %s closed. The agent has not reconnected yet.", args[0])
						return nil
					}
					output.Success("Tunnel of agent %s reconnected", args[0])
					output.KeyValue("Session ID", data.SessionID)
					return nil
				},
			})
		},
	}
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		name    string
		enabled bool
	}
	command := &cobra.Command{
		Use:          "update <id>",
		Short:        "Update agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			req := map[string]any{}
			if cmd.Flags().Changed("name") {
				req["name"] = opts.name
			}
			if cmd.Flags().Changed("enabled") {
				req["enabled"] = opts.enabled
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodPatch,
				Path:           clitypes.Environment(args[0]),
				FailureMessage: "failed to update agent",
				Body:           req,
				Render: func(data types.Environment) error {
					output.Success("Agent %s updated", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("API URL", data.ApiUrl)
					output.KeyValue("Enabled", data.Enabled)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "Agent name")
	command.Flags().BoolVar(&opts.enabled, "enabled", false, "Enable agent")
	return command
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		name    string
		enabled bool
	}
	command := &cobra.Command{
		Use:          "create",
		Short:        "Create an agent and print how to start it",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodPost,
				Path:           clitypes.Environments(),
				FailureMessage: "failed to create agent",
				Body: map[string]any{
					"name":    opts.name,
					"enabled": opts.enabled,
				},
				Render: func(data types.Environment) error {
					output.Success("Agent %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("API URL", data.ApiUrl)
					output.KeyValue("Enabled", data.Enabled)

					snippets, snippetsErr := c.PostJSON[types.DeploymentSnippet](cmd.Context(), clitypes.EnvironmentDeployment(data.ID), nil)
					if snippetsErr != nil {
						return fmt.Errorf("failed to create deployment snippets: %w", snippetsErr)
					}
					output.Warning("Copy the enrollment token now. It works once and will not be shown again.")
					output.KeyValue("Enrollment Token", snippets.Data.EnrollmentToken)
					output.Header("Start the agent with Docker")
					_, _ = fmt.Fprintf(output.Stdout(), "\n%s\n", snippets.Data.DockerRun)
					output.Header("Or with Docker Compose")
					_, _ = fmt.Fprintf(output.Stdout(), "\n%s\n", snippets.Data.DockerCompose)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "Agent name (required)")
	command.Flags().BoolVar(&opts.enabled, "enabled", true, "Enable agent")
	_ = command.MarkFlagRequired("name")
	return command
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "version <id>",
		Short:        "Get agent version",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VersionInfo]{
				Method:         http.MethodGet,
				Path:           clitypes.EnvironmentVersion(args[0]),
				FailureMessage: "failed to get agent version",
				Render: func(data types.VersionInfo) error {
					output.Header("Agent Version")
					output.KeyValue("Version", data.DisplayVersion)
					output.KeyValue("Full Version", data.CurrentVersion)
					output.KeyValue("Tag", data.CurrentTag)
					output.KeyValue("Revision", data.ShortRevision)
					output.KeyValue("Go Version", data.GoVersion)
					output.KeyValue("Build Time", data.BuildTime)
					output.KeyValue("Update Available", data.UpdateAvailable)
					return nil
				},
			})
		},
	}
}

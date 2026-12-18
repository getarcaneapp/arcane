package agents

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "agents",
		Aliases:  []string{"agent"},
		Synopsis: "Manage agents",
		Commands: cli.Commands{
			newListCmd(),
			newGetCmd(),
			newTestCmd(),
			newTunnelCmd(),
			newDeleteCmd(),
			newUpdateCmd(),
			newVersionCmd(),
			newCreateCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List agents",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of agents to show"},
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
						strconv.FormatBool(env.Enabled),
					}
				},
			})
		},
	}
	return command
}

func newDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete agent",
		Usage:    "<id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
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
				Prompt:         fmt.Sprintf("Are you sure you want to delete agent %s?", cmd.Args[0]),
				Path:           clitypes.Environment(cmd.Args[0]),
				FailureMessage: "failed to delete agent",
				SuccessMessage: "Agent deleted successfully",
			})
		},
	}
	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get agent details",
		Usage:    "<id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodGet,
				Path:           clitypes.Environment(cmd.Args[0]),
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

func newTestCmd() *cli.Command {
	return &cli.Command{
		Name:     "test",
		Synopsis: "Test agent connection",
		Usage:    "<id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentTest]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentTest(cmd.Args[0]),
				FailureMessage: "failed to test agent",
				Render: func(types.EnvironmentTest) error {
					output.Success("%s", "Agent connection test successful")
					return nil
				},
			})
		},
	}
}

func newTunnelCmd() *cli.Command {
	command := &cli.Command{
		Name:     "tunnel",
		Synopsis: "Manage agent tunnels",
		Commands: cli.Commands{
			newTunnelRestartCmd(),
		},
	}
	return command
}

func newTunnelRestartCmd() *cli.Command {
	return &cli.Command{
		Name:     "restart",
		Synopsis: "Restart the agent tunnel for an agent",
		Usage:    "<id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentTunnelRestart]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentTunnelRestart(cmd.Args[0]),
				FailureMessage: "failed to restart agent tunnel",
				Render: func(data types.EnvironmentTunnelRestart) error {
					if !data.Reconnected {
						output.Warning("Agent tunnel closed. The agent has not reconnected yet.")
						return nil
					}
					output.Success("Agent tunnel reconnected")
					output.KeyValue("Session ID", data.SessionID)
					return nil
				},
			})
		},
	}
}

func newUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update agent",
		Usage:    "<id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Agent name"},
			cli.Flag[bool]{Name: "enabled", Usage: "Enable agent"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name    string
				enabled bool
			}{
				name:    cmd.Flag[string]("name"),
				enabled: cmd.Flag[bool]("enabled"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			req := map[string]any{}
			if cmd.Flags.IsSet("name") {
				req["name"] = opts.name
			}
			if cmd.Flags.IsSet("enabled") {
				req["enabled"] = opts.enabled
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodPatch,
				Path:           clitypes.Environment(cmd.Args[0]),
				FailureMessage: "failed to update agent",
				Body:           req,
				Render: func(data types.Environment) error {
					output.Success("Agent updated successfully")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("API URL", data.ApiUrl)
					output.KeyValue("Enabled", data.Enabled)
					return nil
				},
			})
		},
	}
	return command
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create agent",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Agent name (required)", Required: true},
			cli.Flag[bool]{Name: "enabled", Default: true, Usage: "Enable agent"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name    string
				enabled bool
			}{
				name:    cmd.Flag[string]("name"),
				enabled: cmd.Flag[bool]("enabled"),
			}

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
					output.Success("Agent created successfully")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("API URL", data.ApiUrl)
					output.KeyValue("Enabled", data.Enabled)

					snippets, snippetsErr := c.PostJSON[types.DeploymentSnippet](cmd.Ctx, clitypes.EnvironmentDeployment(data.ID), nil)
					if snippetsErr != nil {
						return fmt.Errorf("failed to create deployment snippets: %w", snippetsErr)
					}
					output.Warning("Single-use agent enrollment token (shown only once):")
					output.KeyValue("Enrollment Token", snippets.Data.EnrollmentToken)
					output.Header("Docker Run")
					_, _ = fmt.Fprintf(output.Stdout(), "\n%s\n", snippets.Data.DockerRun)
					output.Header("Docker Compose")
					_, _ = fmt.Fprintf(output.Stdout(), "\n%s\n", snippets.Data.DockerCompose)
					return nil
				},
			})
		},
	}
	return command
}

func newVersionCmd() *cli.Command {
	return &cli.Command{
		Name:     "version",
		Synopsis: "Get agent version",
		Usage:    "<id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VersionInfo]{
				Method:         http.MethodGet,
				Path:           clitypes.EnvironmentVersion(cmd.Args[0]),
				FailureMessage: "failed to get agent version",
				Render: func(data types.VersionInfo) error {
					output.Header("Agent Version")
					output.KeyValue("Version", data.DisplayVersion)
					output.KeyValue("Full Version", data.CurrentVersion)
					output.KeyValue("Tag", data.CurrentTag)
					output.KeyValue("Revision", data.ShortRevision)
					output.KeyValue("Go Version", data.GoVersion)
					output.KeyValue("Build Time", data.BuildTime)
					output.KeyValue("Update Available", strconv.FormatBool(data.UpdateAvailable))
					return nil
				},
			})
		},
	}
}

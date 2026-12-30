package agents

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var agentRef = cmdutil.ResourceRef[types.Environment, types.Environment]{
	Singular: "agent",
	Plural:   "agents",
	IDHint:   "the agent ID",
	ListCmd:  "arcane-cli agents list",
	GetPath:  func(_, identifier string) string { return clitypes.Environment(identifier) },
	ListPath: func(string) string { return clitypes.Environments() },
	Matches: func(item types.Environment, lower, _ string) bool {
		return strings.ToLower(item.ID) == lower || strings.ToLower(item.Name) == lower
	},
	Label:        func(item types.Environment) string { return item.Name + " (" + item.ID + ")" },
	IdentifierOf: func(item types.Environment) string { return item.ID },
	Promote:      func(item types.Environment) *types.Environment { return &item },
}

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
	command.AddCommand(newSnippetsCmd())
	command.AddCommand(newSyncCmd())
	command.AddCommand(newMTLSCmd())
	command.AddCommand(newEnrollmentCmd())
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		search     string
		sort       string
		order      string
		connection []string
		limit      int
		start      int
		all        bool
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

			query := url.Values{}
			for key, value := range map[string]string{
				"search": opts.search,
				"sort":   opts.sort,
				"order":  opts.order,
				"type":   strings.Join(opts.connection, ","),
			} {
				if value != "" {
					query.Set(key, value)
				}
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Environment]{
				Query:    query,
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
	command.Flags().StringVar(&opts.search, "search", "", "Only show agents whose name or API URL contains this text")
	command.Flags().StringSliceVar(&opts.connection, "type", nil, "Only show agents with this connection (grpc, websocket, or agent for one that never connected)")
	cmdutil.EnumVarP(command, command.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "name", "status", "enabled", "apiUrl", "id")
	cmdutil.EnumVarP(command, command.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <agent-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			agent, _, err := agentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete agent %s? Its settings, GitOps syncs and own variables are deleted and it can no longer connect. Containers on its host keep running.", agent.Name),
				Path:           clitypes.Environment(agent.ID),
				FailureMessage: "failed to delete agent",
				SuccessMessage: fmt.Sprintf("Agent %s deleted", agent.Name),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <agent-id|name>",
		Short:        "Get agent details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			agent, _, err := agentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodGet,
				Path:           clitypes.Environment(agent.ID),
				FailureMessage: "failed to get agent",
				Render:         printAgent,
			})
		},
	}
}

func printAgent(data types.Environment) error {
	output.Header("Agent Details")
	output.KeyValue("ID", data.ID)
	output.KeyValue("Name", data.Name)
	output.KeyValue("API URL", data.ApiUrl)
	output.KeyValue("Status", data.Status)
	output.KeyValue("Enabled", data.Enabled)
	if data.LocalDockerEnabled != nil {
		output.KeyValue("Local Docker", *data.LocalDockerEnabled)
	}
	output.KeyValue("Last Seen", data.LastSeen)
	if data.ID != types.LocalDockerEnvironmentID {
		output.KeyValue("Transport", cmp.Or(kit.FromPtr(data.AgentTransport), kit.FromPtr(data.LastAgentTransport)))
		output.KeyValue("Security", data.AgentSecurityMode)
		output.KeyValue("Connected Since", data.ConnectedAt)
		output.KeyValue("Last Heartbeat", data.LastHeartbeat)
		output.KeyValue("Session ID", data.AgentSessionID)
		if data.AgentRoundTripMs != nil {
			output.KeyValue("Round Trip", fmt.Sprintf("%.1f ms", *data.AgentRoundTripMs))
		}
	}
	if host := data.AgentHost; host != nil {
		output.Header("Host")
		output.KeyValue("Hostname", host.Hostname)
		output.KeyValue("Public IP", host.PublicIP)
		output.KeyValue("OS", host.OS)
		output.KeyValue("Kernel", host.KernelVersion)
		output.KeyValue("Architecture", host.Architecture)
		output.KeyValue("Docker Version", host.DockerVersion)
		output.KeyValue("Agent Version", host.AgentVersion)
		if host.CPUs > 0 {
			output.KeyValue("CPUs", host.CPUs)
		}
		if host.MemoryBytes > 0 {
			output.KeyValue("Memory", output.Bytes(host.MemoryBytes))
		}
	}
	if stats := data.AgentTunnelStats; stats != nil {
		output.Header("Tunnel")
		output.KeyValue("Received", output.Bytes(stats.BytesIn))
		output.KeyValue("Sent", output.Bytes(stats.BytesOut))
		output.KeyValue("Sessions", stats.Sessions)
		output.KeyValue("Streams Opened", stats.StreamsOpened)
		output.KeyValue("Last Disconnect", stats.LastDisconnectAt)
		output.KeyValue("Disconnect Reason", stats.LastDisconnectReason)
	}
	if cert := data.AgentMTLSCertificate; cert != nil {
		output.Header("mTLS Certificate")
		output.KeyValue("Common Name", cert.CommonName)
		output.KeyValue("Expires", cert.ExpiresAt)
		if cert.DaysRemaining != nil {
			output.KeyValue("Days Remaining", *cert.DaysRemaining)
		}
		output.KeyValue("Expired", cert.Expired)
	}
	return nil
}

func newTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "test <agent-id|name>",
		Short:        "Test agent connection",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			agent, _, err := agentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentTest]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentTest(agent.ID),
				FailureMessage: "failed to test agent " + agent.Name,
				Render: func(data types.EnvironmentTest) error {
					if data.Status == "online" {
						output.Success("Agent %s is online", agent.Name)
					}
					return nil
				},
				Check: func(data types.EnvironmentTest) error {
					if data.Status == "online" {
						return nil
					}
					message := fmt.Sprintf("agent %s is %s", agent.Name, data.Status)
					if reason := kit.FromPtr(data.Message); reason != "" {
						message += ": " + reason
					}
					return errors.New(message)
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
		Use:          "restart <agent-id|name>",
		Short:        "Restart the tunnel to an agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			agent, _, err := agentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentTunnelRestart]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentTunnelRestart(agent.ID),
				FailureMessage: "failed to restart agent tunnel",
				Render: func(data types.EnvironmentTunnelRestart) error {
					if !data.Reconnected {
						output.Warning("Tunnel of agent %s closed. The agent has not reconnected yet.", agent.Name)
						return nil
					}
					output.Success("Tunnel of agent %s reconnected", agent.Name)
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
		Use:          "update <agent-id|name>",
		Short:        "Update agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := map[string]any{}
			if cmd.Flags().Changed("name") {
				req["name"] = opts.name
			}
			if cmd.Flags().Changed("enabled") {
				req["enabled"] = opts.enabled
			}
			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one of --name or --enabled")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			agent, _, err := agentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Environment]{
				Method:         http.MethodPatch,
				Path:           clitypes.Environment(agent.ID),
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
	command.Flags().BoolVar(&opts.enabled, "enabled", false, "Enable the agent, or disable it with --enabled=false")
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
					printEnrollment(snippets.Data.EnrollmentToken)
					printSnippets(snippets.Data.DockerRun, snippets.Data.DockerCompose, snippets.Data.InstallCommand)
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
	var opts struct {
		notes bool
	}
	command := &cobra.Command{
		Use:          "version <agent-id|name>",
		Short:        "Get agent version",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			agent, _, err := agentRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			path := clitypes.EnvironmentVersion(agent.ID)
			if opts.notes {
				path = cmdutil.AppendQuery(path, url.Values{"releaseNotes": {"true"}})
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VersionInfo]{
				Method:         http.MethodGet,
				Path:           path,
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
					output.KeyValue("Newest Version", data.NewestVersion)
					output.KeyValue("Release Page", data.ReleaseURL)
					if opts.notes && data.ReleaseNotes != "" {
						output.Header("Release Notes")
						output.Info("%s", data.ReleaseNotes)
					}
					return nil
				},
			})
		},
	}
	command.Flags().BoolVar(&opts.notes, "notes", false, "Include the release notes")
	return command
}

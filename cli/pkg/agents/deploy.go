package agents

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newSnippetsCmd() *cobra.Command {
	var opts struct {
		format string
		mtls   bool
		force  bool
	}
	command := &cobra.Command{
		Use:     "snippets <agent-id|name>",
		Aliases: []string{"snippet"},
		Short:   "Create an enrollment token and the commands that start the agent",
		Long: `Create a single-use enrollment token for an agent and print the commands that use it.

Use this to connect an agent for the first time or to move it to another host.
When an agent enrolls with the new token, the one that is connected now disconnects.`,
		Example:      "  arcane-cli agents snippets edge-1\n  arcane-cli agents snippets edge-1 --format compose --mtls",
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
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Create a new enrollment token for agent %s? An unused earlier token stops working.", agent.Name),
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.DeploymentSnippet]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentDeployment(agent.ID),
				FailureMessage: "failed to create deployment snippets",
				Render: func(data types.DeploymentSnippet) error {
					if opts.mtls && data.MTLS == nil {
						return errors.New("the manager does not create agent certificates; turn on agent mTLS on the manager, or run the command without --mtls")
					}
					run, compose, install := data.DockerRun, data.DockerCompose, data.InstallCommand
					if opts.mtls {
						run, compose, install = data.MTLS.DockerRun, data.MTLS.DockerCompose, data.MTLS.InstallCommand
					}
					switch opts.format {
					case "docker":
						compose, install = "", ""
					case "compose":
						run, install = "", ""
					case "installer":
						run, compose = "", ""
					}
					printEnrollment(data.EnrollmentToken)
					printSnippets(run, compose, install)
					if opts.mtls {
						output.Info("The agent creates its private key and gets its certificate by itself when it enrolls.")
					}
					return nil
				},
			})
		},
	}
	cmdutil.EnumVarP(command, command.Flags(), &opts.format, "format", "", "all", "Which snippet to print", "all", "docker", "compose", "installer")
	command.Flags().BoolVar(&opts.mtls, "mtls", false, "Print the snippets that use mTLS certificates")
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func printEnrollment(token string) {
	output.Warning("Copy the enrollment token now. It works once and will not be shown again.")
	output.KeyValue("Enrollment Token", token)
}

func printSnippets(run, compose, install string) {
	prefix := "Start the agent with"
	for _, snippet := range []struct{ name, text string }{
		{name: "Docker", text: run},
		{name: "Docker Compose", text: compose},
		{name: "the interactive installer", text: install},
	} {
		if snippet.text == "" {
			continue
		}
		output.Header("%s %s", prefix, snippet.name)
		_, _ = fmt.Fprintf(output.Stdout(), "\n%s\n", snippet.text)
		prefix = "Or with"
	}
}

func newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "sync <agent-id|name>",
		Short:        "Send registries, remote destinations and Git repositories to an agent",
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

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.EnvironmentSync(agent.ID),
				FailureMessage: "failed to sync agent " + agent.Name,
				Render: func(data types.MessageResponse) error {
					output.Success("Agent %s synced", agent.Name)
					output.KeyValue("Activity ID", data.ActivityID)
					return nil
				},
			})
		},
	}
}

func newMTLSCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "mtls",
		Short: "Download the certificates agents use for mTLS",
		Long: `Download the certificates agents use for mTLS.

An agent creates its own private key and gets a certificate when it enrolls, so its certificate exists only after that.
Files are written with access for your user only.`,
	}
	command.AddCommand(newMTLSAuthorityCmd(), newMTLSBundleCmd(), newMTLSFileCmd())
	return command
}

func newMTLSAuthorityCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "ca [output-file]",
		Short:        "Download the certificate authority that signs agent certificates",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.AgentMTLSCA(),
				OutputFile:     cmd.Flags().Arg(0),
				DefaultName:    "ca.crt",
				FailureMessage: "failed to download the certificate authority",
				AbsolutePath:   true,
			})
		},
	}
}

func newMTLSBundleCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "bundle <agent-id|name> [output-file]",
		Short:        "Download an agent's certificate and its authority as a ZIP file",
		Example:      "  arcane-cli agents mtls bundle edge-1 edge-1-mtls.zip",
		Args:         cobra.RangeArgs(1, 2),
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
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.EnvironmentMTLSBundle(agent.ID),
				OutputFile:     cmd.Flags().Arg(1),
				DefaultName:    agent.ID + "-mtls.zip",
				FailureMessage: "failed to download the mTLS bundle of agent " + agent.Name,
				AbsolutePath:   true,
			})
		},
	}
}

func newMTLSFileCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "file <agent-id|name> <ca.crt|agent.crt> [output-file]",
		Short:        "Download one of an agent's mTLS files",
		Example:      "  arcane-cli agents mtls file edge-1 agent.crt",
		Args:         cobra.RangeArgs(2, 3),
		ValidArgs:    []string{"ca.crt", "agent.crt"},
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
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.EnvironmentMTLSFile(agent.ID, args[1]),
				OutputFile:     cmd.Flags().Arg(2),
				DefaultName:    filepath.Base(args[1]),
				FailureMessage: fmt.Sprintf("failed to download %s of agent %s", args[1], agent.Name),
				AbsolutePath:   true,
			})
		},
	}
}

package containers

import (
	"encoding/json/jsontext"
	"net/http"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func printEditConfig(cmd *cobra.Command, c *client.Client, containerID string) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
		Method:         http.MethodGet,
		Path:           clitypes.ContainerConfig(c.EnvID(), containerID),
		FailureMessage: "failed to get container edit config",
		Render:         func(data jsontext.Value) error { return cmdutil.PrintRawJSON(data) },
	})
}

func newComposeCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "compose <container-id|name>...",
		Short:        "Turn containers into a Compose file",
		Long:         "Print a Compose file that describes existing containers. The containers must be on the same agent and are not changed.",
		Example:      "  arcane-cli containers compose web db > compose.yaml",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if app, _ := runtime.From(cmd.Context()); app.AllEnvironments() {
				defer app.SelectEnvironment("")
			}
			ids := make([]string, len(args))
			for i, arg := range args {
				resolved, _, resolveErr := ContainerRef.Resolve(cmd.Context(), c, arg, cmdutil.AllowPrompt(cmd))
				if resolveErr != nil {
					return resolveErr
				}
				ids[i] = resolved.ID
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerGenerateComposeResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainersCompose(c.EnvID()),
				Body:           types.ContainerGenerateComposeRequest{ContainerIDs: ids},
				FailureMessage: "failed to generate the Compose file",
				Render: func(data types.ContainerGenerateComposeResponse) error {
					return output.PrintText(data.ComposeContent)
				},
			})
		},
	}
}

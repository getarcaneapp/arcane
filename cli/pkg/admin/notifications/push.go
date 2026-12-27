package notifications

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var deviceRef = cmdutil.ResourceRef[types.ApnsDevice, types.ApnsDevice]{
	Singular: "device",
	Plural:   "devices",
	IDHint:   "the device ID",
	ListCmd:  "arcane-cli admin notifications push status",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.ApnsDevice, error) {
		status, err := c.GetJSON[types.ApnsStatus](ctx, clitypes.ApnsStatus())
		if err != nil {
			return nil, fmt.Errorf("failed to list devices: %w", err)
		}
		var matches []types.ApnsDevice
		for _, device := range status.Data.Devices {
			if strings.EqualFold(device.ID, identifier) || strings.EqualFold(device.Label, identifier) {
				matches = append(matches, device)
			}
		}
		return matches, nil
	},
	Label:   func(item types.ApnsDevice) string { return item.Label + " (" + item.ID + ")" },
	Promote: func(item types.ApnsDevice) *types.ApnsDevice { return &item },
}

func newPushCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "push",
		Short: "Manage push notifications to your phones",
		Long:  "Manage push notifications to the phones that are paired with your own account. Pair a phone in the Arcane mobile app.",
	}
	command.AddCommand(newPushStatusCmd(), newPushTestCmd(), newPushDeleteCmd())
	return command
}

func newPushStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "status",
		Short:        "Show whether push is on and list your phones",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApnsStatus]{
				Method:         http.MethodGet,
				Path:           clitypes.ApnsStatus(),
				FailureMessage: "failed to get push status",
				Render: func(data types.ApnsStatus) error {
					output.Header("Mobile Push")
					output.KeyValue("Enabled", data.Enabled)
					output.KeyValue("Relay", data.RelayURL)
					if data.RepairRequired {
						output.Warning("Your phones must be paired again before they receive notifications.")
					}
					rows := make([][]string, len(data.Devices))
					for i, device := range data.Devices {
						rows[i] = []string{device.ID, device.Label, output.Time(device.CreatedAt), output.Time(kit.FromPtr(device.LastSeenAt))}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "CREATED", "LAST SEEN"}, rows, cmdutil.TableSummary{Resource: "devices"})
				},
			})
		},
	}
}

func newPushTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "test <device-id|name>",
		Short:        "Send a test notification to one of your phones",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			device, _, err := deviceRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ApnsDeviceAction(device.ID, "test"),
				FailureMessage: "failed to send test notification",
				Render: func(types.MessageResponse) error {
					output.Success("Test notification queued for %s", cmp.Or(device.Label, device.ID))
					return nil
				},
			})
		},
	}
}

func newPushDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <device-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Remove one of your phones",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			device, _, err := deviceRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			name := cmp.Or(device.Label, device.ID)
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Remove %s? It gets no more notifications until you pair it again in the mobile app.", name),
				Path:           clitypes.ApnsDevice(device.ID),
				FailureMessage: "failed to remove device",
				SuccessMessage: fmt.Sprintf("Device %s removed", name),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

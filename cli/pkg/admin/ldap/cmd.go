package ldap

import (
	"net/http"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:   "ldap",
		Short: "Manage the LDAP directory connection",
		Long:  "Manage the LDAP directory connection. Change the connection itself with `arcane-cli settings set --scope authentication`.",
	}
	command.AddCommand(newSyncCmd())
	return command
}

func newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "sync",
		Short:        "Update users, groups and roles from the LDAP directory now",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.LdapSync(),
				FailureMessage: "LDAP sync failed",
				Render: func(types.MessageResponse) error {
					output.Success("LDAP sync finished")
					return nil
				},
			})
		},
	}
}

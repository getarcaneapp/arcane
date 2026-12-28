package admin

import (
	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/pkg/admin/apikeys"
	"getarcane.dev/cli/v3/pkg/admin/branding"
	"getarcane.dev/cli/v3/pkg/admin/diagnostics"
	"getarcane.dev/cli/v3/pkg/admin/events"
	"getarcane.dev/cli/v3/pkg/admin/federatedcredentials"
	"getarcane.dev/cli/v3/pkg/admin/groups"
	"getarcane.dev/cli/v3/pkg/admin/ldap"
	"getarcane.dev/cli/v3/pkg/admin/notifications"
	"getarcane.dev/cli/v3/pkg/admin/oidcmappings"
	"getarcane.dev/cli/v3/pkg/admin/roles"
	"getarcane.dev/cli/v3/pkg/admin/scim"
	"getarcane.dev/cli/v3/pkg/admin/users"
	"getarcane.dev/cli/v3/pkg/backups"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "admin",
		Aliases:     []string{"adm"},
		Short:       "Administration & platform management",
	}
	command.AddCommand(backups.Command())
	command.AddCommand(users.Command())
	command.AddCommand(roles.Command())
	command.AddCommand(groups.Command())
	command.AddCommand(oidcmappings.Command())
	command.AddCommand(apikeys.Command())
	command.AddCommand(federatedcredentials.Command())
	command.AddCommand(scim.Command(), ldap.Command())
	command.AddCommand(events.Command())
	command.AddCommand(notifications.Command())
	command.AddCommand(diagnostics.Command())
	command.AddCommand(branding.Command())
	return command
}

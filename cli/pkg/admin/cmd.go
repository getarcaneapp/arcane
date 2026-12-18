package admin

import (
	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/pkg/admin/apikeys"
	"getarcane.dev/cli/v3/pkg/admin/events"
	"getarcane.dev/cli/v3/pkg/admin/federatedcredentials"
	"getarcane.dev/cli/v3/pkg/admin/notifications"
	"getarcane.dev/cli/v3/pkg/admin/oidcmappings"
	"getarcane.dev/cli/v3/pkg/admin/roles"
	"getarcane.dev/cli/v3/pkg/admin/users"
	"getarcane.dev/cli/v3/pkg/backups"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "admin",
		Aliases:  []string{"adm"},
		Synopsis: "Administration & platform management",
		Commands: cli.Commands{
			backups.Command(),
			users.Command(),
			roles.Command(),
			oidcmappings.Command(),
			apikeys.Command(),
			federatedcredentials.Command(),
			events.Command(),
			notifications.Command(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

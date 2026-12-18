package cli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"

	"github.com/ofkm/cli"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/arcane/v3/api"
	"getarcane.dev/arcane/v3/internal/bootstrap"
	"getarcane.dev/arcane/v3/pkg/authz"
)

var permissionsCmd = &cli.Command{
	Name:     "permissions",
	Synopsis: "Export the permission catalog and the endpoints each permission covers",
	Help:     "Export the permission catalog, the API endpoints each permission covers, and every endpoint's access requirement as JSON",
	Flags: cli.Flags{
		cli.Flag[string]{Name: "output", Short: "o", Usage: "Output file (default: stdout)"},
	},
	Run: func(cmd *cli.Context) error {
		outputFile := cmd.Flag[string]("output")

		output, err := json.Marshal(
			authz.BuildPermissionExport(api.SetupAPIForSpec(), bootstrap.EchoRoutePermissions()),
			json.Deterministic(true),
			jsontext.WithIndent("  "),
		)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error encoding permission export: %v\n", err)
			os.Exit(1)
		}
		output = append(output, '\n')

		if outputFile != "" {
			if writeFileErr := atomic.WriteFile(outputFile, output, 0o600); writeFileErr != nil {
				fmt.Fprintf(os.Stderr, "Error writing file: %v\n", writeFileErr)
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "Permission export written to %s\n", outputFile)
			return nil
		}

		fmt.Fprint(os.Stderr, string(output))
		return nil
	},
}

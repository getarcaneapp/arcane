package cli

import (
	"fmt"
	"os"

	"github.com/ofkm/cli"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/arcane/v3/api"
)

var openapiCmd = &cli.Command{
	Name:     "openapi",
	Synopsis: "Export the OpenAPI specification",
	Help:     "Export the OpenAPI 3.1 specification in YAML or JSON format",
	Flags: cli.Flags{
		cli.Flag[string]{Name: "format", Short: "f", Default: "yaml", Usage: "Output format: yaml or json"},
		cli.Flag[bool]{Name: "downgrade", Short: "d", Usage: "Downgrade to OpenAPI 3.0.3 for compatibility"},
		cli.Flag[string]{Name: "output", Short: "o", Usage: "Output file (default: stdout)"},
	},
	Run: func(cmd *cli.Context) error {
		format, downgrade, outputFile := cmd.Flag[string]("format"), cmd.Flag[bool]("downgrade"), cmd.Flag[string]("output")

		humaAPI := api.SetupAPIForSpec()

		var output []byte
		var err error

		if format == "json" {
			output, err = humaAPI.OpenAPI().MarshalJSON()
		} else {
			if downgrade {
				output, err = humaAPI.OpenAPI().DowngradeYAML()
			} else {
				output, err = humaAPI.OpenAPI().YAML()
			}
		}

		if err != nil {
			fmt.Fprintf(os.Stderr, "Error generating OpenAPI spec: %v\n", err)
			os.Exit(1)
		}

		if outputFile != "" {
			if writeFileErr := atomic.WriteFile(outputFile, output, 0o600); writeFileErr != nil {
				fmt.Fprintf(os.Stderr, "Error writing file: %v\n", writeFileErr)
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "OpenAPI spec written to %s\n", outputFile)
		} else {
			fmt.Fprintln(os.Stderr, string(output))
		}
		return nil
	},
}

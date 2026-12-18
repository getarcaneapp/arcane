package cli

import (
	"fmt"
	"os"

	"github.com/ofkm/cli"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/arcane/v3/internal/config/schema"
)

var configSchemaCmd = &cli.Command{
	Name:     "config-schema",
	Synopsis: "Export the config/settings schema for docs",
	Help:     "Export the canonical JSON schema for runtime config and settings environment overrides",
	Flags: cli.Flags{
		cli.Flag[string]{Name: "output", Short: "o", Usage: "Output file (default: stdout)"},
		cli.Flag[string]{Name: "source-root", Usage: "Repository root or backend source root (default: auto-detect from working directory)"},
	},
	Run: func(cmd *cli.Context) error {
		outputFile := cmd.Flag[string]("output")

		doc, err := schema.GenerateWithSourceRoot(cmd.Ctx, cmd.Flag[string]("source-root"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error generating config schema: %v\n", err)
			os.Exit(1)
		}

		output, err := schema.MarshalJSON(doc)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error encoding config schema: %v\n", err)
			os.Exit(1)
		}

		if outputFile != "" {
			if writeFileErr := atomic.WriteFile(outputFile, output, 0o600); writeFileErr != nil {
				fmt.Fprintf(os.Stderr, "Error writing file: %v\n", writeFileErr)
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "Config schema written to %s\n", outputFile)
			return nil
		}

		fmt.Fprint(os.Stderr, string(output))
		return nil
	},
}

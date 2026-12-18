package generate

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"strings"

	"github.com/ofkm/cli"
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "generate",
		Aliases:  []string{"gen", "g"},
		Synopsis: "Generate secrets and bootstrap credentials for Arcane",
		Commands: cli.Commands{
			newAPIKeyCmd(),
			newMTLSCmd(),
			newTLSCmd(),
			newSecretCmd(),
		},
	}
	return cmd
}

// The backend embeds this package, so it stays off cmdutil to avoid pulling in the CLI's TUI dependencies.
// noArgs matches cmdutil.NoArgs for that reason.
func noArgs(cmd *cli.Context) error {
	if len(cmd.Args) > 0 {
		return fmt.Errorf("unknown command %q for %q", cmd.Args[0], strings.Join(append([]string{cmd.CLI.Name}, cmd.CommandPath...), " "))
	}
	return nil
}

func jsonOutput(cmd *cli.Context) bool {
	jsonFlag := cmd.Flag[bool]("json")
	outputMode := cmd.Flag[string]("output")
	return jsonFlag || outputMode == "json"
}

func printJSON(v any) error {
	if err := json.MarshalWrite(os.Stdout, v, jsontext.WithIndent("  ")); err != nil {
		return fmt.Errorf("failed to marshal JSON: %w", err)
	}
	_, err := fmt.Fprintln(os.Stdout)
	return err
}

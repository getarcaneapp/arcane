package completion

import (
	"fmt"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
)

func NewCommand() *cli.Command {
	cmd := &cli.Command{
		Name:     "completion",
		Synopsis: "Generate shell completion scripts",
		Usage:    "<bash|zsh|fish>",
		Help:     "Generate shell completion scripts for bash, zsh, or fish.",
		Before:   cmdutil.ExactArgs(1),
		Complete: func(*cli.Context, string) []string {
			return []string{string(cli.ShellBash), string(cli.ShellZsh), string(cli.ShellFish)}
		},
		Run: func(cmd *cli.Context) error {
			script, err := cmd.CLI.CompletionScript(cli.Shell(cmd.Args[0]))
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Shell  string `json:"shell"`
					Script string `json:"script"`
				}{Shell: cmd.Args[0], Script: script})
			}
			_, writeErr := fmt.Fprint(output.Stdout(), script)
			return writeErr
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

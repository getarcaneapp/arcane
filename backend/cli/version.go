package cli

import (
	"fmt"
	"runtime"

	"github.com/ofkm/cli"

	"getarcane.dev/arcane/v3/internal/config"
)

var versionCmd = &cli.Command{
	Name:     "version",
	Synopsis: "Print version information",
	Help:     `Print detailed version information about Arcane.`,
	Run: func(*cli.Context) error {
		fmt.Printf("Arcane version: %s\n", config.Version)
		fmt.Printf("Git revision: %s\n", config.Revision)
		fmt.Printf("Go version: %s\n", runtime.Version())
		fmt.Printf("OS/Arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
		return nil
	},
}

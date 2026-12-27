package podman

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func readQuadletFiles(cmd *cobra.Command, paths []string) ([]types.QuadletFile, error) {
	files := make([]types.QuadletFile, len(paths))
	for i, path := range paths {
		content, err := cmdutil.ReadInput(cmd, path, "quadlet file "+path)
		if err != nil {
			return nil, err
		}
		files[i] = types.QuadletFile{
			Name:    filepath.Base(path),
			Content: string(content),
		}
	}
	return files, nil
}

func checkQuadletInstall(report types.QuadletInstallReport) error {
	if len(report.QuadletErrors) == 0 {
		return nil
	}
	failures := make([]string, 0, len(report.QuadletErrors))
	for _, name := range slices.Sorted(maps.Keys(report.QuadletErrors)) {
		failures = append(failures, filepath.Base(name)+": "+report.QuadletErrors[name])
	}
	return fmt.Errorf("%s failed to install\n%s", output.Count(len(failures), "quadlet files"), strings.Join(failures, "\n"))
}

func newQuadletUpdateCmd() *cobra.Command {
	var opts struct {
		file       string
		extraFiles []string
	}
	cmd := &cobra.Command{
		Use:   "update <name>",
		Short: "Replace the contents of an installed quadlet",
		Long:  "Replace the contents of an installed quadlet and reload systemd. A running unit keeps its old settings until you restart it.",
		Example: "  arcane-cli podman quadlets file web.container > web.container\n" +
			"  arcane-cli podman quadlets update web.container --file web.container\n  arcane-cli podman quadlets restart web.container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := readQuadletFiles(cmd, append([]string{opts.file}, opts.extraFiles...))
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletInstallReport]{
				Method: http.MethodPut,
				Path:   internaltypes.PodmanQuadlet(c.EnvID(), args[0]),
				Body: types.QuadletUpdateRequest{
					Content:    files[0].Content,
					ExtraFiles: files[1:],
				},
				FailureMessage: "failed to update quadlet",
				Render: func(report types.QuadletInstallReport) error {
					if len(report.QuadletErrors) == 0 {
						output.Success("Quadlet %s updated", args[0])
						output.Info("Apply it to a running unit with `arcane-cli podman quadlets restart %s`", args[0])
					}
					return nil
				},
				Check: checkQuadletInstall,
			})
		},
	}
	cmdutil.SetResource(quadletRef, cmd)
	cmd.Flags().StringVar(&opts.file, "file", "", "File with the new contents (- for stdin)")
	cmd.Flags().StringArrayVar(&opts.extraFiles, "extra-file", nil, "Additional file installed beside the quadlet, such as kube YAML (repeatable)")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newQuadletFileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "file <name>",
		Aliases:      []string{"cat"},
		Short:        "Print an installed quadlet file",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletFile]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanQuadletFile(c.EnvID(), args[0]),
				FailureMessage: "failed to read quadlet file",
				Render: func(file types.QuadletFile) error {
					return output.PrintText(file.Content)
				},
			})
		},
	}
	cmdutil.SetResource(quadletRef, cmd)
	return cmd
}

func newQuadletPreviewCmd() *cobra.Command {
	var opts struct {
		extraFiles []string
		update     bool
	}
	cmd := &cobra.Command{
		Use:     "preview <file>",
		Aliases: []string{"validate"},
		Short:   "Check a quadlet file and print the systemd unit it creates",
		Long: "Run Podman's quadlet generator on the agent without installing or starting anything. " +
			"Prints the systemd unit, and fails when the generator rejects the file. The agent needs a quadlet generator of the same version as its Podman.",
		Example:      "  arcane-cli podman quadlets preview web.container\n  arcane-cli podman quadlets preview app.kube --extra-file app.yaml",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := readQuadletFiles(cmd, append([]string{args[0]}, opts.extraFiles...))
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletPreview]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanQuadletPreview(c.EnvID()) + "?intent=" + kit.Ternary(opts.update, "update", "create"),
				Body: types.QuadletInstallRequest{
					Name:       files[0].Name,
					Content:    files[0].Content,
					ExtraFiles: files[1:],
				},
				FailureMessage: "failed to preview quadlet",
				Render: func(preview types.QuadletPreview) error {
					return output.PrintText(preview.Generated)
				},
				Check: func(preview types.QuadletPreview) error {
					if preview.Valid {
						return nil
					}
					return errors.New("Podman rejected the quadlet\n" + strings.TrimSpace(preview.Diagnostics))
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	cmd.Flags().StringArrayVar(&opts.extraFiles, "extra-file", nil, "Additional file the quadlet refers to, such as kube YAML (repeatable)")
	cmd.Flags().BoolVar(&opts.update, "update", false, "Check a change to an installed quadlet; needs permission to edit quadlets instead of installing them")
	return cmd
}

func newQuadletJournalCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "journal <name>",
		Aliases:      []string{"logs"},
		Short:        "Show the systemd journal of a quadlet's current run",
		Long:         "Show the last 100 systemd journal lines from the current run of a quadlet's unit. The agent needs journalctl and access to the host journal.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[string]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanQuadletJournal(c.EnvID(), args[0]),
				FailureMessage: "failed to read the journal",
				Render: func(journal string) error {
					if journal == "" {
						output.Info("The journal has no lines for the current run of %s", args[0])
						return nil
					}
					return output.PrintText(journal)
				},
			})
		},
	}
	cmdutil.SetResource(quadletRef, cmd)
	return cmd
}

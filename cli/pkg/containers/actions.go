package containers

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newKillCmd() *cli.Command {
	command := &cli.Command{
		Name:     "kill",
		Synopsis: "Kill a container (send a signal to its main process)",
		Usage:    "<container-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "signal", Usage: "Signal to send (for example SIGTERM, SIGKILL); defaults to SIGKILL"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				signal string
			}{
				signal: cmd.Flag[string]("signal"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			path := clitypes.ContainerAction(c.EnvID(), resolved.ID, "kill")
			if signal := strings.TrimSpace(opts.signal); signal != "" {
				path += "&" + url.Values{"signal": {signal}}.Encode()
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           path,
				FailureMessage: "failed to kill container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s killed successfully", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
	return command
}

func newPauseCmd() *cli.Command {
	return &cli.Command{
		Name:     "pause",
		Synopsis: "Pause a container",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "pause"),
				FailureMessage: "failed to pause container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s paused successfully", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newUnpauseCmd() *cli.Command {
	return &cli.Command{
		Name:     "unpause",
		Synopsis: "Unpause a container",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "unpause"),
				FailureMessage: "failed to unpause container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s unpaused successfully", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newCommitCmd() *cli.Command {
	command := &cli.Command{
		Name:     "commit",
		Synopsis: "Create an image from a container",
		Usage:    "<container-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "repository", Usage: "Target image repository"},
			cli.Flag[string]{Name: "tag", Usage: "Target image tag"},
			cli.Flag[string]{Name: "comment", Usage: "Commit comment"},
			cli.Flag[string]{Name: "author", Usage: "Commit author"},
			cli.Flag[[]string]{Name: "change", Usage: "Dockerfile instruction to apply during commit (repeatable)"},
			cli.Flag[bool]{Name: "no-pause", Usage: "Do not pause the container during commit"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				repository string
				tag        string
				comment    string
				author     string
				changes    []string
				noPause    bool
			}{
				repository: cmd.Flag[string]("repository"),
				tag:        cmd.Flag[string]("tag"),
				comment:    cmd.Flag[string]("comment"),
				author:     cmd.Flag[string]("author"),
				changes:    cmd.Flag[[]string]("change"),
				noPause:    cmd.Flag[bool]("no-pause"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			body := types.ContainerCommitRequest{
				Repository: opts.repository,
				Tag:        opts.tag,
				Comment:    opts.comment,
				Author:     opts.author,
				Changes:    opts.changes,
				NoPause:    opts.noPause,
			}

			c.SetTimeout(30 * time.Minute)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerCommitResult]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerCommit(c.EnvID(), resolved.ID),
				Body:           body,
				FailureMessage: "failed to commit container",
				Render: func(data types.ContainerCommitResult) error {
					output.Success("Container %s committed successfully", containerDisplayName(resolved))
					output.KeyValue("Image ID", data.ID)
					return nil
				},
			})
		},
	}
	return command
}

func newEditCmd() *cli.Command {
	command := &cli.Command{
		Name:     "edit",
		Synopsis: "Edit a container's configuration",
		Usage:    "<container-id|name>",
		Help:     "Without --file, prints the container's editable configuration as JSON (pipe it to a file, edit it, then re-apply). With --file, applies the edit payload and recreates the container.",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Short: "f", Usage: "JSON edit payload to apply (omit to print the current editable configuration)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				file string
			}{
				file: cmd.Flag[string]("file"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			if opts.file == "" {
				return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
					Method:         http.MethodGet,
					Path:           clitypes.ContainerConfig(c.EnvID(), resolved.ID),
					FailureMessage: "failed to get container edit config",
					Render:         func(data jsontext.Value) error { return cmdutil.PrintRawJSON(data) },
				})
			}

			filePath, err := filepath.Abs(opts.file)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.file, err)
			}
			data, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.file, err)
			}
			var body types.ContainerEdit
			if unmarshalErr := json.Unmarshal(data, &body); unmarshalErr != nil {
				return fmt.Errorf("failed to parse edit payload: %w", unmarshalErr)
			}

			c.SetTimeout(30 * time.Minute)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerDetails]{
				Method:         http.MethodPut,
				Path:           clitypes.ContainerConfig(c.EnvID(), resolved.ID),
				Body:           body,
				FailureMessage: "failed to edit container",
				Render: func(data types.ContainerDetails) error {
					output.Success("Container %s edited successfully", containerDisplayName(resolved))
					output.KeyValue("New ID", data.ID)
					return nil
				},
			})
		},
	}
	return command
}

func newAutoUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "auto-update",
		Synopsis: "Enable or disable auto-update for a container",
		Usage:    "<container-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "enabled", Usage: "Whether auto-update is enabled for this container", Required: true},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				enabled bool
			}{
				enabled: cmd.Flag[bool]("enabled"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			body := types.ContainerSetAutoUpdateRequest{Enabled: opts.enabled}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPut,
				Path:           clitypes.ContainerAutoUpdate(c.EnvID(), resolved.ID),
				Body:           body,
				FailureMessage: "failed to set container auto-update",
				Render: func(data types.MessageResponse) error {
					output.Success("Auto-update %s for container %s", kit.Ternary(opts.enabled, "enabled", "disabled"), containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
	return command
}

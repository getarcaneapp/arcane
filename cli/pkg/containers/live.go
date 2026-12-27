package containers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	containerSample struct {
		AgentID     string `json:"agentId"`
		ContainerID string `json:"containerId"`
		Name        string `json:"name"`
		types.ContainerResourceSample
	}
)

func newLogsCmd() *cobra.Command {
	var opts struct {
		download string
		cmdutil.LogOptions
	}
	command := &cobra.Command{
		Use:     "logs <container-id|name>",
		Short:   "Show container logs",
		Example: "  arcane-cli containers logs web -f\n  arcane-cli containers logs web --since 10m --tail all\n  arcane-cli containers logs web --download web.log",
		Args:    cobra.ExactArgs(1),
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			for _, name := range []string{"follow", "tail", "since", "timestamps"} {
				if err := cmdutil.ExclusiveFlags(cmd, "download", name); err != nil {
					return err
				}
			}
			return nil
		},
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			if opts.download != "" {
				return downloadLogs(cmd, c, resolved.ID, opts.download)
			}
			return cmdutil.StreamLogs(cmd, c, cmdutil.LogStream{
				Path:       clitypes.ContainerLogsStream(c.EnvID(), resolved.ID),
				Kind:       "container",
				LogOptions: opts.LogOptions,
			})
		},
	}
	cmdutil.AddLogFlags(command, &opts.LogOptions)
	command.Flags().StringVar(&opts.download, "download", "", "Save every retained line, with timestamps, to this file (- for standard output)")
	return command
}

func downloadLogs(cmd *cobra.Command, c *client.Client, containerID, target string) error {
	resp, err := c.Request(cmd.Context(), http.MethodGet, clitypes.ContainerLogsDownload(c.EnvID(), containerID), nil)
	if err != nil {
		return fmt.Errorf("failed to download container logs: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := cmdutil.EnsureSuccessStatus(resp); statusErr != nil {
		return fmt.Errorf("failed to download container logs: %w", statusErr)
	}
	if target == "-" {
		if _, copyErr := output.Copy(cmd.Context(), output.Stdout(), resp.Body, output.TransferOptions{}); copyErr != nil {
			return fmt.Errorf("failed to download container logs: %w", copyErr)
		}
		return nil
	}

	outputPath, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("failed to create file %s: %w", target, err)
	}
	file, err := acfs.Host{Special: true}.OpenFile(cmd.Context(), outputPath, acfs.OpenOptions{
		Mode:     0o666,
		Write:    true,
		Create:   true,
		Truncate: true,
	})
	if err != nil {
		return fmt.Errorf("failed to create file %s: %w", target, err)
	}
	written, copyErr := output.Copy(cmd.Context(), file, resp.Body, output.TransferOptions{
		Total:        resp.ContentLength,
		Label:        "Downloading container logs",
		ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
	})
	if writeErr := errors.Join(copyErr, file.Close()); writeErr != nil {
		return fmt.Errorf("failed to save container logs: %w", writeErr)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(struct {
			Path  string `json:"path"`
			Bytes int64  `json:"bytes"`
		}{
			Path:  target,
			Bytes: written,
		})
	}
	output.Success("Saved %s (%s)", target, output.Bytes(written))
	return nil
}

func newStatsCmd() *cobra.Command {
	var once bool
	command := &cobra.Command{
		Use:          "stats [container-id|name]",
		Short:        "Show live container resource usage",
		Long:         "Show live CPU, memory, network and disk usage of one container, or of every container that is running when the command starts.",
		Args:         cobra.MaximumNArgs(1),
		Example:      "  arcane-cli containers stats\n  arcane-cli containers stats web --once",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			var selected []types.ContainerSummary
			if len(args) == 1 {
				resolved, fetchErr := ContainerRef.Fetch(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
				if fetchErr != nil {
					return fetchErr
				}
				if !resolved.State.Running {
					return fmt.Errorf("container %s is not running", containerDisplayName(resolved))
				}
				selected = []types.ContainerSummary{{ID: resolved.ID, Names: []string{resolved.Name}}}
			}
			return cmdutil.RunLive(cmd, c, cmdutil.LiveSpec{
				Headers:      []string{"ID", "NAME", "CPU", "MEMORY", "NET IN", "NET OUT", "DISK READ", "DISK WRITE", "PIDS"},
				Empty:        "No running containers",
				Once:         once,
				WarmupFrames: 1,
				Open: func(ctx context.Context, agentID string) (cmdutil.LiveSource, error) {
					targets := selected
					if targets == nil {
						listed, listErr := runningContainers(ctx, c, agentID)
						if listErr != nil || len(listed) == 0 {
							return cmdutil.LiveSource{}, listErr
						}
						targets = listed
					}
					ids := make([]string, len(targets))
					for i, target := range targets {
						ids[i] = target.ID
					}
					return cmdutil.LiveSource{
						Path:         clitypes.ContainersStatsStream(agentID),
						Subscription: types.ContainerResourceSampleSubscription{ContainerIDs: ids},
						Parse: func(frame []byte) ([]cmdutil.LiveItem, error) {
							return parseSamples(frame, agentID, targets)
						},
					}, nil
				},
			})
		},
	}
	command.Flags().BoolVar(&once, "once", false, "Print one sample and exit")
	return command
}

func runningContainers(ctx context.Context, c *client.Client, agentID string) ([]types.ContainerSummary, error) {
	listed, err := c.DoJSON[types.Paginated[types.ContainerSummary]](ctx, http.MethodGet, clitypes.Containers(agentID)+"?limit="+strconv.Itoa(cmdutil.ShowAllLimit), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list containers: %w", err)
	}
	running := make([]types.ContainerSummary, 0, len(listed.Data))
	for _, item := range listed.Data {
		if item.State == "running" {
			running = append(running, item)
		}
	}
	return running, nil
}

func parseSamples(frame []byte, agentID string, targets []types.ContainerSummary) ([]cmdutil.LiveItem, error) {
	var batch types.ContainerResourceSampleBatch
	if err := json.Unmarshal(frame, &batch); err != nil {
		return nil, fmt.Errorf("failed to decode container stats: %w", err)
	}
	if batch.Error != "" {
		return nil, errors.New(batch.Error)
	}
	items := make([]cmdutil.LiveItem, 0, len(targets))
	for _, target := range targets {
		sample := batch.Samples[target.ID]
		if sample == nil {
			continue
		}
		name := docker.ContainerNameFromNames(target.Names)
		cpu := "-"
		if sample.CPUPercent != nil {
			cpu = fmt.Sprintf("%.1f%%", *sample.CPUPercent)
		}
		items = append(items, cmdutil.LiveItem{
			Value: containerSample{
				AgentID:                 agentID,
				ContainerID:             target.ID,
				Name:                    name,
				ContainerResourceSample: *sample,
			},
			Row: []string{
				target.ID[:min(len(target.ID), 12)],
				name,
				cpu,
				output.UnsignedBytes(sample.MemoryUsageBytes) + " / " + output.UnsignedBytes(sample.MemoryLimitBytes),
				output.UnsignedBytes(sample.NetworkRxBytes),
				output.UnsignedBytes(sample.NetworkTxBytes),
				output.UnsignedBytes(sample.BlockReadBytes),
				output.UnsignedBytes(sample.BlockWriteBytes),
				strconv.FormatUint(sample.PIDs, 10),
			},
		})
	}
	return items, nil
}

func newTopCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "top <container-id|name>",
		Aliases:      []string{"processes"},
		Short:        "List the processes running in a container",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerProcesses]{
				Method:         http.MethodGet,
				Path:           clitypes.ContainerProcesses(c.EnvID(), resolved.ID),
				FailureMessage: "failed to list container processes",
				Render: func(data types.ContainerProcesses) error {
					return cmdutil.PrintTable(cmd, data.Titles, data.Processes)
				},
			})
		},
	}
}

func newMetricsCmd() *cobra.Command {
	var window types.MetricsRange
	command := &cobra.Command{
		Use:          "metrics <container-id|name>",
		Short:        "Show stored container resource usage",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			return cmdutil.RunResourceMetrics(cmd, c, clitypes.ContainerMetrics(c.EnvID(), resolved.ID), window)
		},
	}
	cmdutil.AddMetricsRangeFlag(command, &window)
	return command
}

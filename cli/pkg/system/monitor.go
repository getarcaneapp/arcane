package system

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	hostSample struct {
		AgentID string `json:"agentId"`
		types.SystemStats
	}
)

const (
	upgradeReconnectDelay = 2 * time.Second
	upgradeReconnectLimit = 5 * time.Minute
)

func newStatsCmd() *cobra.Command {
	var opts struct {
		interval int
		once     bool
	}
	cmd := &cobra.Command{
		Use:          "stats",
		Short:        "Show live host resource usage",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.interval < 1 || opts.interval > 60 {
				return errors.New("--interval must be between 1 and 60 seconds")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunLive(cmd, c, cmdutil.LiveSpec{
				Headers: []string{"HOST", "CPU", "MEMORY", "DISK", "LOAD", "NET IN", "NET OUT"},
				Empty:   "No host stats received",
				Once:    opts.once,
				Open: func(_ context.Context, agentID string) (cmdutil.LiveSource, error) {
					return cmdutil.LiveSource{
						Path:  clitypes.SystemStatsStream(agentID),
						Query: url.Values{"interval": {strconv.Itoa(opts.interval)}},
						Parse: func(frame []byte) ([]cmdutil.LiveItem, error) {
							return parseHostStats(frame, agentID)
						},
					}, nil
				},
			})
		},
	}
	cmd.Flags().IntVar(&opts.interval, "interval", 2, "Seconds between samples (1-60)")
	cmd.Flags().BoolVar(&opts.once, "once", false, "Print one sample and exit")
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func parseHostStats(frame []byte, agentID string) ([]cmdutil.LiveItem, error) {
	var stats types.SystemStats
	if err := json.Unmarshal(frame, &stats); err != nil {
		return nil, fmt.Errorf("failed to decode system stats: %w", err)
	}
	return []cmdutil.LiveItem{{
		Value: hostSample{
			AgentID:     agentID,
			SystemStats: stats,
		},
		Row: []string{
			cmp.Or(stats.Hostname, agentID),
			fmt.Sprintf("%.1f%%", stats.CPUUsage),
			output.UnsignedBytes(stats.MemoryUsage) + " / " + output.UnsignedBytes(stats.MemoryTotal),
			output.UnsignedBytes(stats.DiskUsage) + " / " + output.UnsignedBytes(stats.DiskTotal),
			fmt.Sprintf("%.2f %.2f %.2f", stats.LoadAverage1, stats.LoadAverage5, stats.LoadAverage15),
			output.UnsignedBytes(stats.NetworkRxBytes),
			output.UnsignedBytes(stats.NetworkTxBytes),
		},
	}}, nil
}

func newMetricsCmd() *cobra.Command {
	var window types.MetricsRange
	cmd := &cobra.Command{
		Use:          "metrics",
		Short:        "Show stored host resource usage",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			headers := []string{"TIME", "CPU", "MEMORY", "DISK", "LOAD", "NET IN", "NET OUT", "CPU TEMP"}
			return cmdutil.RunMetrics(cmd, c, clitypes.SystemMetrics(c.EnvID()), window, headers, func(point types.HostMetricPoint) []string {
				return []string{
					point.Timestamp.Local().Format(time.DateTime),
					fmt.Sprintf("%.1f%%", point.CPUPercent),
					output.UnsignedBytes(point.MemoryUsedBytes) + " / " + output.UnsignedBytes(point.MemoryTotalBytes),
					output.UnsignedBytes(point.DiskUsedBytes) + " / " + output.UnsignedBytes(point.DiskTotalBytes),
					fmt.Sprintf("%.2f %.2f %.2f", point.LoadAverage1, point.LoadAverage5, point.LoadAverage15),
					cmdutil.FormatRate(point.NetworkRxBytesPerSecond),
					cmdutil.FormatRate(point.NetworkTxBytesPerSecond),
					formatTemperature(point.CPUTemperature),
				}
			})
		},
	}
	cmdutil.AddMetricsRangeFlag(cmd, &window)
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newDiskUsageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "df",
		Short:        "Show disk space that can be reclaimed",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SystemDiskUsage]{
				Method:         http.MethodGet,
				Path:           clitypes.SystemDiskUsage(c.EnvID()),
				FailureMessage: "failed to get disk usage",
				Render: func(data types.SystemDiskUsage) error {
					return cmdutil.PrintTable(cmd, []string{"UNUSED IMAGES", "BUILD CACHE", "UNUSED VOLUMES", "STOPPED CONTAINERS", "TOTAL"}, [][]string{{
						output.Bytes(data.UnusedImagesBytes),
						output.Bytes(data.BuildCacheBytes),
						output.Bytes(data.UnusedVolumesBytes),
						output.Bytes(data.StoppedContainersBytes),
						output.Bytes(data.UnusedImagesBytes + data.BuildCacheBytes + data.UnusedVolumesBytes + data.StoppedContainersBytes),
					}})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newTemperaturesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "temperatures",
		Aliases:      []string{"temperature", "temps"},
		Short:        "Show host temperatures",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.HostTemperatures]{
				Method:         http.MethodGet,
				Path:           clitypes.SystemTemperatures(c.EnvID()),
				FailureMessage: "failed to get host temperatures",
				Render: func(data types.HostTemperatures) error {
					rows := [][]string{
						{"CPU", formatTemperature(data.CPUTemperature)},
						{"Memory", formatTemperature(data.MemoryTemperature)},
						{"Disk", formatTemperature(data.DiskTemperature)},
					}
					for _, sensor := range data.Sensors {
						rows = append(rows, []string{sensor.Key, formatTemperature(&sensor.Temperature)})
					}
					return cmdutil.PrintTable(cmd, []string{"SENSOR", "TEMPERATURE"}, rows)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func formatTemperature(celsius *float64) string {
	if celsius == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f °C", *celsius)
}

func newUpgradeProgressCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "progress",
		Short:        "Follow the latest upgrade of Arcane until it finishes",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			c.SetTimeout(0)
			var shown []string
			connected := false
			lastContact := time.Now()
			for {
				done, streamErr := followUpgrade(cmd, c, &shown, func() {
					connected, lastContact = true, time.Now()
				})
				if done || cmd.Context().Err() != nil {
					return streamErr
				}
				if !connected || time.Since(lastContact) > upgradeReconnectLimit {
					return fmt.Errorf("failed to follow the upgrade: %w", streamErr)
				}
				select {
				case <-cmd.Context().Done():
					return nil
				case <-time.After(upgradeReconnectDelay):
				}
			}
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func followUpgrade(cmd *cobra.Command, c *client.Client, shown *[]string, onEvent func()) (bool, error) {
	resp, err := c.Request(cmd.Context(), http.MethodGet, clitypes.SystemUpgradeProgress(c.EnvID()), nil, http.Header{"Accept": {"text/event-stream"}})
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := cmdutil.EnsureSuccessStatus(resp); statusErr != nil {
		return false, statusErr
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		payload, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event types.UpgradeProgressEvent
		if decodeErr := json.Unmarshal([]byte(payload), &event); decodeErr != nil {
			return true, fmt.Errorf("failed to decode upgrade progress: %w", decodeErr)
		}
		onEvent()
		if printErr := printUpgradeEvent(cmd, event, shown); printErr != nil {
			return true, printErr
		}
		if event.Type != types.UpgradeProgressEventDone {
			continue
		}
		if event.Message != "" {
			return true, fmt.Errorf("upgrade failed: %s", event.Message)
		}
		return true, nil
	}
	if cmd.Context().Err() != nil {
		return true, nil
	}
	return false, cmp.Or(scanner.Err(), io.ErrUnexpectedEOF)
}

func printUpgradeEvent(cmd *cobra.Command, event types.UpgradeProgressEvent, shown *[]string) error {
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSONLine(event)
	}
	if event.Type == types.UpgradeProgressEventDone {
		if event.Message == "" {
			output.Success("Running Arcane %s", event.ToVersion)
		}
		return nil
	}
	message := event.Message
	if _, quoted, found := strings.Cut(message, " msg="); found {
		if prefix, err := strconv.QuotedPrefix(quoted); err == nil {
			message, _ = strconv.Unquote(prefix)
		}
	}
	repeated := event.Replay && slices.ContainsFunc(*shown, func(line string) bool { return strings.HasPrefix(message, line) })
	if message == "" || repeated {
		return nil
	}
	*shown = append(*shown, message)
	if event.Type == types.UpgradeProgressEventStage {
		message = "Stage: " + message
	}
	percent := fmt.Sprintf("%3d%%", event.Percent)
	if event.Replay && event.Percent == 0 {
		percent = "    "
	}
	_, err := fmt.Fprintf(output.Stdout(), "%s  %s\n", percent, message)
	return err
}

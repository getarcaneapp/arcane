package cmdutil

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/types/v3"
)

func AddMetricsRangeFlag(cmd *cobra.Command, window *types.MetricsRange) {
	EnumVarP(cmd, cmd.Flags(), window, "range", "", types.MetricsRange1Hour, "How far back to look", types.MetricsRange1Hour, types.MetricsRange6Hours, types.MetricsRange1Day, types.MetricsRange7Days)
}

func RunMetrics[T any](cmd *cobra.Command, c *client.Client, path string, window types.MetricsRange, headers []string, row func(T) []string) error {
	return Run(cmd, c, Spec[types.MetricsHistory[T]]{
		Method:         http.MethodGet,
		Path:           AppendQuery(path, url.Values{"range": {string(window)}}),
		FailureMessage: "failed to get metrics",
		Render: func(history types.MetricsHistory[T]) error {
			if !history.Enabled {
				output.Warning("Metrics collection is turned off on this agent")
			}
			if len(history.Points) == 0 {
				output.Info("No metrics stored for the last %s", window)
				return nil
			}
			rows := make([][]string, len(history.Points))
			for i, point := range history.Points {
				rows[i] = row(point)
			}
			return PrintTable(cmd, headers, rows)
		},
	})
}

func RunResourceMetrics(cmd *cobra.Command, c *client.Client, path string, window types.MetricsRange) error {
	return RunMetrics(cmd, c, path, window, []string{"TIME", "CONTAINERS", "CPU", "MEMORY", "NET IN", "NET OUT", "DISK READ", "DISK WRITE"}, func(point types.ResourceMetricPoint) []string {
		return []string{
			point.Timestamp.Local().Format(time.DateTime),
			strconv.Itoa(point.Containers),
			fmt.Sprintf("%.1f%%", point.CPUPercent),
			output.UnsignedBytes(point.MemoryUsedBytes) + " / " + output.UnsignedBytes(point.MemoryLimitBytes),
			FormatRate(point.NetworkRxBytesPerSecond),
			FormatRate(point.NetworkTxBytesPerSecond),
			FormatRate(point.BlockReadBytesPerSecond),
			FormatRate(point.BlockWriteBytesPerSecond),
		}
	})
}

func FormatRate(rate *float64) string {
	if rate == nil {
		return "-"
	}
	return output.Bytes(int64(*rate)) + "/s"
}

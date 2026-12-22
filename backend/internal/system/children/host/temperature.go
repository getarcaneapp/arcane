package host

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/sensors"

	"getarcane.dev/types/v3"
)

const (
	minValidTemperatureCelsius = 0.0
	maxValidTemperatureCelsius = 150.0
)

var (
	memorySensorKeywords = []string{"spd5118", "jc42", "dimm", "ddr", "dram", "memory"}
	diskSensorKeywords   = []string{"nvme", "drivetemp", "sata", "ssd", "hdd"}
)

// Temperatures reads host CPU, memory, and disk thermal sensors.
func (s *Service) Temperatures(ctx context.Context) types.HostTemperatures {
	if hostSys := strings.TrimSpace(os.Getenv("HOST_SYS")); hostSys != "" {
		ctx = context.WithValue(ctx, common.EnvKey, common.EnvMap{common.HostSysEnvKey: hostSys})
	}

	// gopsutil returns the readings it could collect together with a warnings error when
	// individual sensors fail, so only give up when nothing was read at all.
	readings, err := sensors.TemperaturesWithContext(ctx)
	if len(readings) == 0 {
		return types.HostTemperatures{}
	}
	if err != nil {
		slog.DebugContext(ctx, "Some host temperature sensors could not be read", "error", err)
	}

	const (
		cpu = iota
		memory
		disk
		groupCount
	)
	var bestPriority int
	var sums [groupCount]float64
	var counts [groupCount]int
	sensorList := make([]types.TemperatureSensor, 0, len(readings))

	for _, r := range readings {
		if math.IsNaN(r.Temperature) || r.Temperature <= minValidTemperatureCelsius || r.Temperature > maxValidTemperatureCelsius {
			continue
		}
		key := cmp.Or(strings.TrimSpace(r.SensorKey), "unknown")
		sensorList = append(sensorList, types.TemperatureSensor{ //exhaustruct:enforce
			Key:         key,
			Temperature: r.Temperature,
		})

		lower := strings.ToLower(key)
		matches := func(keyword string) bool { return strings.Contains(lower, keyword) }
		var group int
		switch priority := cpuSensorPriority(lower); {
		case priority > 0:
			if bestPriority != 0 && priority > bestPriority {
				continue
			}
			if priority != bestPriority {
				bestPriority = priority
				sums[cpu], counts[cpu] = 0, 0
			}
			group = cpu
		case slices.ContainsFunc(memorySensorKeywords, matches):
			group = memory
		case slices.ContainsFunc(diskSensorKeywords, matches):
			group = disk
		default:
			continue
		}
		sums[group] += r.Temperature
		counts[group]++
	}

	var averages [groupCount]*float64
	for group, count := range counts {
		if count > 0 {
			averages[group] = new(math.Round(sums[group]/float64(count)*10) / 10)
		}
	}

	//exhaustruct:enforce
	return types.HostTemperatures{
		CPUTemperature:    averages[cpu],
		MemoryTemperature: averages[memory],
		DiskTemperature:   averages[disk],
		Sensors:           sensorList,
	}
}

// cpuSensorPriority ranks known CPU thermal sensors (lower is higher priority; 0 means not a CPU sensor).
func cpuSensorPriority(key string) int {
	switch {
	case strings.Contains(key, "tctl") || strings.Contains(key, "tdie") || strings.Contains(key, "package_id"):
		return 1
	case strings.Contains(key, "k10temp") || strings.Contains(key, "zenpower") || strings.Contains(key, "coretemp"):
		return 2
	case strings.Contains(key, "cpu_thermal") || strings.Contains(key, "cpu-thermal") ||
		strings.Contains(key, "soc_thermal") || strings.Contains(key, "bcm2835_thermal") ||
		strings.Contains(key, "x86_pkg_temp"):
		return 3
	case strings.Contains(key, "cpu"):
		return 4
	default:
		return 0
	}
}

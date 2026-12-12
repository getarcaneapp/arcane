package host

import (
	"cmp"
	"context"
	"math"
	"os"
	"strings"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/sensors"

	"getarcane.dev/types/v3"
)

type (
	cpuSensorMatch struct {
		priority int
		sum      float64
		count    int
	}
)

const (
	minValidTemperatureCelsius = 0.0
	maxValidTemperatureCelsius = 150.0
)

var (
	memorySensorKeywords = []string{"spd5118", "jc42", "dimm", "ddr", "dram", "memory"}
	diskSensorKeywords   = []string{"nvme", "drivetemp", "sata", "ssd", "hdd"}
)

func (s *Service) Temperatures(ctx context.Context) types.HostTemperatures {
	return readHostTemperatures(ctx)
}

func readHostTemperatures(ctx context.Context) types.HostTemperatures {
	if hostSys := strings.TrimSpace(os.Getenv("HOST_SYS")); hostSys != "" {
		ctx = context.WithValue(ctx, common.EnvKey, common.EnvMap{common.HostSysEnvKey: hostSys})
	}

	readings, err := sensors.TemperaturesWithContext(ctx)
	if err != nil || len(readings) == 0 {
		return types.HostTemperatures{}
	}

	var cpuBest cpuSensorMatch
	var memSum, diskSum float64
	var memCount, diskCount int
	sensorList := make([]types.TemperatureSensor, 0, len(readings))

	for _, r := range readings {
		if !isValidTemperature(r.Temperature) {
			continue
		}
		key := cmp.Or(strings.TrimSpace(r.SensorKey), "unknown")
		sensorList = append(sensorList, types.TemperatureSensor{ //exhaustruct:enforce
			Key:         key,
			Temperature: r.Temperature,
		})

		lower := strings.ToLower(key)
		if priority := cpuSensorPriority(lower); priority > 0 {
			if priority < cpuBest.priority || cpuBest.priority == 0 {
				cpuBest = cpuSensorMatch{
					priority: priority,
					sum:      r.Temperature,
					count:    1,
				}
			} else if priority == cpuBest.priority {
				cpuBest.sum += r.Temperature
				cpuBest.count++
			}
			continue
		}
		if matchesAnyKeyword(lower, memorySensorKeywords) {
			memSum += r.Temperature
			memCount++
			continue
		}
		if matchesAnyKeyword(lower, diskSensorKeywords) {
			diskSum += r.Temperature
			diskCount++
		}
	}

	//exhaustruct:enforce
	return types.HostTemperatures{
		CPUTemperature:    averageOrNil(cpuBest.sum, cpuBest.count),
		MemoryTemperature: averageOrNil(memSum, memCount),
		DiskTemperature:   averageOrNil(diskSum, diskCount),
		Sensors:           sensorList,
	}
}

func isValidTemperature(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > minValidTemperatureCelsius && v <= maxValidTemperatureCelsius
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

func matchesAnyKeyword(key string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(key, kw) {
			return true
		}
	}
	return false
}

func averageOrNil(sum float64, count int) *float64 {
	if count <= 0 {
		return nil
	}
	return new(math.Round((sum/float64(count))*10) / 10)
}

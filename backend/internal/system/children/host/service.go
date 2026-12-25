package host

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/sys/cgroup"

	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/system"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		appCtx             context.Context
		settingsService    *settingsInternal.SettingsService
		dockerHostMemory   func(ctx context.Context) (uint64, uint64, bool)
		cgroupCache        *cgroup.Cache
		diskUsagePathCache *cache.Cache[struct{}, string]
		partitionsCache    *cache.Cache[struct{}, []disk.PartitionStat]
		gpuMonitor         atomic.Pointer[system.GPUMonitor]
		static             struct {
			hostname string
			cpuCount int
			once     sync.Once
		}
		gpuMonitorOnce sync.Once
	}

	ServiceParams struct {
		// Ctx bounds the GPU settings subscription.
		Ctx             context.Context
		SettingsService *settingsInternal.SettingsService
		// DockerHostMemory reports the Docker host's memory when Arcane runs in a container sharing its cgroup namespace.
		DockerHostMemory func(ctx context.Context) (uint64, uint64, bool)
	}
)

const (
	cgroupCacheTTL = 30 * time.Second
	// Mounts rarely change; usage is read fresh on every sample.
	partitionsCacheTTL = time.Minute
)

func NewService(p ServiceParams) *Service {
	return &Service{
		appCtx:             p.Ctx,
		settingsService:    p.SettingsService,
		dockerHostMemory:   p.DockerHostMemory,
		cgroupCache:        cgroup.NewCache(cgroup.CacheConfig{TTL: cgroupCacheTTL}),
		diskUsagePathCache: &cache.Cache[struct{}, string]{Capacity: 1, TTL: 5 * time.Minute},
		partitionsCache:    &cache.Cache[struct{}, []disk.PartitionStat]{Capacity: 1, TTL: partitionsCacheTTL},
	}
}

// gpu starts tracking the GPU settings on first use, so constructing the service has no side effects.
func (s *Service) gpu() *system.GPUMonitor {
	s.gpuMonitorOnce.Do(func() {
		newGPUMonitor := func() *system.GPUMonitor {
			return system.NewGPUMonitor(s.settingsService.GetBoolSetting(s.appCtx, "gpuMonitoringEnabled"), s.settingsService.GetStringSetting(s.appCtx, "gpuType"))
		}
		s.gpuMonitor.Store(newGPUMonitor())
		context.AfterFunc(s.appCtx, s.settingsService.SubscribeSettingsChanges([]string{"gpuMonitoringEnabled", "gpuType"}, func([]types.SettingUpdate) {
			s.gpuMonitor.Store(newGPUMonitor())
		}))
	})
	return s.gpuMonitor.Load()
}

// Collect samples host resources; cpuUsage comes from the caller, which owns the CPU sampling window.
func (s *Service) Collect(ctx context.Context, cpuUsage float64) types.SystemStats {
	s.static.once.Do(func() {
		cpuCount, err := cpu.Counts(true)
		if err != nil {
			cpuCount = runtime.NumCPU()
		}
		hostInfo, _ := host.Info()
		s.static.cpuCount = cpuCount
		s.static.hostname = kit.FromPtr(hostInfo).Hostname
	})

	var memUsed, memTotal uint64
	if memInfo, _ := mem.VirtualMemory(); memInfo != nil {
		// gopsutil counts ZFS ARC as used memory; treat the reclaimable portion as cache, matching btop/htop.
		memUsed = memInfo.Used - min(memInfo.Used, cgroup.ZFSARCReclaimable())
		memTotal = memInfo.Total
	}
	cpuCount, memUsed, memTotal := s.applyCgroupLimits(ctx, s.static.cpuCount, memUsed, memTotal)

	diskUsagePath, found, err := s.diskUsagePathCache.GetOrLoad(struct{}{}, func(struct{}) (string, bool, error) {
		return cmp.Or(s.settingsService.GetSettingsConfig().DiskUsagePath.Value, "/"), true, nil
	})
	disks := s.readDisks(ctx, kit.Ternary(err != nil || !found, "/", diskUsagePath))
	var diskUsed, diskTotal uint64
	for _, d := range disks {
		diskUsed += d.UsedBytes
		diskTotal += d.TotalBytes
	}

	var gpuStats []types.GPUStats
	if monitor := s.gpu(); monitor != nil && monitor.Enabled() {
		if stats, statsErr := monitor.Stats(ctx); statsErr == nil {
			gpuStats = stats
		}
	}

	// Windows has no load average: gopsutil emulates one from a PDH counter in
	// a background goroutine that panics where pdh.dll lacks PdhOpenQuery
	// (Nano Server ltsc2025), taking the whole agent down.
	var loadAvg *load.AvgStat
	if runtime.GOOS != "windows" {
		loadAvg, _ = load.AvgWithContext(ctx)
	}
	rxBytes, txBytes := readNetworkCounters(ctx)
	temps := s.Temperatures(ctx)

	return types.SystemStats{ //exhaustruct:enforce
		CPUUsage:          cpuUsage,
		MemoryUsage:       memUsed,
		MemoryTotal:       memTotal,
		DiskUsage:         diskUsed,
		DiskTotal:         diskTotal,
		Disks:             disks,
		CPUTemperature:    temps.CPUTemperature,
		MemoryTemperature: temps.MemoryTemperature,
		DiskTemperature:   temps.DiskTemperature,
		CPUCount:          cpuCount,
		Architecture:      runtime.GOARCH,
		Platform:          runtime.GOOS,
		Hostname:          s.static.hostname,
		GPUCount:          len(gpuStats),
		GPUs:              gpuStats,
		LoadAverage1:      kit.FromPtr(loadAvg).Load1,
		LoadAverage5:      kit.FromPtr(loadAvg).Load5,
		LoadAverage15:     kit.FromPtr(loadAvg).Load15,
		NetworkRxBytes:    rxBytes,
		NetworkTxBytes:    txBytes,
		SampledAt:         time.Now(),
	}
}

// readDisks reports the disk usage path's filesystem first, then every other disk mounted where Arcane can see it.
func (s *Service) readDisks(ctx context.Context, mainPath string) []types.HostDiskUsage {
	main, err := disk.UsageWithContext(ctx, mainPath)
	if (err != nil || main == nil || main.Total == 0) && mainPath != "/" {
		mainPath = "/"
		main, _ = disk.UsageWithContext(ctx, mainPath)
	}
	partitions, _, _ := s.partitionsCache.GetOrLoad(struct{}{}, func(struct{}) ([]disk.PartitionStat, bool, error) {
		partitions, listErr := listDiskPartitions(ctx)
		return partitions, listErr == nil, listErr
	})
	return collectDisks(ctx, mainPath, main, partitions)
}

func (s *Service) applyCgroupLimits(ctx context.Context, cpuCount int, memUsed, memTotal uint64) (int, uint64, uint64) {
	if cgroup.IsDockerContainer() {
		if used, total, ok := s.dockerHostMemory(ctx); ok {
			return cpuCount, used, total
		}
		return cpuCount, memUsed, memTotal
	}
	cpuCount = applyCPUAffinityLimit(cpuCount)
	cgroupLimits := s.cgroupCache.Get()
	if cgroupLimits == nil {
		return cpuCount, memUsed, memTotal
	}

	if limit := cgroupLimits.MemoryLimit; limit > 0 {
		limitUint := uint64(limit)
		if memTotal == 0 || limitUint < memTotal {
			memTotal = limitUint
			if cgroupLimits.MemoryUsage > 0 {
				memUsed = uint64(cgroupLimits.MemoryUsage)
			}
		}
	}
	if cgroupLimits.CPUCount > 0 && (cpuCount == 0 || cgroupLimits.CPUCount < cpuCount) {
		cpuCount = cgroupLimits.CPUCount
	}
	return cpuCount, memUsed, memTotal
}

// readNetworkCounters sums physical interface counters from PID 1's network namespace,
// which is the host's when HOST_PROC points at a bind-mounted host /proc.
func readNetworkCounters(ctx context.Context) (uint64, uint64) {
	netDir := filepath.Join(cmp.Or(os.Getenv("HOST_PROC"), "/proc"), "1", "net")
	counters, err := net.IOCountersByFileWithContext(ctx, true, filepath.Join(netDir, "dev"))
	if err != nil {
		counters, err = net.IOCountersWithContext(ctx, true)
	}
	if err != nil {
		return 0, 0
	}
	stacked := stackedInterfaces(netDir)
	var rx, tx uint64
	for _, counter := range counters {
		if isVirtualInterface(counter.Name) || stacked[counter.Name] {
			continue
		}
		rx += counter.BytesRecv
		tx += counter.BytesSent
	}
	return rx, tx
}

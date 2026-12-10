package host

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/disk"

	"getarcane.dev/types/v3"
)

const maxDisks = 16

var (
	virtualInterfacePrefixes = []string{"lo", "veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "podman", "vxlan", "tun", "tap"}
	// Read-only images and boot partitions are full by design and say nothing about free space.
	skippedFstypes = []string{"squashfs", "iso9660"}
)

func applyCPUAffinityLimit(cpuCount int) int {
	if n := runtime.NumCPU(); n > 0 && (cpuCount == 0 || n < cpuCount) {
		return n
	}
	return cpuCount
}

// isVirtualInterface skips loopback and container plumbing, whose traffic the physical interfaces already count.
func isVirtualInterface(name string) bool {
	for _, prefix := range virtualInterfacePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// stackedInterfaces names the interfaces whose traffic another interface already counts: bond members,
// which the bond totals, and VLANs, which their parent link totals. netDir is a /proc/<pid>/net directory.
func stackedInterfaces(netDir string) map[string]bool {
	stacked := map[string]bool{}
	bonds, _ := os.ReadDir(filepath.Join(netDir, "bonding"))
	for _, bond := range bonds {
		raw, err := os.ReadFile(filepath.Join(netDir, "bonding", bond.Name()))
		if err != nil {
			continue
		}
		for line := range strings.Lines(string(raw)) {
			if member, ok := strings.CutPrefix(line, "Slave Interface:"); ok {
				stacked[strings.TrimSpace(member)] = true
			}
		}
	}
	// VLAN rows read "eth0.100 | 100 | eth0"; the header lines have fewer columns.
	raw, _ := os.ReadFile(filepath.Join(netDir, "vlan", "config"))
	for line := range strings.Lines(string(raw)) {
		if fields := strings.Split(line, "|"); len(fields) == 3 {
			stacked[strings.TrimSpace(fields[0])] = true
		}
	}
	return stacked
}

// listDiskPartitions lists the disk-backed mounts in Arcane's own mount namespace.
func listDiskPartitions(ctx context.Context) ([]disk.PartitionStat, error) {
	// HOST_PROC may point at the host's /proc, whose mount paths are unreachable from inside a container.
	ctx = context.WithValue(ctx, common.EnvKey, common.EnvMap{common.HostProcMountinfo: "/proc/self/mountinfo"})
	// Bind mounts are how a container sees extra disks, and gopsutil drops them unless asked for all mounts.
	partitions, err := disk.PartitionsWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	filesystems := diskFilesystems()
	return slices.DeleteFunc(partitions, func(p disk.PartitionStat) bool {
		if slices.Contains(skippedFstypes, p.Fstype) || p.Mountpoint == "/boot" || strings.HasPrefix(p.Mountpoint, "/boot/") {
			return true
		}
		if filesystems == nil {
			return !strings.HasPrefix(p.Device, "/dev/")
		}
		return !filesystems[p.Fstype]
	}), nil
}

// diskFilesystems returns the kernel's disk-backed filesystem types (those not marked nodev, plus zfs);
// nil where /proc/filesystems does not exist.
func diskFilesystems() map[string]bool {
	raw, err := os.ReadFile("/proc/filesystems")
	if err != nil {
		return nil
	}
	filesystems := map[string]bool{"zfs": true}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		if line := scanner.Text(); !strings.HasPrefix(line, "nodev") {
			filesystems[strings.TrimSpace(line)] = true
		}
	}
	return filesystems
}

// collectDisks reads each filesystem once: bind mounts share a device, and the main path's
// filesystem is folded into the partition it lives on.
func collectDisks(ctx context.Context, mainPath string, main *disk.UsageStat, partitions []disk.PartitionStat) []types.HostDiskUsage {
	disks := make([]types.HostDiskUsage, 0, 1)
	hasMain := main != nil && main.Total > 0
	if hasMain {
		disks = append(disks, types.HostDiskUsage{ //exhaustruct:enforce
			Mountpoint: mainPath,
			Device:     "",
			Fstype:     main.Fstype,
			UsedBytes:  main.Used,
			TotalBytes: main.Total,
		})
	}
	mainID, mainIdentified := filesystemID(mainPath)
	// The shortest mountpoint names a filesystem best, such as /mnt/data over /mnt/data/app.
	partitions = slices.SortedFunc(slices.Values(partitions), func(a, b disk.PartitionStat) int {
		return cmp.Or(cmp.Compare(len(a.Mountpoint), len(b.Mountpoint)), strings.Compare(a.Mountpoint, b.Mountpoint))
	})
	seen := map[string]bool{}
	// Index of the partition holding the main path, by filesystem identity and by size.
	identical, sameSized := 0, 0
	for _, partition := range partitions {
		if len(disks) >= maxDisks {
			break
		}
		if seen[partition.Device] {
			continue
		}
		seen[partition.Device] = true
		usage, err := disk.UsageWithContext(ctx, partition.Mountpoint)
		if err != nil || usage.Total == 0 {
			continue
		}
		if hasMain {
			id, identified := filesystemID(partition.Mountpoint)
			switch {
			case identical == 0 && mainIdentified && identified && id == mainID:
				identical = len(disks)
			case sameSized == 0 && sameFilesystem(main, usage):
				sameSized = len(disks)
			}
		}
		disks = append(disks, types.HostDiskUsage{ //exhaustruct:enforce
			Mountpoint: partition.Mountpoint,
			Device:     partition.Device,
			Fstype:     partition.Fstype,
			UsedBytes:  usage.Used,
			TotalBytes: usage.Total,
		})
	}
	// shortcut: an overlay root can report its own filesystem ID, so size decides when no partition shares the
	// main path's ID; two equally full same-sized disks can then be mistaken. Upgrade if the kernel exposes the backing device.
	if duplicate := cmp.Or(identical, sameSized); duplicate > 0 {
		disks[0].Device = disks[duplicate].Device
		disks[0].Fstype = disks[duplicate].Fstype
		disks = slices.Delete(disks, duplicate, duplicate+1)
	}
	if len(disks) > 1 {
		slices.SortFunc(disks[1:], func(a, b types.HostDiskUsage) int { return strings.Compare(a.Mountpoint, b.Mountpoint) })
	}
	return disks
}

// sameFilesystem guesses whether two statfs readings come from one filesystem when its identity is unknown; usage may move a little between reads.
func sameFilesystem(a, b *disk.UsageStat) bool {
	if a.Total != b.Total {
		return false
	}
	diff := max(a.Used, b.Used) - min(a.Used, b.Used)
	return diff <= a.Total/1000
}

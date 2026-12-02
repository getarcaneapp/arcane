//go:build linux

package startup

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"syscall"

	"github.com/samber/mo"
	"golang.org/x/sys/unix"

	"kit.getarcane.app/acfs"
	"kit.getarcane.app/acfs/types"
)

func dropRuntimeIdentity(ctx context.Context, req runtimeIdentityRequest) error {
	groups := runtimeIdentitySupplementaryGroups(ctx, req.DockerHost, resolveSocketGroup)
	gids := make([]int, 0, len(groups))
	for _, group := range groups {
		gids = append(gids, int(group))
	}

	if setgroupsErr := syscall.Setgroups(gids); setgroupsErr != nil {
		return fmt.Errorf("set runtime identity groups: %w", setgroupsErr)
	}
	if setgidErr := syscall.Setgid(int(req.CredentialGID)); setgidErr != nil {
		return fmt.Errorf("set runtime identity gid: %w", setgidErr)
	}
	if setuidErr := syscall.Setuid(int(req.CredentialUID)); setuidErr != nil {
		return fmt.Errorf("set runtime identity uid: %w", setuidErr)
	}
	// Dropping from root clears dumpable, which makes /proc/self/* unreadable by the runtime UID.
	if prctlErr := unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0); prctlErr != nil {
		slog.WarnContext(ctx, "Failed to restore process dumpable flag after dropping runtime identity", "error", prctlErr)
	}

	if setenvErr := os.Setenv("DOCKER_HOST", req.DockerHost); setenvErr != nil {
		return fmt.Errorf("set runtime identity docker host: %w", setenvErr)
	}
	return nil
}

func resolveSocketGroup(ctx context.Context, socketPath string) mo.Option[uint32] {
	entry, err := acfs.Host{}.Stat(ctx, socketPath, types.StatOptions{FollowFinal: true})
	if err != nil {
		return mo.None[uint32]()
	}

	return mo.Some(uint32(entry.GID))
}

package volumes

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"uuid"

	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/docker"
)

type (
	cleanupReadCloser struct {
		io.ReadCloser

		cleanup func()
	}
)

func (c *cleanupReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cleanup()
	return err
}

func DownloadFileFromContainer(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	containerID string,
	containerPath string,
	cleanup func(),
) (io.ReadCloser, int64, error) {
	reader, size, err := docker.CopyFromContainer(ctx, dockerClient, containerID, containerPath)
	if err != nil {
		cleanup()
		return nil, 0, fmt.Errorf("failed to download: %w", err)
	}

	return &cleanupReadCloser{
		ReadCloser: reader,
		cleanup:    cleanup,
	}, size, nil
}

func CopyToVolume(ctx context.Context, dockerClient *mobyClient.Client, containerID, directory string, copyTo func(directory string) error) error {
	if runtime.GOOS != "windows" {
		return copyTo(directory)
	}
	if _, err := dockerClient.ContainerStart(ctx, containerID, mobyClient.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start the container that copies into the volume: %w", err)
	}
	staging := "/tmp/" + uuid.New().String()
	if err := execProjectVolumeHolder(ctx, dockerClient, containerID, io.Discard, "mkdir", "-p", staging); err != nil {
		return err
	}
	if err := copyTo(staging); err != nil {
		return err
	}
	return execProjectVolumeHolder(ctx, dockerClient, containerID, io.Discard, "sh", "-c", `trap 'rm -rf -- "$1"' EXIT; `+copyTreeScript, "sh", staging, directory)
}

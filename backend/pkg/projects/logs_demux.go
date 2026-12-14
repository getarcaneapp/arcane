package projects

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/docker/cli/cli/command"

	mobyStdCopy "github.com/moby/moby/api/pkg/stdcopy"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
)

type (
	logsDemuxCompatibleDockerCli struct {
		command.Cli

		apiClient mobyClient.APIClient
	}

	logsDemuxDockerClient struct {
		mobyClient.APIClient

		containerTty map[string]bool

		ttyMu sync.RWMutex
	}

	stderrMarkedDemuxedStream struct {
		upstream io.ReadCloser
		err      error
		src      *bufio.Reader
		pending  [2][]byte
		out      bytes.Buffer
	}
)

const (
	maxLogEntryBytes = 64 * 1024
)

func (c *logsDemuxCompatibleDockerCli) Client() mobyClient.APIClient {
	return c.apiClient
}

func wrapDockerCLIWithLogsDemux(cli command.Cli) command.Cli {
	if cli == nil {
		return nil
	}
	return &logsDemuxCompatibleDockerCli{
		Cli: cli,
		apiClient: &logsDemuxDockerClient{
			APIClient:    compat.WrapDockerAPIClientForInspectCompatibility(cli.Client()),
			containerTty: make(map[string]bool, 8),
		},
	}
}

func (c *logsDemuxDockerClient) ContainerInspect(ctx context.Context, containerID string, options mobyClient.ContainerInspectOptions) (mobyClient.ContainerInspectResult, error) {
	result, err := c.APIClient.ContainerInspect(ctx, containerID, options)
	if err == nil && result.Container.Config != nil {
		c.recordContainerTTY(containerID, result.Container.Config.Tty)
	}
	return result, err
}

func (c *logsDemuxDockerClient) ContainerLogs(ctx context.Context, containerID string, options mobyClient.ContainerLogsOptions) (mobyClient.ContainerLogsResult, error) {
	resp, err := c.APIClient.ContainerLogs(ctx, containerID, options)
	if err != nil {
		return resp, err
	}

	tty, known := c.containerTTY(containerID)
	if tty || !known || !options.ShowStdout || !options.ShowStderr {
		return resp, nil
	}

	return &stderrMarkedDemuxedStream{upstream: resp, src: bufio.NewReader(resp)}, nil
}

func (c *logsDemuxDockerClient) recordContainerTTY(containerID string, tty bool) {
	key := strings.ToLower(strings.TrimSpace(containerID))
	c.ttyMu.Lock()
	defer c.ttyMu.Unlock()
	c.containerTty[key] = tty
}

func (c *logsDemuxDockerClient) containerTTY(containerID string) (tty, known bool) {
	key := strings.ToLower(strings.TrimSpace(containerID))
	c.ttyMu.RLock()
	defer c.ttyMu.RUnlock()
	tty, known = c.containerTty[key]
	return tty, known
}

func (s *stderrMarkedDemuxedStream) Read(p []byte) (int, error) {
	for s.out.Len() == 0 {
		if s.err != nil {
			return 0, s.err
		}
		s.ingestFrame()
	}
	return s.out.Read(p)
}

func (s *stderrMarkedDemuxedStream) Close() error {
	return s.upstream.Close()
}

func (s *stderrMarkedDemuxedStream) ingestFrame() {
	var header [8]byte
	if _, err := io.ReadFull(s.src, header[:]); err != nil {
		s.finish(err)
		return
	}
	payload := make([]byte, binary.BigEndian.Uint32(header[4:]))
	if _, err := io.ReadFull(s.src, payload); err != nil {
		s.finish(err)
		return
	}
	if header[0] == byte(mobyStdCopy.Systemerr) {
		s.finish(fmt.Errorf("error from daemon in stream: %s", payload))
		return
	}

	stream := kit.Ternary(header[0] == byte(mobyStdCopy.Stderr), 1, 0)
	s.pending[stream] = append(s.pending[stream], payload...)
	buf := s.pending[stream]
	for len(buf) > 0 {
		nl := bytes.IndexByte(buf, '\n')
		if nl < 0 || nl > maxLogEntryBytes {
			if len(buf) < maxLogEntryBytes {
				break
			}
			s.emitLine(stream, buf[:maxLogEntryBytes])
			buf = buf[maxLogEntryBytes:]
			continue
		}
		s.emitLine(stream, buf[:nl])
		buf = buf[nl+1:]
	}
	s.pending[stream] = buf
}

func (s *stderrMarkedDemuxedStream) finish(err error) {
	for stream, rest := range s.pending {
		if len(rest) > 0 {
			s.emitLine(stream, rest)
			s.pending[stream] = nil
		}
	}
	s.err = err
}

func (s *stderrMarkedDemuxedStream) emitLine(stream int, line []byte) {
	size := len(line) + 1
	if stream == 1 {
		size += len(stderrLogLinePrefix)
	}
	var header [8]byte
	header[0] = byte(mobyStdCopy.Stdout)
	binary.BigEndian.PutUint32(header[4:], uint32(size)) //nolint:gosec // entries are capped at maxLogEntryBytes
	s.out.Write(header[:])
	if stream == 1 {
		s.out.WriteString(stderrLogLinePrefix)
	}
	s.out.Write(line)
	s.out.WriteByte('\n')
}

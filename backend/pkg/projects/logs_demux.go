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
	"time"

	"github.com/docker/cli/cli/command"
	"github.com/docker/compose/v5/pkg/api"

	mobyStdCopy "github.com/moby/moby/api/pkg/stdcopy"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"

	"getarcane.dev/types/v3"
)

type (
	logsDemuxCompatibleDockerCli struct {
		command.Cli

		apiClient mobyClient.APIClient
	}

	logsDemuxDockerClient struct {
		mobyClient.APIClient

		sources map[string]logSource
		options types.LogStreamOptions
		mu      sync.RWMutex
	}

	logSource struct {
		name string
		tty  bool
	}

	stderrMarkedDemuxedStream struct {
		upstream     io.ReadCloser
		err          error
		src          *bufio.Reader
		pending      [2][]byte
		continuation [2]string
		out          bytes.Buffer
		timestamps   bool
	}
)

const (
	maxLogEntryBytes = 64 * 1024
)

func (c *logsDemuxCompatibleDockerCli) Client() mobyClient.APIClient {
	return c.apiClient
}

func wrapDockerCLIWithLogsDemux(cli command.Cli, options types.LogStreamOptions) command.Cli {
	if cli == nil {
		return nil
	}
	return &logsDemuxCompatibleDockerCli{
		Cli: cli,
		apiClient: &logsDemuxDockerClient{
			APIClient: compat.WrapDockerAPIClientForInspectCompatibility(cli.Client()),
			options:   options,
			sources:   make(map[string]logSource, 8),
		},
	}
}

func (c *logsDemuxDockerClient) ContainerInspect(ctx context.Context, containerID string, options mobyClient.ContainerInspectOptions) (mobyClient.ContainerInspectResult, error) {
	result, err := c.APIClient.ContainerInspect(ctx, containerID, options)
	if err == nil && result.Container.Config != nil {
		// Compose strips the project prefix only for default replica names.
		name := strings.TrimPrefix(result.Container.Name, "/")
		labels := result.Container.Config.Labels
		replica := labels[api.ServiceLabel] + api.Separator + labels[api.ContainerNumberLabel]
		if name == labels[api.ProjectLabel]+api.Separator+replica {
			name = replica
		}
		c.mu.Lock()
		c.sources[strings.ToLower(strings.TrimSpace(containerID))] = logSource{name: name, tty: result.Container.Config.Tty}
		c.mu.Unlock()
	}
	return result, err
}

func (c *logsDemuxDockerClient) ContainerLogs(ctx context.Context, containerID string, options mobyClient.ContainerLogsOptions) (mobyClient.ContainerLogsResult, error) {
	c.mu.RLock()
	source, known := c.sources[strings.ToLower(strings.TrimSpace(containerID))]
	c.mu.RUnlock()
	// Leave Compose's own restart cursors and unseen containers alone.
	since := options.Since
	if resume := c.options.SinceBySource[source.name]; known && resume != "" && since == c.options.Since {
		since = resume
	}
	resp, err := c.APIClient.ContainerLogs(ctx, containerID, mobyClient.ContainerLogsOptions{ //exhaustruct:enforce
		ShowStdout: options.ShowStdout,
		ShowStderr: options.ShowStderr,
		Since:      since,
		Until:      options.Until,
		Timestamps: options.Timestamps,
		Follow:     options.Follow,
		Tail:       options.Tail,
		Details:    options.Details,
	})
	if err != nil {
		return resp, err
	}

	if source.tty || !known || !options.ShowStdout || !options.ShowStderr {
		return resp, nil
	}

	return &stderrMarkedDemuxedStream{upstream: resp, src: bufio.NewReader(resp), timestamps: options.Timestamps}, nil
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
			if s.timestamps && s.continuation[stream] == "" {
				if stamp, _, ok := bytes.Cut(buf[:maxLogEntryBytes], []byte(" ")); ok {
					if _, err := time.Parse(time.RFC3339Nano, string(stamp)); err == nil {
						s.continuation[stream] = string(stamp) + " "
					}
				}
			}
			buf = buf[maxLogEntryBytes:]
			continue
		}
		s.emitLine(stream, buf[:nl])
		s.continuation[stream] = ""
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
	size := len(s.continuation[stream]) + len(line) + 1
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
	s.out.WriteString(s.continuation[stream])
	s.out.Write(line)
	s.out.WriteByte('\n')
}

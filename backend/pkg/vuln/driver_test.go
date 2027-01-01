package vuln

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"

	"getarcane.dev/types/v3"
)

func TestDecodeTrivyReportFromFileInternal_RecoversFromPrefixedAndTrailingNoise(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "trivy-report-noisy-*.json")
	require.NoError(t, err)
	defer func() {
		require.NoError(t, os.Remove(tmpFile.Name()))
	}()
	defer func() {
		require.NoError(t, tmpFile.Close())
	}()

	report := types.TrivyReport{
		SchemaVersion: 2,
		ArtifactName:  "ghcr.io/getarcaneapp/example:latest",
		ArtifactType:  "container_image",
		Results: []types.TrivyResults{
			{Target: "alpine:3.20", Class: "os-pkgs", Type: "alpine"},
		},
	}

	reportBytes, err := json.Marshal(report)
	require.NoError(t, err)

	_, err = tmpFile.WriteString("WARN scanner warming cache\n")
	require.NoError(t, err)
	_, err = tmpFile.Write(reportBytes)
	require.NoError(t, err)
	_, err = tmpFile.WriteString("\nINFO scan completed\n")
	require.NoError(t, err)

	decoded, err := DecodeReportFromFile(tmpFile)
	require.NoError(t, err)
	require.NotNil(t, decoded)
	require.Equal(t, report.ArtifactName, decoded.ArtifactName)
	require.Equal(t, report.SchemaVersion, decoded.SchemaVersion)
}

func TestDecodeTrivyReportFromFileInternal_SelectsReportFromMultipleJSONObjects(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "trivy-report-multi-json-*.json")
	require.NoError(t, err)
	defer func() {
		require.NoError(t, os.Remove(tmpFile.Name()))
	}()
	defer func() {
		require.NoError(t, tmpFile.Close())
	}()

	report := types.TrivyReport{
		SchemaVersion: 2,
		ArtifactName:  "ghcr.io/getarcaneapp/example:stable",
		ArtifactType:  "container_image",
		Results: []types.TrivyResults{
			{Target: "debian:12", Class: "os-pkgs", Type: "debian"},
		},
	}

	reportBytes, err := json.Marshal(report)
	require.NoError(t, err)

	_, err = tmpFile.WriteString("{\"action\":\"vulnerability_scan\",\"success\":false}\n")
	require.NoError(t, err)
	_, err = tmpFile.Write(reportBytes)
	require.NoError(t, err)

	decoded, err := DecodeReportFromFile(tmpFile)
	require.NoError(t, err)
	require.NotNil(t, decoded)
	require.Equal(t, report.ArtifactName, decoded.ArtifactName)
	require.Equal(t, report.SchemaVersion, decoded.SchemaVersion)
}

func TestBuildTrivyHostConfig_CarriesIsolation(t *testing.T) {
	withIsolation := BuildHostConfig(HostConfigOptions{
		Runtime: RuntimeOptions{NetworkMode: "nat", Isolation: mobyContainer.IsolationProcess},
	})
	require.Equal(t, mobyContainer.Isolation("process"), withIsolation.Isolation)

	withoutIsolation := BuildHostConfig(HostConfigOptions{
		Runtime: RuntimeOptions{NetworkMode: "bridge"},
	})
	require.Equal(t, mobyContainer.Isolation(""), withoutIsolation.Isolation)
}

func TestBuildTrivyHostConfig_UsesCPUSetAndClearsNanoCPUs(t *testing.T) {
	resources := mobyContainer.Resources{
		NanoCPUs:   int64(2_000_000_000),
		Memory:     int64(1_073_741_824),
		MemorySwap: int64(1_073_741_824),
	}

	hostConfig := BuildHostConfig(HostConfigOptions{
		CacheVolume: "cache-volume",
		Runtime:     RuntimeOptions{NetworkMode: "bridge"},
		Limits: ResourceLimits{
			Resources: resources,
			CPUSet:    "0-1",
			Apply:     true,
		},
	})
	require.Equal(t, mobyContainer.NetworkMode("bridge"), hostConfig.NetworkMode)
	require.Equal(t, int64(0), hostConfig.NanoCPUs)
	require.Equal(t, "0-1", hostConfig.CpusetCpus)
	require.Equal(t, resources.Memory, hostConfig.Memory)
	require.Equal(t, resources.MemorySwap, hostConfig.MemorySwap)
}

func TestResolveTrivyUnixSocketSource(t *testing.T) {
	t.Run("uses resolved host path", func(t *testing.T) {
		source, err := ResolveUnixSocketSource(
			t.Context(),
			"/run/user/1000/podman/podman.sock",
			func(context.Context, string) (string, error) {
				return "/host/podman/podman.sock", nil
			},
			func() bool { return true },
		)

		require.NoError(t, err)
		require.Equal(t, "/host/podman/podman.sock", source)
	})

	t.Run("fails when socket cannot be resolved in docker", func(t *testing.T) {
		_, err := ResolveUnixSocketSource(
			t.Context(),
			"/run/user/1000/podman/podman.sock",
			func(context.Context, string) (string, error) {
				return "", nil
			},
			func() bool { return true },
		)

		require.Error(t, err)
		require.Contains(t, err.Error(), "daemon-visible host path")
	})

	t.Run("falls back to original path outside docker", func(t *testing.T) {
		source, err := ResolveUnixSocketSource(
			t.Context(),
			"/var/run/docker.sock",
			func(context.Context, string) (string, error) {
				return "", errors.New("not running in docker")
			},
			func() bool { return false },
		)

		require.NoError(t, err)
		require.Equal(t, "/var/run/docker.sock", source)
	})
}

func TestIsSynologyDockerHost(t *testing.T) {
	// DS220+ (Kernel 4.x): single-line
	require.True(t, IsSynologyDockerHost("Synology NAS"))
	// DS925+ (Kernel 5.x): OS field contains a newline before "(containerized)"
	require.True(t, IsSynologyDockerHost("Synology NAS\n (containerized)"))
	require.True(t, IsSynologyDockerHost("Synology NAS\r\n (containerized)"))
	require.True(t, IsSynologyDockerHost("synology nas"))
	require.True(t, IsSynologyDockerHost("  Synology NAS  "))
	// DS1019+ (Kernel 4.4): OS field is just "DiskStation"
	require.True(t, IsSynologyDockerHost("DiskStation"))
	require.False(t, IsSynologyDockerHost(""))
	require.False(t, IsSynologyDockerHost("Ubuntu 24.04.1 LTS"))
	require.False(t, IsSynologyDockerHost("Ubuntu 24.04.1 LTS\n (containerized)"))
}

func TestAwaitContainerWaitResponseInternal_ClosedErrorChannelStillReadsStatus(t *testing.T) {
	statusCh := make(chan mobyContainer.WaitResponse, 1)
	errCh := make(chan error)

	close(errCh)
	statusCh <- mobyContainer.WaitResponse{StatusCode: 7}

	status, err := AwaitContainerWaitResponse(t.Context(), statusCh, errCh)
	require.NoError(t, err)
	require.Equal(t, int64(7), status)
}

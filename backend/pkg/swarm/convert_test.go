package swarm

import (
	"os"
	"path/filepath"
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/require"

	mobyMount "github.com/moby/moby/api/types/mount"
	mobySwarm "github.com/moby/moby/api/types/swarm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

func TestConvertServiceMountsResolvesComposeResourceNames(t *testing.T) {
	mounts, err := convertServiceMounts(
		[]composeTypes.ServiceVolumeConfig{
			{Type: "volume", Source: "plain", Target: "/plain"},
			{Type: "volume", Source: "driver", Target: "/driver"},
			{Type: "volume", Source: "named", Target: "/named"},
			{Type: "volume", Source: "external", Target: "/external"},
		},
		namespace{name: "stack"},
		composeTypes.Volumes{
			"plain":    {Name: "stack_plain"},
			"driver":   {Name: "stack_driver", Driver: "local"},
			"named":    {Name: "custom"},
			"external": {Name: "external", External: true},
		},
		map[string]string{types.SwarmStackNamespaceLabel: "stack"},
	)
	require.NoError(t, err)
	require.Len(t, mounts, 4)
	require.Equal(t, mobyMount.TypeVolume, mounts[0].Type)
	require.Equal(t, "stack_plain", mounts[0].Source)
	require.NotNil(t, mounts[0].VolumeOptions)
	require.NotNil(t, mounts[0].VolumeOptions.DriverConfig)
	require.Equal(t, "stack_driver", mounts[1].Source)
	require.Equal(t, "local", mounts[1].VolumeOptions.DriverConfig.Name)
	require.Equal(t, "custom", mounts[2].Source)
	require.Equal(t, "external", mounts[3].Source)
	require.NotNil(t, mounts[3].VolumeOptions)
	require.Nil(t, mounts[3].VolumeOptions.DriverConfig)
}

func TestApplyDeployConfigConvertsCPUFractionToNanoCPUs(t *testing.T) {
	spec := &mobySwarm.ServiceSpec{}
	deploy := &composeTypes.DeployConfig{
		Resources: composeTypes.Resources{
			Limits: &composeTypes.Resource{
				NanoCPUs:    0.5,
				MemoryBytes: 536870912,
			},
			Reservations: &composeTypes.Resource{
				NanoCPUs:    0.25,
				MemoryBytes: 268435456,
			},
		},
	}

	require.NoError(t, applyDeployConfig(spec, deploy, nil, ""))
	require.Equal(t, int64(500_000_000), spec.TaskTemplate.Resources.Limits.NanoCPUs)
	require.Equal(t, int64(536870912), spec.TaskTemplate.Resources.Limits.MemoryBytes)
	require.Equal(t, int64(250_000_000), spec.TaskTemplate.Resources.Reservations.NanoCPUs)
	require.Equal(t, int64(268435456), spec.TaskTemplate.Resources.Reservations.MemoryBytes)
}

func TestPlanConfigsUsesComposeProjectEnvironment(t *testing.T) {
	t.Setenv("ARCANE_SWARM_CONFIG_SOURCE", "process-value")

	project, err := projects.LoadComposeProjectFromContent(t.Context(), types.ComposeContentOptions{
		ProjectName: "stack",
		ComposeContent: `
services:
  app:
    image: alpine
    configs:
      - source: app_config
configs:
  app_config:
    environment: ARCANE_SWARM_CONFIG_SOURCE
`,
		EnvContent: "ARCANE_SWARM_CONFIG_SOURCE=\n",
	})
	require.NoError(t, err)

	plans, err := planManagedFileResources(t.Context(), project.Configs, namespace{name: "stack"}, project.WorkingDir, project.Environment, "config", false)
	require.NoError(t, err)
	require.Empty(t, plans["app_config"].Data)
	require.Equal(t, managedResourceName("stack_app_config", kit.SHA256Hex[[]byte](nil)), plans["app_config"].Meta.Name)
}

func TestBuildServiceSpecConformance(t *testing.T) {
	type testCase struct {
		configure func(*composeTypes.ServiceConfig)
		check     func(*testing.T, mobySwarm.ServiceSpec, error)
		name      string
	}

	tests := []testCase{
		{
			name: "extra hosts use swarm notation",
			configure: func(service *composeTypes.ServiceConfig) {
				service.ExtraHosts = composeTypes.HostsList{"api.local": {"127.0.0.1"}}
			},
			check: func(t *testing.T, spec mobySwarm.ServiceSpec, err error) {
				require.NoError(t, err)
				require.Equal(t, []string{"127.0.0.1 api.local"}, spec.TaskTemplate.ContainerSpec.Hosts)
			},
		},
		{
			name: "network has service alias",
			configure: func(service *composeTypes.ServiceConfig) {
				service.Networks = map[string]*composeTypes.ServiceNetworkConfig{"default": nil}
			},
			check: func(t *testing.T, spec mobySwarm.ServiceSpec, err error) {
				require.NoError(t, err)
				require.Equal(t, []string{"web"}, spec.TaskTemplate.Networks[0].Aliases)
			},
		},
		{
			name: "update parallelism defaults to one",
			configure: func(service *composeTypes.ServiceConfig) {
				service.Deploy = &composeTypes.DeployConfig{UpdateConfig: &composeTypes.UpdateConfig{}}
			},
			check: func(t *testing.T, spec mobySwarm.ServiceSpec, err error) {
				require.NoError(t, err)
				require.Equal(t, uint64(1), spec.UpdateConfig.Parallelism)
			},
		},
		{
			name: "legacy restart policy is converted",
			configure: func(service *composeTypes.ServiceConfig) {
				service.Restart = "on-failure:3"
			},
			check: func(t *testing.T, spec mobySwarm.ServiceSpec, err error) {
				require.NoError(t, err)
				require.Equal(t, mobySwarm.RestartPolicyConditionOnFailure, spec.TaskTemplate.RestartPolicy.Condition)
				require.Equal(t, uint64(3), *spec.TaskTemplate.RestartPolicy.MaxAttempts)
			},
		},
		{
			name: "disabled healthcheck uses none",
			configure: func(service *composeTypes.ServiceConfig) {
				service.HealthCheck = &composeTypes.HealthCheckConfig{Disable: true}
			},
			check: func(t *testing.T, spec mobySwarm.ServiceSpec, err error) {
				require.NoError(t, err)
				require.Equal(t, []string{"NONE"}, spec.TaskTemplate.ContainerSpec.Healthcheck.Test)
			},
		},
		{
			name: "disabled healthcheck rejects other fields",
			configure: func(service *composeTypes.ServiceConfig) {
				retries := uint64(1)
				service.HealthCheck = &composeTypes.HealthCheckConfig{Disable: true, Retries: &retries}
			},
			check: func(t *testing.T, _ mobySwarm.ServiceSpec, err error) {
				require.ErrorContains(t, err, "cannot be combined")
			},
		},
		{
			name: "global mode rejects replicas",
			configure: func(service *composeTypes.ServiceConfig) {
				replicas := 2
				service.Deploy = &composeTypes.DeployConfig{Mode: "global", Replicas: &replicas}
			},
			check: func(t *testing.T, _ mobySwarm.ServiceSpec, err error) {
				require.ErrorContains(t, err, "replicas can only be used")
			},
		},
		{
			name: "invalid published port fails",
			configure: func(service *composeTypes.ServiceConfig) {
				service.Ports = []composeTypes.ServicePortConfig{{Target: 80, Published: "invalid"}}
			},
			check: func(t *testing.T, _ mobySwarm.ServiceSpec, err error) {
				require.ErrorContains(t, err, "invalid published port")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := composeTypes.ServiceConfig{Name: "web", Image: "nginx:alpine"}
			test.configure(&service)
			spec, err := buildServiceSpec(
				service,
				namespace{name: "stack"},
				map[string]string{types.SwarmStackNamespaceLabel: "stack"},
				map[string]string{"default": "stack_default"},
				nil,
				nil,
				nil,
			)
			test.check(t, spec, err)
		})
	}
}

func TestStackConversionEndToEnd(t *testing.T) {
	workingDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(workingDir, "db_pw.txt"), []byte("secret"), 0o600))

	project, err := projects.LoadComposeProjectFromContent(t.Context(), types.ComposeContentOptions{
		ProjectName: "stack",
		ComposeContent: `
services:
  web:
    image: nginx:alpine
    extra_hosts:
      api.local: 127.0.0.1
    volumes:
      - data:/var/lib/app
    networks:
      default:
        aliases:
          - frontend
    configs:
      - source: app_config
    secrets:
      - source: db_pw
    deploy:
      update_config: {}
volumes:
  data: {}
networks:
  default:
    ipam:
      options:
        source: fixture
configs:
  app_config:
    content: enabled=true
secrets:
  db_pw:
    file: db_pw.txt
`,
		WorkingDir: workingDir,
	})
	require.NoError(t, err)

	ns := namespace{name: "stack"}
	networkNames := planResourceNames(project.Networks, ns, func(c composeTypes.NetworkConfig) string { return c.Name })
	volumeNames := planResourceNames(project.Volumes, ns, func(c composeTypes.VolumeConfig) string { return c.Name })
	configPlans, err := planManagedFileResources(t.Context(), project.Configs, ns, project.WorkingDir, project.Environment, "config", false)
	require.NoError(t, err)
	secretPlans, err := planManagedFileResources(t.Context(), project.Secrets, ns, project.WorkingDir, project.Environment, "secret", false)
	require.NoError(t, err)
	configMeta := make(map[string]resourceMeta, len(configPlans))
	for key, plan := range configPlans {
		configMeta[key] = resourceMeta{ID: "config-id", Name: plan.Meta.Name}
	}
	secretMeta := make(map[string]resourceMeta, len(secretPlans))
	for key, plan := range secretPlans {
		secretMeta[key] = resourceMeta{ID: "secret-id", Name: plan.Meta.Name}
	}
	stackLabels := map[string]string{types.SwarmStackNamespaceLabel: "stack"}

	build := func() mobySwarm.ServiceSpec {
		spec, buildErr := buildServiceSpec(
			project.Services["web"],
			ns,
			stackLabels,
			networkNames,
			configMeta,
			secretMeta,
			project.Volumes,
		)
		require.NoError(t, buildErr)
		return spec
	}
	spec := build()

	checks := []struct {
		check  func(*testing.T)
		aspect string
	}{
		{aspect: "names", check: func(t *testing.T) {
			require.Equal(t, "stack_web", spec.Name)
			require.Equal(t, "stack_default", networkNames["default"])
			require.Equal(t, "stack_data", volumeNames["data"])
		}},
		{aspect: "extra hosts", check: func(t *testing.T) {
			require.Equal(t, []string{"127.0.0.1 api.local"}, spec.TaskTemplate.ContainerSpec.Hosts)
		}},
		{aspect: "network alias", check: func(t *testing.T) {
			require.Contains(t, spec.TaskTemplate.Networks[0].Aliases, "web")
		}},
		{aspect: "volume options", check: func(t *testing.T) {
			volumeMount := spec.TaskTemplate.ContainerSpec.Mounts[0]
			require.Equal(t, "stack_data", volumeMount.Source)
			require.Equal(t, "stack", volumeMount.VolumeOptions.Labels[types.SwarmStackNamespaceLabel])
			require.NotNil(t, volumeMount.VolumeOptions.DriverConfig)
		}},
		{aspect: "file targets", check: func(t *testing.T) {
			require.Equal(t, "app_config", spec.TaskTemplate.ContainerSpec.Configs[0].File.Name)
			require.Equal(t, "/run/secrets/db_pw", spec.TaskTemplate.ContainerSpec.Secrets[0].File.Name)
		}},
		{aspect: "update defaults", check: func(t *testing.T) {
			require.Equal(t, uint64(1), spec.UpdateConfig.Parallelism)
		}},
		{aspect: "ipam options", check: func(t *testing.T) {
			require.Equal(t, "fixture", convertIPAM(project.Networks["default"].Ipam).Options["source"])
		}},
		{aspect: "determinism", check: func(t *testing.T) {
			require.Equal(t, spec, build())
		}},
	}

	for _, check := range checks {
		t.Run(check.aspect, check.check)
	}
}

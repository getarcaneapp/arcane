package projects

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/docker/cli/cli/command"
	clitypes "github.com/docker/cli/cli/config/types"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/cmd/display"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"

	"getarcane.dev/types/v3"
)

type (
	Client struct {
		svc       api.Compose
		dockerCli command.Cli
		logWriter io.WriteCloser
	}

	ClientConfig struct {
		AuthConfigs    map[string]mobyRegistry.AuthConfig
		LogStream      *types.LogStreamOptions
		DockerHost     string
		MaxConcurrency int
		Timeout        time.Duration
		AcceptPrompts  bool
	}

	plainComposeClientEntry struct {
		client *Client
		host   string
	}

	inspectCompatibleDockerCli struct {
		command.Cli

		apiClient mobyClient.APIClient
	}

	// podmanComposeAPIClient lets Compose manage containers podman-compose created as if it had created them itself.
	podmanComposeAPIClient struct {
		mobyClient.APIClient
	}

	// writerConsumer is locked because compose streams several containers into one consumer.
	writerConsumer struct {
		out            io.Writer
		mu             sync.Mutex
		writeErrLogged bool
	}
)

const (
	stderrLogLinePrefix          = "[STDERR] "
	podmanComposeConfigHashLabel = "io.podman.compose.config-hash"
	podmanComposeProjectLabel    = "io.podman.compose.project"
	podmanComposeServiceLabel    = "io.podman.compose.service"
)

var (
	plainComposeClientCache atomic.Pointer[plainComposeClientEntry]
	composeTemporaryPrefix  = regexp.MustCompile(`^([0-9a-f]{12}_)?$`)
)

func NewClient(ctx context.Context, config ClientConfig) (*Client, error) {
	cli, err := command.NewDockerCli()
	if err != nil {
		return nil, err
	}
	if initializeErr := cli.Initialize(&flags.ClientOptions{
		Hosts: kit.Ternary(config.DockerHost != "", []string{config.DockerHost}, nil),
	}); initializeErr != nil {
		return nil, initializeErr
	}
	if composeAuthConfigs := buildComposeAuthConfigs(config.AuthConfigs); len(composeAuthConfigs) > 0 {
		configFile := cli.ConfigFile()
		if configFile.AuthConfigs == nil {
			configFile.AuthConfigs = map[string]clitypes.AuthConfig{}
		}
		maps.Copy(configFile.AuthConfigs, composeAuthConfigs)
	}

	composeCLI := wrapDockerCLIWithInspectCompatibility(cli)
	if config.LogStream != nil {
		composeCLI = wrapDockerCLIWithLogsDemux(composeCLI, *config.LogStream)
	}

	var logWriter io.WriteCloser
	if progressWriter, ok := ctx.Value(docker.ProgressWriterKey{}).(io.Writer); ok && progressWriter != nil {
		logWriter = docker.NewLogLineWriter(progressWriter)
	}

	prompt := kit.Ternary(config.AcceptPrompts, compose.AlwaysOkPrompt(), declinePrompt(ctx, logWriter))
	serviceOptions := []compose.Option{compose.WithPrompt(prompt)}
	if logWriter != nil {
		serviceOptions = append(serviceOptions,
			compose.WithEventProcessor(display.Plain(logWriter)),
			compose.WithOutputStream(logWriter),
			compose.WithErrorStream(logWriter),
		)
	}
	if config.MaxConcurrency > 0 {
		serviceOptions = append(serviceOptions, compose.WithMaxConcurrency(config.MaxConcurrency))
	}

	svc, err := compose.NewComposeService(composeCLI, serviceOptions...)
	if err != nil {
		if logWriter != nil {
			_ = logWriter.Close()
		}
		return nil, err
	}

	return &Client{svc: svc, dockerCli: composeCLI, logWriter: logWriter}, nil
}

func declinePrompt(ctx context.Context, logWriter io.Writer) compose.Prompt {
	return func(message string, defaultValue bool) (bool, error) {
		slog.WarnContext(ctx, "compose prompt declined by default", "message", message)
		if logWriter != nil {
			_, _ = io.WriteString(logWriter, "WARNING: "+message+" Declined; enable volume recreation on deploy to apply this change.\n")
		}
		return defaultValue, nil
	}
}

func plainComposeClient(dockerHost string) (*Client, error) {
	current := plainComposeClientCache.Load()
	if current != nil && current.host == dockerHost {
		return current.client, nil
	}

	// Built on context.Background so request values and deadlines do not leak into the cached client.
	c, err := NewClient(context.Background(), ClientConfig{DockerHost: dockerHost}) //nolint:contextcheck,forbidigo // Cached Compose client must not retain request values or cancellation.
	if err != nil {
		return nil, err
	}
	if !plainComposeClientCache.CompareAndSwap(current, &plainComposeClientEntry{host: dockerHost, client: c}) {
		_ = c.Close()
		return plainComposeClient(dockerHost)
	}
	if current != nil {
		_ = current.client.Close()
	}
	return c, nil
}

func buildComposeAuthConfigs(authConfigs map[string]mobyRegistry.AuthConfig) map[string]clitypes.AuthConfig {
	if len(authConfigs) == 0 {
		return nil
	}

	composeAuthConfigs := make(map[string]clitypes.AuthConfig, len(authConfigs))
	for host, authConfig := range authConfigs {
		key := strings.TrimSpace(host)
		if key == "" {
			continue
		}
		// Docker CLI auth lookup still uses the legacy index URL for Docker Hub.
		if key == "docker.io" {
			key = "https://index.docker.io/v1/"
		}
		composeAuthConfigs[key] = clitypes.AuthConfig{
			Username:      authConfig.Username,
			Password:      authConfig.Password,
			Auth:          authConfig.Auth,
			ServerAddress: authConfig.ServerAddress,
			IdentityToken: authConfig.IdentityToken,
			RegistryToken: authConfig.RegistryToken,
		}
	}
	return kit.Ternary(len(composeAuthConfigs) == 0, nil, composeAuthConfigs)
}

func (c *inspectCompatibleDockerCli) Client() mobyClient.APIClient {
	return c.apiClient
}

func wrapDockerCLIWithInspectCompatibility(cli command.Cli) command.Cli {
	if cli == nil {
		return nil
	}

	return &inspectCompatibleDockerCli{
		Cli:       cli,
		apiClient: &podmanComposeAPIClient{APIClient: compat.WrapDockerAPIClientForInspectCompatibility(cli.Client())},
	}
}

// ContainerList matches Compose's config-hash and one-off filters here because podman-compose sets neither label.
func (c *podmanComposeAPIClient) ContainerList(ctx context.Context, options mobyClient.ContainerListOptions) (mobyClient.ContainerListResult, error) {
	if !options.Filters["label"][api.ConfigHashLabel] {
		return c.APIClient.ContainerList(ctx, options)
	}
	notOneOff := api.OneoffLabel + "=False"
	filters := options.Filters.Clone()
	delete(filters["label"], api.ConfigHashLabel)
	delete(filters["label"], notOneOff)
	result, err := c.APIClient.ContainerList(ctx, mobyClient.ContainerListOptions{
		Size:    options.Size,
		All:     options.All,
		Limit:   options.Limit,
		Filters: filters,
	})
	if err != nil {
		return result, err
	}
	return mobyClient.ContainerListResult{
		Items: slices.DeleteFunc(result.Items, func(ctr mobyContainer.Summary) bool {
			switch _, hashed := ctr.Labels[api.ConfigHashLabel]; {
			case ctr.Labels[podmanComposeProjectLabel] != "" && podmanComposeOneOff(ctr):
				ctr.Labels[api.OneoffLabel] = "True"
			case ctr.Labels[podmanComposeConfigHashLabel] != "":
				ctr.Labels[api.OneoffLabel] = "False"
			case !hashed:
				return true
			}
			return options.Filters["label"][notOneOff] && ctr.Labels[api.OneoffLabel] != "False"
		}),
	}, nil
}

// podmanComposeOneOff recognizes podman-compose's run containers, and the ones ContainerRemove set aside, by their names.
func podmanComposeOneOff(ctr mobyContainer.Summary) bool {
	name := docker.ContainerNameFromNames(ctr.Names)
	run := strings.TrimRight(name, "0123456789")
	return name == replacedName(ctr.ID) || (run != name && slices.ContainsFunc([]string{"_", api.Separator}, func(separator string) bool {
		return run == strings.Join([]string{ctr.Labels[api.ProjectLabel], ctr.Labels[api.ServiceLabel], "tmp"}, separator)
	}))
}

func replacedName(containerID string) string {
	return containerID[:12] + "_replaced"
}

func replicaName(labels map[string]string, separator string) string {
	return strings.Join([]string{labels[api.ProjectLabel], labels[api.ServiceLabel], labels[api.ContainerNumberLabel]}, separator)
}

// podmanComposeSeparator returns what podman-compose joins the container names of a project with, or "" when it does not
// manage the project. Its networks outlive the containers Arcane takes down.
func (c *podmanComposeAPIClient) podmanComposeSeparator(ctx context.Context, project string) (string, error) {
	filters := make(mobyClient.Filters).Add("label", podmanComposeProjectLabel+"="+project)
	containers, err := c.APIClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return "", err
	}
	networks, err := c.NetworkList(ctx, mobyClient.NetworkListOptions{Filters: filters})
	if err != nil {
		return "", err
	}
	if len(containers.Items)+len(networks.Items) == 0 {
		return "", nil
	}
	// podman-compose can be set to name everything like Compose does.
	dashed := slices.ContainsFunc(containers.Items, func(ctr mobyContainer.Summary) bool {
		return docker.ContainerNameFromNames(ctr.Names) == replicaName(ctr.Labels, api.Separator)
	}) || slices.ContainsFunc(networks.Items, func(network mobyNetwork.Summary) bool {
		return network.Name == project+api.Separator+"default"
	})
	return kit.Ternary(dashed, api.Separator, "_"), nil
}

// ContainerCreate keeps the names and labels of a podman-compose project, the only way podman-compose finds its containers.
// Its config hash is left out, so its next up replaces the container with one of its own.
func (c *podmanComposeAPIClient) ContainerCreate(ctx context.Context, options mobyClient.ContainerCreateOptions) (mobyClient.ContainerCreateResult, error) {
	labels := kit.FromPtr(options.Config).Labels
	if labels[api.ContainerNumberLabel] == "" {
		return c.APIClient.ContainerCreate(ctx, options)
	}
	separator, err := c.podmanComposeSeparator(ctx, labels[api.ProjectLabel])
	if err != nil {
		return mobyClient.ContainerCreateResult{}, err
	}
	if separator == "" {
		return c.APIClient.ContainerCreate(ctx, options)
	}
	labels[podmanComposeProjectLabel] = labels[api.ProjectLabel]
	labels[podmanComposeServiceLabel] = labels[api.ServiceLabel]
	if prefix, unnamed := strings.CutSuffix(options.Name, replicaName(labels, api.Separator)); unnamed && composeTemporaryPrefix.MatchString(prefix) {
		options.Name = prefix + replicaName(labels, separator)
	}
	return c.APIClient.ContainerCreate(ctx, options)
}

// ContainerRename gives a replacement the final name that matches the temporary one ContainerCreate chose.
func (c *podmanComposeAPIClient) ContainerRename(ctx context.Context, containerID string, options mobyClient.ContainerRenameOptions) (mobyClient.ContainerRenameResult, error) {
	inspected, err := c.ContainerInspect(ctx, containerID, mobyClient.ContainerInspectOptions{})
	if err != nil {
		return mobyClient.ContainerRenameResult{}, err
	}
	labels := kit.FromPtr(inspected.Container.Config).Labels
	if name := replicaName(labels, "_"); options.NewName == replicaName(labels, api.Separator) && strings.HasSuffix(inspected.Container.Name, name) {
		return c.APIClient.ContainerRename(ctx, containerID, mobyClient.ContainerRenameOptions{NewName: name})
	}
	return c.APIClient.ContainerRename(ctx, containerID, options)
}

// ContainerRemove sets a container of a podman-compose project aside under another name until the ones that require it
// are removed. Podman refuses to remove it before them, while Compose replaces dependencies first.
func (c *podmanComposeAPIClient) ContainerRemove(ctx context.Context, containerID string, options mobyClient.ContainerRemoveOptions) (mobyClient.ContainerRemoveResult, error) {
	inspected, err := c.ContainerInspect(ctx, containerID, mobyClient.ContainerInspectOptions{})
	labels := kit.FromPtr(inspected.Container.Config).Labels
	if err != nil || labels[podmanComposeProjectLabel] == "" {
		return c.APIClient.ContainerRemove(ctx, containerID, options)
	}
	if name := replacedName(inspected.Container.ID); strings.TrimPrefix(inspected.Container.Name, "/") != name {
		if _, renameErr := c.ContainerRename(ctx, containerID, mobyClient.ContainerRenameOptions{NewName: name}); renameErr != nil {
			return mobyClient.ContainerRemoveResult{}, renameErr
		}
	}
	containers, err := c.APIClient.ContainerList(ctx, mobyClient.ContainerListOptions{
		All:     true,
		Filters: make(mobyClient.Filters).Add("label", podmanComposeProjectLabel+"="+labels[podmanComposeProjectLabel]),
	})
	if err != nil {
		return mobyClient.ContainerRemoveResult{}, err
	}
	replaced := slices.DeleteFunc(containers.Items, func(ctr mobyContainer.Summary) bool {
		return docker.ContainerNameFromNames(ctr.Names) != replacedName(ctr.ID)
	})
	// Each pass can free the containers that the ones it removed required.
	for range replaced {
		for _, ctr := range replaced {
			if _, removeErr := c.APIClient.ContainerRemove(ctx, ctr.ID, options); removeErr != nil && !strings.Contains(removeErr.Error(), "has dependent containers") {
				return mobyClient.ContainerRemoveResult{}, removeErr
			}
		}
	}
	return mobyClient.ContainerRemoveResult{}, nil
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	if c.logWriter != nil {
		_ = c.logWriter.Close()
	}
	if c.dockerCli == nil {
		return nil
	}
	if apiClient := c.dockerCli.Client(); apiClient != nil {
		_ = apiClient.Close()
	}
	return nil
}

func (w *writerConsumer) Register(container string) {}

func (w *writerConsumer) Start(container string) {}

func (w *writerConsumer) Stop(container string) {}

func (w *writerConsumer) Status(container, msg string) {}

func (w *writerConsumer) Log(container, msg string) {
	w.write(container, msg)
}

func (w *writerConsumer) Err(container, msg string) {
	if msg == "" || strings.HasPrefix(msg, stderrLogLinePrefix) {
		w.write(container, msg)
		return
	}
	w.write(container, stderrLogLinePrefix+msg)
}

func (w *writerConsumer) write(container, msg string) {
	if w.out == nil {
		return
	}
	output := kit.Ternary(container != "", container+" | "+msg, msg)
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := io.WriteString(w.out, output); err != nil && !w.writeErrLogged {
		w.writeErrLogged = true
		slog.DebugContext(context.Background(), "project log output write failed; subsequent output may be truncated", "error", err) //nolint:forbidigo // Compose output writer has no request context.
	}
}

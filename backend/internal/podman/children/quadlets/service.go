package quadlets

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/types/v3"
)

type (
	Runtime struct {
		Client        *podman.Client
		Systemd       podman.Systemd
		Version       string
		AppsSupported bool
		Rootless      bool
		Local         bool
	}

	Service struct {
		runtime func(context.Context) (Runtime, error)
	}
)

var (
	installableTypes = []types.QuadletType{
		types.QuadletTypeContainer,
		types.QuadletTypePod,
		types.QuadletTypeKube,
		types.QuadletTypeNetwork,
		types.QuadletTypeVolume,
		types.QuadletTypeImage,
		types.QuadletTypeBuild,
		types.QuadletTypeArtifact,
	}

	quadletPagination = pagination.Config[types.QuadletDetail]{
		SearchAccessors: []pagination.SearchAccessor[types.QuadletDetail]{
			func(quadlet types.QuadletDetail) (string, error) {
				return quadlet.Name, nil
			},
			func(quadlet types.QuadletDetail) (string, error) {
				return quadlet.UnitName, nil
			},
			func(quadlet types.QuadletDetail) (string, error) {
				return string(quadlet.Type), nil
			},
			func(quadlet types.QuadletDetail) (string, error) {
				return quadlet.Status, nil
			},
			func(quadlet types.QuadletDetail) (string, error) {
				return quadlet.App, nil
			},
		},
		SortBindings: []pagination.SortBinding[types.QuadletDetail]{
			{Key: "name", Fn: func(a, b types.QuadletDetail) int {
				return strings.Compare(a.Name, b.Name)
			}},
			{Key: "type", Fn: func(a, b types.QuadletDetail) int {
				return strings.Compare(string(a.Type), string(b.Type))
			}},
			{Key: "status", Fn: func(a, b types.QuadletDetail) int {
				return strings.Compare(a.Status, b.Status)
			}},
			{Key: "unitName", Fn: func(a, b types.QuadletDetail) int {
				return strings.Compare(a.UnitName, b.UnitName)
			}},
			{Key: "app", Fn: func(a, b types.QuadletDetail) int {
				return strings.Compare(a.App, b.App)
			}},
		},
	}
)

func NewService(runtime func(context.Context) (Runtime, error)) *Service {
	return &Service{runtime: runtime}
}

func (s *Service) List(ctx context.Context, filters map[string][]string) ([]types.QuadletDetail, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return nil, err
	}

	entries, err := rt.Client.QuadletList(ctx, map[string][]string{"name": filters["name"]})
	if err != nil {
		return nil, err
	}

	out := make([]types.QuadletDetail, 0, len(entries))
	for _, entry := range entries {
		detail := describe(entry)
		if len(filters["status"]) > 0 && !slices.ContainsFunc(filters["status"], func(status string) bool {
			return strings.EqualFold(status, detail.Status)
		}) {
			continue
		}
		out = append(out, detail)
	}
	return out, nil
}

func (s *Service) ListPaginated(ctx context.Context, filters map[string][]string, params pagination.QueryParams) ([]types.QuadletDetail, pagination.Response, error) {
	items, err := s.List(ctx, filters)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	result := quadletPagination.SearchOrderAndPaginate(items, params)
	return result.Items, pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params), nil
}

func (s *Service) Get(ctx context.Context, name string) (types.QuadletDetail, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.QuadletDetail{}, err
	}

	entry, err := find(ctx, rt.Client, name)
	if err != nil {
		return types.QuadletDetail{}, err
	}

	detail := describe(entry)
	containers, err := rt.Client.ContainerList(ctx, []string{types.PodmanSystemdUnitLabel + "=" + detail.UnitName}, nil)
	if err != nil {
		return types.QuadletDetail{}, err
	}
	if detail.Type == types.QuadletTypePod && len(containers) > 0 && containers[0].PodName != "" {
		containers, err = rt.Client.ContainerList(ctx, nil, []string{containers[0].PodName})
		if err != nil {
			return types.QuadletDetail{}, err
		}
	}
	unitStatus, unitErr := rt.Systemd.UnitStatus(ctx, detail.UnitName)
	if unitErr != nil {
		slog.DebugContext(ctx, "Quadlet unit status unavailable", "quadlet", name, "unit", detail.UnitName, "error", unitErr)
	}

	return types.QuadletDetail{
		Name:             detail.Name,
		UnitName:         detail.UnitName,
		Path:             detail.Path,
		Status:           detail.Status,
		App:              detail.App,
		Type:             detail.Type,
		Template:         detail.Template,
		UnitStatus:       kit.Ternary(unitErr == nil, &unitStatus, nil),
		JournalAvailable: journalArgs(ctx, rt, entry) != nil,
		Containers:       containers,
	}, nil
}

func (s *Service) File(ctx context.Context, name string) (types.QuadletFile, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.QuadletFile{}, err
	}

	content, err := rt.Client.QuadletFile(ctx, name)
	if err != nil {
		return types.QuadletFile{}, err
	}
	return types.QuadletFile{Name: name, Content: content}, nil
}

func quadletFileName(raw string) (string, error) {
	name, err := kit.ValidateFileName(raw)
	ext := path.Ext(name)
	if err != nil || name == ext || !slices.Contains(installableTypes, types.QuadletType(strings.TrimPrefix(ext, "."))) {
		return "", common.Classify(common.ErrBadRequest, fmt.Errorf("unsupported quadlet file %q", raw))
	}
	return name, nil
}

func (s *Service) Install(ctx context.Context, req types.QuadletInstallRequest) (types.QuadletInstallReport, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.QuadletInstallReport{}, err
	}

	name, nameErr := quadletFileName(req.Name)
	if nameErr != nil {
		return types.QuadletInstallReport{}, nameErr
	}
	if req.App != "" && !rt.AppsSupported {
		return types.QuadletInstallReport{}, common.Classify(common.ErrBadRequest, errors.New("quadlet applications require Podman 6.1 or later"))
	}

	return rt.Client.QuadletInstall(ctx, podman.QuadletInstallOptions{
		File: types.QuadletFile{
			Name:    name,
			Content: req.Content,
		},
		ExtraFiles:    req.ExtraFiles,
		Application:   req.App,
		AppsSupported: rt.AppsSupported,
	})
}

func (s *Service) Update(ctx context.Context, name string, req types.QuadletUpdateRequest) (types.QuadletInstallReport, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.QuadletInstallReport{}, err
	}

	entry, err := find(ctx, rt.Client, name)
	if err != nil {
		return types.QuadletInstallReport{}, err
	}

	// Podman replaces only <install dir>[/<app> on 6.1+]/<name>; anywhere else it would write a second copy.
	dir := path.Dir(entry.Path)
	if rt.AppsSupported && entry.App != "" && path.Base(dir) == entry.App {
		dir = path.Dir(dir)
	}
	inInstallDir := dir == "/etc/containers/systemd"
	reload := "systemctl daemon-reload"
	if rt.Rootless {
		// The API does not expose the user's config dir; its quadlet root is the first containers/systemd in the path.
		configDir, _, found := strings.Cut(dir+"/", "/containers/systemd/")
		inInstallDir = found && configDir+"/containers/systemd" == dir && !strings.HasPrefix(dir, "/run/")
		reload = "systemctl --user daemon-reload as the user that owns it"
	}
	if !inInstallDir {
		return types.QuadletInstallReport{}, common.Classify(common.ErrConflict, fmt.Errorf(
			"quadlet %s is stored at %s, outside the Podman quadlet install directory, and Podman can only save edits there; edit the file on the host and run %s instead",
			name, entry.Path, reload,
		))
	}

	return rt.Client.QuadletInstall(ctx, podman.QuadletInstallOptions{
		File: types.QuadletFile{
			Name:    entry.Name,
			Content: req.Content,
		},
		ExtraFiles:    req.ExtraFiles,
		Replace:       true,
		Application:   entry.App,
		AppsSupported: rt.AppsSupported,
	})
}

func (s *Service) Delete(ctx context.Context, name string) (types.QuadletRemoveReport, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.QuadletRemoveReport{}, err
	}
	report, err := rt.Client.QuadletRemove(ctx, name, podman.QuadletRemoveOptions{Force: true})
	if err != nil {
		return types.QuadletRemoveReport{}, err
	}
	if len(report.Errors) > 0 {
		failures := make([]string, 0, len(report.Errors))
		for _, quadlet := range slices.Sorted(maps.Keys(report.Errors)) {
			failures = append(failures, quadlet+": "+report.Errors[quadlet])
		}
		return report, common.Classify(common.ErrConflict, fmt.Errorf("remove quadlet %s: %s", name, strings.Join(failures, "; ")))
	}
	return report, nil
}

func (s *Service) Lifecycle(ctx context.Context, name string, action func(podman.Systemd, context.Context, string) error) (types.PodmanUnitStatus, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.PodmanUnitStatus{}, err
	}

	entry, err := find(ctx, rt.Client, name)
	if err != nil {
		return types.PodmanUnitStatus{}, err
	}

	detail := describe(entry)
	if detail.Template {
		return types.PodmanUnitStatus{}, common.Classify(common.ErrConflict, fmt.Errorf("quadlet %s is a template and has no lifecycle actions", name))
	}
	actionErr := action(rt.Systemd, ctx, detail.UnitName)
	if errors.Is(actionErr, common.ErrNotFound) {
		// Files written outside Arcane have no unit until systemd reruns the quadlet generator.
		if reloadErr := rt.Systemd.Reload(ctx); reloadErr != nil {
			return types.PodmanUnitStatus{}, reloadErr
		}
		actionErr = action(rt.Systemd, ctx, detail.UnitName)
	}
	if errors.Is(actionErr, common.ErrNotFound) {
		return types.PodmanUnitStatus{}, common.Classify(common.ErrConflict, fmt.Errorf(
			"quadlet %s has no systemd unit %s even after a systemd daemon-reload; the quadlet generator could not parse the file",
			name, detail.UnitName,
		))
	}
	if actionErr != nil {
		return types.PodmanUnitStatus{}, actionErr
	}
	return rt.Systemd.UnitStatus(ctx, detail.UnitName)
}

func find(ctx context.Context, client *podman.Client, name string) (types.Quadlet, error) {
	entries, err := client.QuadletList(ctx, map[string][]string{"name": {name}})
	if err != nil {
		return types.Quadlet{}, err
	}

	index := slices.IndexFunc(entries, func(entry types.Quadlet) bool {
		return entry.Name == name
	})
	if index < 0 {
		return types.Quadlet{}, common.Classify(common.ErrNotFound, fmt.Errorf("quadlet %s not found", name))
	}
	return entries[index], nil
}

func describe(entry types.Quadlet) types.QuadletDetail {
	ext := path.Ext(entry.Name)
	stem := strings.TrimSuffix(entry.Name, ext)
	quadletType := types.QuadletType(strings.TrimPrefix(ext, "."))

	return types.QuadletDetail{
		Name: entry.Name,
		UnitName: cmp.Or(entry.UnitName, func() string {
			switch quadletType {
			case types.QuadletTypeContainer, types.QuadletTypeKube:
				return stem + ".service"
			case types.QuadletTypePod:
				return stem + "-pod.service"
			default:
				return stem + "-" + string(quadletType) + ".service"
			}
		}()),
		Path:     entry.Path,
		Status:   entry.Status,
		App:      entry.App,
		Type:     quadletType,
		Template: strings.HasSuffix(stem, "@") || strings.EqualFold(strings.TrimSpace(entry.Status), "loaded template"),
	}
}

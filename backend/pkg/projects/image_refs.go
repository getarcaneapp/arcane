package projects

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/platforms"
	"github.com/distribution/reference"
	composeapi "github.com/docker/compose/v5/pkg/api"

	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
)

func ImageRefsFromComposeServices(services composeTypes.Services) []string {
	serviceNames := slices.Sorted(maps.Keys(services))
	return uniqueImageRefs(len(serviceNames), func(yield func(string)) {
		for _, name := range serviceNames {
			yield(services[name].Image)
		}
	})
}

func BuildImageRefsFromComposeProject(project *composeTypes.Project) []string {
	if project == nil {
		return nil
	}

	serviceNames := slices.Sorted(maps.Keys(project.Services))
	jobs := project.AllJobs()

	return uniqueImageRefs(len(serviceNames)+len(jobs), func(yield func(string)) {
		for _, name := range serviceNames {
			svc := project.Services[name]
			if svc.Build == nil {
				continue
			}
			svc.Name = cmp.Or(svc.Name, name)
			yield(composeapi.GetImageNameOrDefault(svc, project.Name))
		}
		for _, name := range slices.Sorted(maps.Keys(jobs)) {
			if jobs[name].Build == nil {
				continue
			}
			yield(composeapi.GetImageNameOrDefault(composeTypes.ServiceConfig{
				Name:          name,
				ContainerSpec: jobs[name].ContainerSpec,
				WorkloadSpec:  jobs[name].WorkloadSpec,
			}, project.Name))
		}
	})
}

func ImageRefsFrom[T any](services []T, imageRef func(T) string) []string {
	return uniqueImageRefs(len(services), func(yield func(string)) {
		for _, svc := range services {
			yield(imageRef(svc))
		}
	})
}

func uniqueImageRefs(size int, collect func(yield func(string))) []string {
	refs := make([]string, 0, size)
	collect(func(image string) { refs = append(refs, image) })
	return kit.Unique(kit.TrimNonEmpty(refs))
}

func canonicalImageRef(imageRef string) string {
	trimmed := strings.TrimSpace(imageRef)
	if trimmed == "" {
		return ""
	}
	named, err := reference.ParseNormalizedNamed(trimmed)
	if err != nil {
		return trimmed
	}
	return reference.TagNameOnly(named).String()
}

// ImageIconSet guesses a catalog icon from the image repository name, such as ghcr.io/org/nginx:1 -> nginx.
func ImageIconSet(imageRef string) IconSet {
	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(imageRef))
	// Untagged containers report their image ID, which parses as a repository named "sha256".
	if err != nil || strings.HasPrefix(imageRef, "sha256:") {
		return IconSet{}
	}
	return IconSet{Icon: path.Base(reference.Path(named))}
}

func PullableImageRefs(project *composeTypes.Project) []string {
	return pullableImageRefs(project, false, func(string, string) bool { return true })
}

// RedeployPullImageRefs returns the image references a redeploy refreshes before
// deploying. Compose always pulls the latest tag under the missing policy, so
// those are refreshed whenever a service resolves to missing. Without a request
// policy, services that declare no pull_policy refresh every tag.
func RedeployPullImageRefs(project *composeTypes.Project, requestPullPolicy, defaultPullPolicy string) []string {
	requestPullPolicy = NormalizeDeployPullPolicy(requestPullPolicy)
	defaultPullPolicy = cmp.Or(NormalizeDeployPullPolicy(defaultPullPolicy), composeTypes.PullPolicyMissing)
	resolve := func(pullPolicy string) string {
		return cmp.Or(NormalizePullPolicy(pullPolicy), requestPullPolicy, defaultPullPolicy)
	}
	// The deploy pulls these anyway, so refreshing them here would pull twice.
	// prepareDeployJobImages skips jobs with Build != nil, so exclude them here too.
	deployPulled := make(map[string]struct{})
	for _, ref := range pullableImageRefs(project, true, func(pullPolicy, _ string) bool {
		return resolve(pullPolicy) == composeTypes.PullPolicyAlways
	}) {
		if key := canonicalImageRef(ref); key != "" {
			deployPulled[key] = struct{}{}
		}
	}
	return pullableImageRefs(project, false, func(pullPolicy, imageRef string) bool {
		if resolve(pullPolicy) != composeTypes.PullPolicyMissing {
			return false
		}
		if _, pulledOnDeploy := deployPulled[canonicalImageRef(imageRef)]; pulledOnDeploy {
			return false
		}
		return (NormalizePullPolicy(pullPolicy) == "" && requestPullPolicy == "") || hasLatestTag(imageRef)
	})
}

func hasLatestTag(imageRef string) bool {
	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(imageRef))
	if err != nil {
		return false
	}
	if _, pinned := named.(reference.Digested); pinned {
		return false
	}
	tagged, ok := reference.TagNameOnly(named).(reference.Tagged)
	return ok && tagged.Tag() == "latest"
}

func pullableImageRefs(project *composeTypes.Project, skipBuildJobs bool, include func(pullPolicy, imageRef string) bool) []string {
	if project == nil {
		return nil
	}
	return uniqueImageRefs(len(project.Services), func(yieldAll func(string)) {
		pullPolicy := ""
		yield := func(imageRef string) {
			if include(pullPolicy, imageRef) {
				yieldAll(imageRef)
			}
		}
		for _, service := range project.Services {
			pullPolicy = service.PullPolicy
			if service.Build == nil {
				yield(service.Image)
			}
			for _, image := range composeapi.GetDependentImages(service, project.Name) {
				yield(image)
			}
			for _, volume := range service.Volumes {
				if volume.Type == composeTypes.VolumeTypeImage {
					yield(volume.Source)
				}
			}
		}
		for _, job := range project.Jobs {
			if skipBuildJobs && job.Build != nil {
				continue
			}
			pullPolicy = job.PullPolicy
			if job.Build == nil {
				yield(job.Image)
			}
			for _, volume := range job.Volumes {
				if volume.Type == composeTypes.VolumeTypeImage {
					yield(volume.Source)
				}
			}
		}
	})
}

func RefreshComposeImageLabel(labels map[string]string, imageDigest string) {
	if imageDigest == "" {
		return
	}
	for key := range labels {
		if strings.EqualFold(key, composeapi.ImageDigestLabel) {
			labels[key] = imageDigest
		}
	}
}

func ComposeImageDigest(inspect mobyClient.ImageInspectResult) string {
	matcher := platforms.Default()
	var available []mobyImage.ManifestSummary
	for _, m := range inspect.Manifests {
		if m.Kind == mobyImage.ManifestKindImage && m.Available {
			available = append(available, m)
		}
	}
	for _, m := range available {
		if m.ImageData != nil && matcher.Match(m.ImageData.Platform) {
			return m.ID
		}
	}
	if len(available) == 1 {
		return available[0].ID
	}
	return inspect.ID
}

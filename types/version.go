package types

import (
	"cmp"
	"regexp"
	"strings"
	"time"
)

type (
	VersionInfo struct {
		SignInProvider   string   `json:"signInProvider,omitempty"`
		CurrentVersion   string   `json:"currentVersion"`
		CurrentTag       string   `json:"currentTag,omitempty"`
		CurrentDigest    string   `json:"currentDigest,omitempty"`
		Revision         string   `json:"revision"`
		ShortRevision    string   `json:"shortRevision"`
		GoVersion        string   `json:"goVersion"`
		NodeVersion      string   `json:"nodeVersion"`
		SvelteKitVersion string   `json:"svelteKitVersion"`
		BuildTime        string   `json:"buildTime,omitempty"`
		DisplayVersion   string   `json:"displayVersion"`
		NewestVersion    string   `json:"newestVersion,omitempty"`
		NewestDigest     string   `json:"newestDigest,omitempty"`
		ReleaseURL       string   `json:"releaseUrl,omitempty"`
		ReleaseNotes     string   `json:"releaseNotes,omitempty"`
		ReleasedAt       string   `json:"releasedAt,omitempty"`
		SwarmServiceID   string   `json:"swarmServiceId,omitempty"`
		EnabledFeatures  []string `json:"enabledFeatures,omitempty"`
		Buildables       []string `json:"buildables,omitempty"`
		DigestPinned     bool     `json:"digestPinned,omitempty"`
		IsSemverVersion  bool     `json:"isSemverVersion"`
		IsStableVersion  bool     `json:"isStableVersion"`
		UpdateAvailable  bool     `json:"updateAvailable"`
	}

	VersionCheck struct {
		CurrentVersion  string `json:"currentVersion"`
		NewestVersion   string `json:"newestVersion,omitempty"`
		ReleaseURL      string `json:"releaseUrl,omitempty"`
		UpdateAvailable bool   `json:"updateAvailable"`
	}

	VersionStreamEvent struct {
		Timestamp time.Time    `json:"timestamp"`
		Info      *VersionInfo `json:"info,omitempty"`
		Type      string       `json:"type"`
	}
)

var exactReleaseTagPattern = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+].*)?$`)

func (i *VersionInfo) AlreadyOnNewest() bool {
	if i == nil || i.UpdateAvailable {
		return false
	}

	currentTag := strings.TrimSpace(i.CurrentTag)
	currentVersion := strings.TrimPrefix(strings.TrimSpace(i.CurrentVersion), "v")
	newestVersion := strings.TrimPrefix(strings.TrimSpace(i.NewestVersion), "v")
	// Mutable channel tags (e.g. :next, :latest) and digest-pinned refs pull in place and ignore NewestVersion;
	// exact release tags (or unknown tags) move to NewestVersion, so matching digests on an old tag do not mean current.
	tracksReleaseTag := !i.DigestPinned && (currentTag == "" || exactReleaseTagPattern.MatchString(currentTag))
	if tracksReleaseTag && newestVersion != "" && currentVersion != newestVersion {
		return false
	}

	currentDigest := strings.TrimSpace(i.CurrentDigest)
	newestDigest := strings.TrimSpace(i.NewestDigest)

	// Digests alone catch a mutable tag rebuilt at the same version. Once either side
	// resolves, both must resolve and agree; a matching version tag is not enough.
	switch {
	case cmp.Or(currentDigest, newestDigest) != "":
		return currentDigest == newestDigest
	case newestVersion != "":
		return tracksReleaseTag && currentVersion == newestVersion
	default:
		return false
	}
}

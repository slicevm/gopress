package version

import (
	"fmt"
	"runtime"
	"strings"
)

// Single source of truth for GoPress's compiled version.
// Updated automatically via `go run ./cmd/gopress-release bump <patch|minor|major|X.Y.Z>`
// and overridable at build time via Go -ldflags.
var (
	Version   = "0.1.0"
	Commit    = "dev"
	BuildDate = "dev"
)

// Info describes the running GoPress binary version and runtime environment.
type Info struct {
	Version   string `json:"version"`
	Tag       string `json:"tag"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

// Tag returns the SemVer git tag form (e.g. "v0.1.0").
func Tag() string {
	v := strings.TrimPrefix(strings.TrimSpace(Version), "v")
	if v == "" {
		v = "0.0.0-dev"
	}
	return "v" + v
}

// Current returns structured version metadata for APIs, CLI flags, and the Admin UI About popup.
func Current() Info {
	v := strings.TrimPrefix(strings.TrimSpace(Version), "v")
	return Info{
		Version:   v,
		Tag:       Tag(),
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}

// String returns a concise human-readable version banner string.
func String() string {
	info := Current()
	return fmt.Sprintf("GoPress %s (commit %s, built %s, %s %s)", info.Tag, info.Commit, info.BuildDate, info.GoVersion, info.Platform)
}

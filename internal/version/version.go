// Package version exposes the build version of Ryotunes.
package version

// Version is replaced for packaged builds with -ldflags -X.
var Version = "dev"

// prerelease is set with -ldflags -X: "false" for a stable build, anything
// else follows prereleases. One commit builds for either track, so main and
// unstable-dev never need a branch-only commit.
var prerelease = "true"

// Prerelease says whether this build updates to prereleases.
func Prerelease() bool { return prerelease != "false" }

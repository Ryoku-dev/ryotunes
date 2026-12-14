// Package version exposes the build version of Ryotunes.
package version

// Version is replaced for packaged builds with -ldflags -X.
var Version = "dev"

// Prerelease says which releases this build updates to. The release script sets
// it: false for a build of main, true for one of unstable-dev.
const Prerelease = true

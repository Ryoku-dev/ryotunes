# Ryotunes release checklist

Releases publish themselves. Every push to `unstable-dev` becomes a prerelease
for Ryoku's unstable channel; every push to `main` becomes the stable release.

## Prepare the version

`release/next-version.sh` takes `VERSION` when that number is still free and the
next patch number otherwise, so a small fix needs no version change. For a new
minor or major version:

1. Run `./release/sync-version.sh X.Y.Z --release`.
2. Put the user-visible changes under `## vX.Y.Z - YYYY-MM-DD` in
   `CHANGELOG.md`, with an empty `## Unreleased` above it.

For a small fix, write the notes under `## Unreleased`. The release notes take
the lines that were not yet in `CHANGELOG.md` at the previous release on the same
track; the workflow commits nothing, so move them to a version heading yourself
when you next bump `VERSION`.

The track is a build flag, not a committed value: a stable build passes
`-X github.com/ryoku-dev/ryotunes/internal/version.prerelease=false`, and a
build without it follows prereleases. `release/build-arch-package.sh` reads it
from `RYOTUNES_PRERELEASE` (default `true`).

## Check the tree

Run the release gate from the repository root:

```sh
./release/check.sh
```

The gate covers formatting, vet, tests, pure Go binary builds, version alignment, the no-em-dash rule, client role literals and desktop file validation when available.

## Build the package

Build the exact checkout with the release package script:

```sh
rm -rf dist
./release/build-arch-package.sh dist
```

The output must include:

```text
dist/ryotunes-X.Y.Z-1-x86_64.pkg.tar.zst
dist/ryotunes-X.Y.Z-1-x86_64.pkg.tar.zst.sha256
```

The package filename is epochless. Its metadata must report `ryotunes 1:X.Y.Z-1`.

The package builder runs the glibc ceiling check. Run it explicitly against the final package when reviewing a copied or rebuilt artifact:

```sh
./release/check-glibc.sh dist/ryotunes-X.Y.Z-1-x86_64.pkg.tar.zst 2.41
```

Verify the sidecar and inspect the package contents:

```sh
(
  cd dist
  sha256sum -c ryotunes-X.Y.Z-1-x86_64.pkg.tar.zst.sha256
)
bsdtar -tf dist/ryotunes-X.Y.Z-1-x86_64.pkg.tar.zst
```

The package must contain `ryotunes`, `ryotunesd`, `ryotunes-cli`, `ryotunes-sync`, `ryotunes-diagnostics`, the systemd user units, desktop entry, metainfo, icons, Matugen template, license, README and upstream notice. Its install hooks must not restart the daemon during an update and must never remove `ryoku-desktop`.

## Publish and tag

1. Push to `unstable-dev` for a prerelease, or merge `unstable-dev` into `main` for a stable release.
2. The Release workflow tags the pushed commit `vX.Y.Z` (the next free number from `release/next-version.sh`), writes that version into its own checkout without committing, builds the source archive and package, then creates the GitHub release. It pushes no branch except `hyperion`, which follows `unstable-dev` for the Nix port and older Ryoku installs.
3. Confirm tag `vX.Y.Z` points to the intended commit.
4. Confirm the release has the package, package checksum, source archive and source checksum.
5. Confirm the release notes come from the matching changelog section.
6. Install the published package on an Arch or Ryoku system, Quit Ryotunes, reopen it and confirm the client and daemon report the new version.
7. Run `./release/void/install.sh X.Y.Z` on Void and confirm the glibc check and xbps upgrade complete.

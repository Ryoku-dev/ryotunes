# ryotunes-bin AUR packaging

This directory contains the AUR recipe for the precompiled x86_64 Ryotunes release. The recipe downloads the matching Arch package and its SHA-256 sidecar from the official GitHub release, verifies the payload, and installs its `usr/` tree.

Before publishing an update:

1. In the AUR checkout, set `pkgver` to the release you publish and `pkgrel` to 1. This tree keeps only the floor of the version line, because releases are tagged without a commit.
2. Confirm that both release assets exist for `pkgver`.
3. Run `makepkg --verifysource` and `makepkg -si` on Arch Linux.
4. Regenerate `.SRCINFO` with `makepkg --printsrcinfo > .SRCINFO` in the AUR checkout.
5. Publish `PKGBUILD`, `.SRCINFO`, `ryotunes-bin.install`, and `LICENSE` together.

The application is GPL-3.0-or-later. These packaging instructions are offered under 0BSD.

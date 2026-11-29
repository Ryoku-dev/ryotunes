# Upstream and licensing

Ryotunes is a modified GPL-3.0-or-later work derived from the open-source project originally published by SimoHypers as LiMusic. Ryotunes has its own product identity and UI, while retaining and adapting parts of the original Rust/Tauri/YouTube Music playback stack.

The original project is available at:

- https://github.com/SimoHypers/limusic

Ryotunes incorporates the functional upstream changes published after upstream v0.5.7 through v0.5.10: watch-history fallback/cache tracking, WebKitGTK dialog centering, Discord artist-status behavior, collaborative playlist handling, virtual-list scroll anchoring, artwork colour extraction, wheel volume control, settings-structure cleanup, and authenticated private-upload playback. Visual and theme changes are adapted to Ryoku rather than copied wholesale.

The GPL license in `LICENSE` applies to this redistributed modified work. Do not remove required copyright or license notices from code you redistribute.

## Bundled data

The Arch package ships the mecab-ipadic 2.7.0 dictionary (as compiled for vibrato by daac-tools, `ipadic-mecab-2_7_0.tar.xz`) under `/usr/share/ryotunes/dict/ipadic/`, used only to romanize Japanese lyrics. IPADIC is copyright Nara Institute of Science and Technology (NAIST) and is distributed under its own license, not the GPL. Its `COPYING` and `NOTICE` files are installed as `/usr/share/licenses/ryotunes/IPADIC-COPYING` and `IPADIC-NOTICE`, and the PKGBUILD lists it as `LicenseRef-IPADIC`. Redistributors who ship the dictionary must keep those notices with it.

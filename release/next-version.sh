#!/usr/bin/env bash
# VERSION when nothing has been released under it yet, otherwise the next patch
# after the newest tag on its major line.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
version=$(tr -d '[:space:]' < "$root/VERSION")
newest=$(git -C "$root" tag -l "v${version%%.*}.*" | sed -nE 's/^v([0-9]+\.[0-9]+\.[0-9]+)$/\1/p' | sort -V | tail -n1)
if [[ -z $newest || ($newest != "$version" && $(printf '%s\n' "$newest" "$version" | sort -V | tail -n1) == "$version") ]]; then
  printf '%s\n' "$version"
else
  printf '%s.%d\n' "${newest%.*}" "$((${newest##*.} + 1))"
fi

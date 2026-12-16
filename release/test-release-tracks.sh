#!/usr/bin/env bash
# Releases only tag, and the track is a build flag: a main build and an
# unstable-dev build of one commit differ only by -ldflags, and the Release
# workflow never commits or pushes a branch (hyperion aside).
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() { printf 'test-release-tracks: %s\n' "$*" >&2; exit 1; }
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@invalid GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@invalid
pkg=github.com/ryoku-dev/ryotunes/internal/version

# 1. Writing the version on main and on unstable-dev gives the same tree.
for branch in main unstable-dev; do
  mkdir "$work/$branch"
  git ls-files -z | tar --null -T - -cf - | tar -xf - -C "$work/$branch"
  (cd "$work/$branch" && GITHUB_REF_NAME=$branch GITHUB_REF=refs/heads/$branch SOURCE_DATE_EPOCH=0 \
    bash release/sync-version.sh 9.8.7 --release >/dev/null)
done
diff -r "$work/main" "$work/unstable-dev" >&2 || fail 'sync-version.sh writes something branch-specific'

# 2. Both builds of the same commit differ only by -ldflags, and each follows its own track.
for track in true false; do
  go test -c -o "$work/$track.test" -ldflags "-X $pkg.prerelease=$track" ./internal/version
  RYOTUNES_WANT_PRERELEASE=$track "$work/$track.test" -test.run '^TestPrereleaseFollowsTheBuildFlag$' >/dev/null \
    || fail "a build with prerelease=$track does not follow that track"
done
changed=$(diff <(go version -m "$work/true.test" | sed 1d) <(go version -m "$work/false.test" | sed 1d) | grep '^[<>]' || true)
if [[ $(grep -c . <<<"$changed") != 2 ]] || grep -qv -- '-ldflags=' <<<"$changed"; then
  fail "builds differ by more than -ldflags: $changed"
fi
# shellcheck disable=SC2016 # the PKGBUILD's own expansion, matched literally
grep -qF 'internal/version.prerelease=${RYOTUNES_PRERELEASE:-true}' release/arch/PKGBUILD \
  || fail 'release/arch/PKGBUILD does not pass the track to the build'

# 3. The workflow has no commit, and pushes only tags and hyperion.
workflow=.github/workflows/release.yml
! grep -nE '\bgit\b.*\bcommit\b' "$workflow" || fail "$workflow commits"
while IFS= read -r push; do
  [[ $push =~ git\ push\ origin\ \"refs/tags/ || $push =~ git\ push\ --force\ origin\ HEAD:refs/heads/hyperion$ ]] \
    || fail "$workflow pushes more than a tag or hyperion: $push"
done < <(grep -E '\bgit push\b' "$workflow")

# Run the tagging step itself against a scratch origin, with gh stubbed.
step=$(awk '
  /- name: Reserve the version/ { found = 1 }
  found && !body && /run: \|/ { body = 1; indent = match($0, /[^ ]/); next }
  body && /[^ ]/ && match($0, /[^ ]/) <= indent { exit }
  body { print substr($0, indent + 2) }
' "$workflow")
[[ -n $step ]] || fail "no Reserve the version step in $workflow"
mkdir -p "$work/bin" "$work/app/release"
# shellcheck disable=SC2016 # expanded by the stub when it runs
printf '#!/bin/sh\nprintf "%%s\\n" "${GH_STUB_PRERELEASE:-}"\n' > "$work/bin/gh"
chmod +x "$work/bin/gh"
git init -q --bare -b unstable-dev "$work/origin.git"
cp VERSION "$work/app/"
cp release/next-version.sh "$work/app/release/"
(
  cd "$work/app"
  git init -q -b unstable-dev
  git add -A
  git commit -qm base
  git tag "v$(tr -d '[:space:]' < VERSION)"
  git remote add origin "$work/origin.git"
  git push -q origin HEAD:refs/heads/unstable-dev HEAD:refs/heads/main
)
run_step() {
  (cd "$work/app" && : > "$work/out" && PATH="$work/bin:$PATH" GITHUB_OUTPUT="$work/out" \
    GITHUB_REF_NAME=$1 PRERELEASE=$2 GH_STUB_PRERELEASE=${3:-} bash -eo pipefail -c "$step" 2>"$work/err") \
    || { cat "$work/err" >&2; fail "the tagging step failed on $1"; }
}
head=$(git -C "$work/app" rev-parse HEAD)
for branch in unstable-dev main; do
  prerelease=true
  [[ $branch != main ]] || prerelease=false
  run_step "$branch" "$prerelease"
  version=$(sed -n 's/^version=//p' "$work/out")
  [[ $(git -C "$work/app" rev-parse HEAD) == "$head" ]] || fail "the $branch step made a commit"
  [[ $(git -C "$work/origin.git" rev-parse "refs/heads/$branch") == "$head" ]] || fail "the $branch step moved $branch"
  [[ $(git -C "$work/origin.git" rev-parse "refs/tags/v$version^{commit}") == "$head" ]] || fail "v$version is not on the pushed commit"
  grep -qxF "commit=$head" "$work/out" || fail "the $branch step does not hand on the pushed commit"
done
[[ $(git -C "$work/origin.git" rev-parse refs/heads/hyperion) == "$head" ]] || fail 'hyperion does not follow unstable-dev'
[[ $(git -C "$work/origin.git" tag --points-at "$head" | wc -l) == 2 ]] || fail 'expected one new tag per track'
# A commit already released on this track is left alone.
run_step unstable-dev true true
[[ ! -s $work/out ]] || fail 'a released commit was tagged again'

printf 'release track checks passed\n'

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

# The container package job runs git on the checkout, which needs the
# workspace trusted outside checkout's temporary HOME.
grep -q 'git config --global --add safe.directory "$GITHUB_WORKSPACE"' .github/workflows/release.yml \
  || fail 'the package job runs git in a container without trusting the workspace'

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
# `release list` gives the tags already released on this track, as its --jq filter would.
cat > "$work/bin/gh" <<'STUB'
#!/bin/sh
if [ "$1 $2" = 'release list' ]; then printf '%s\n' ${GH_STUB_LIST:-}; else printf '%s\n' "${GH_STUB_PRERELEASE:-}"; fi
STUB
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
    GITHUB_REF_NAME=$1 PRERELEASE=$2 GH_STUB_PRERELEASE=${3:-} GH_STUB_LIST=${4:-} bash -eo pipefail -c "$step" >/dev/null 2>"$work/err") \
    || { cat "$work/err" >&2; fail "the tagging step failed on $1"; }
}
head=$(git -C "$work/app" rev-parse HEAD)
floor_tag=v$(tr -d '[:space:]' < VERSION)
for branch in unstable-dev main; do
  prerelease=true
  [[ $branch != main ]] || prerelease=false
  run_step "$branch" "$prerelease" '' "$floor_tag"
  version=$(sed -n 's/^version=//p' "$work/out")
  grep -qxF "previous=$floor_tag" "$work/out" || fail "the $branch step does not name the previous release"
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
# A re-run of an older push releases nothing once the branch has moved on.
tags=$(git -C "$work/origin.git" tag)
(cd "$work/app" && git commit -q --allow-empty -m newer && git push -q origin HEAD:refs/heads/unstable-dev && git checkout -q --detach HEAD^)
run_step unstable-dev true
[[ ! -s $work/out ]] || fail 'a re-run released a commit that is no longer the branch tip'
[[ $(git -C "$work/origin.git" rev-parse refs/heads/hyperion) == "$head" ]] || fail 'a re-run moved hyperion'
[[ $(git -C "$work/origin.git" tag) == "$tags" ]] || fail 'a re-run pushed a tag'

# 4. Release notes leave out lines already in CHANGELOG.md at the previous release.
notes=$work/notes
mkdir -p "$notes/release"
cp release/release-notes.sh "$notes/release/"
(
  cd "$notes"
  git init -q
  printf '# Changelog\n\n## Unreleased\n\n- Fixed a thing.\n\n## v1.0.0 - 2026-01-01\n\n- First.\n' > CHANGELOG.md
  git add -A
  git commit -qm one
  git tag v1.0.1
  sed -i -e 's/^- Fixed a thing\.$/- Fixed a thing.\n\n- Fixed another thing./' \
    -e 's/^## Unreleased$/## Unreleased\n\n## v1.0.2 - 2026-01-02/' CHANGELOG.md
)
all=$(bash "$notes/release/release-notes.sh" 1.0.2)
new=$(bash "$notes/release/release-notes.sh" 1.0.2 v1.0.1)
for line in '- Fixed a thing.' '- Fixed another thing.'; do
  grep -qxF -- "$line" <<<"$all" || fail "release notes without a previous release lost a line: $all"
done
grep -qxF -- '- Fixed another thing.' <<<"$new" || fail "release notes lost the new line: $new"
! grep -qxF -- '- Fixed a thing.' <<<"$new" || fail "release notes repeat what the previous release shipped: $new"
! grep -qxF -- '- First.' <<<"$new" || fail "release notes run into the next section: $new"

# 5. The Void installer takes the newest release in the clone's history, not the VERSION floor.
void=$work/void
mkdir -p "$void/release/void" "$void/bin"
cp release/void/install.sh release/void/depends "$void/release/void/"
printf '2.0.0\n' > "$void/VERSION"
for tool in xbps-create bsdtar; do printf '#!/bin/sh\n' > "$void/bin/$tool"; done
printf '#!/bin/sh\nprintf "%%s\\n" "$@" >> "%s"\nexit 22\n' "$void/urls" > "$void/bin/curl"
chmod +x "$void/bin/"*
void_url() {
  : > "$void/urls"
  (cd "$work" && PATH="$void/bin:$PATH" bash "$void/release/void/install.sh" "$@" >/dev/null 2>&1) || true
  grep -o 'releases/download/[^/]*/' "$void/urls" | head -n1
}
[[ $(void_url) == releases/download/v2.0.0/ ]] || fail 'the Void installer does not fall back to VERSION outside a clone'
(
  cd "$void"
  git init -q
  git add -A
  git commit -qm base
  git tag v2.0.0
  git tag v2.0.9
  git tag v2.0.10
  git tag v3.0.0 "$(git commit-tree -m other "HEAD^{tree}")"
)
[[ $(void_url) == releases/download/v2.0.10/ ]] || fail 'the Void installer does not take the newest release tag on its line'
[[ $(void_url 2.0.9) == releases/download/v2.0.9/ ]] || fail 'the Void installer ignores the version it was given'

printf 'release track checks passed\n'

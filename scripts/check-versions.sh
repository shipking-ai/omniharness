#!/usr/bin/env bash
# The version is written in one place: internal/version/version.go. This checks
# that every other place agrees with it, so a stale npm package cannot ship
# beside fresh Go binaries. Run it in CI, and after any version edit.
#
#   scripts/check-versions.sh
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

fail=0

# go_version reads the one source. The pattern is anchored to the declaration
# so a version mentioned in a comment cannot be mistaken for it.
go_version="$(sed -n 's/^var Version = "\([0-9][0-9.]*\)"$/\1/p' internal/version/version.go)"
if [ -z "$go_version" ]; then
  echo "check-versions: no version found in internal/version/version.go" >&2
  exit 1
fi

check() { # what, found, want
  if [ "$2" != "$3" ]; then
    echo "check-versions: $1 says $2, but internal/version.Version is $3" >&2
    fail=1
  fi
}

npm_version="$(node -p "require('./npm/package.json').version")"
lock_version="$(node -p "require('./npm/package-lock.json').version")"
lock_root="$(node -p "require('./npm/package-lock.json').packages[''].version")"

check "npm/package.json" "$npm_version" "$go_version"
check "npm/package-lock.json" "$lock_version" "$go_version"
check "npm/package-lock.json packages[\"\"]" "$lock_root" "$go_version"

# A doc that quotes the harness version has to quote this one. The scan is
# narrow on purpose: the program name followed by a version, so a dependency
# version or a changelog entry cannot trip it.
while IFS= read -r hit; do
  [ -n "$hit" ] || continue
  where="${hit%%:*}"
  quoted="$(printf '%s' "$hit" | grep -oE 'omniharness( |-cli@)v?[0-9]+\.[0-9]+\.[0-9]+' | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -1)"
  check "$where" "$quoted" "$go_version"
done < <(grep -rEn 'omniharness( |-cli@)v?[0-9]+\.[0-9]+\.[0-9]+' README.md docs/*.md 2>/dev/null || true)

if [ "$fail" != "0" ]; then
  echo "check-versions: edit internal/version/version.go, then run scripts/release-npm.sh --print-next-version" >&2
  exit 1
fi

echo "check-versions: go, npm and the docs all say $go_version"

#!/usr/bin/env bash
# Build, verify and publish the omniharness-cli npm wrapper.
#
# The version has one source: internal/version/version.go. This script bumps
# that line and writes npm/package.json and npm/package-lock.json from it, so
# the two programs and the two channels cannot disagree. A git tag only marks
# the release; nothing reads a version back out of a tag.
#
# Usage:
#   scripts/release-npm.sh               # auto-bump patch (0.1.4 -> 0.1.5), verify, publish
#   scripts/release-npm.sh --minor       # auto-bump minor (0.1.4 -> 0.2.0)
#   scripts/release-npm.sh --major       # auto-bump major (0.1.4 -> 1.0.0)
#   scripts/release-npm.sh 0.2.0         # explicit version
#   scripts/release-npm.sh --dry-run     # bump + verify only, skip publish
#
# Prerequisites:
#   - npm authenticated. In CI this is npm trusted publishing (OIDC): the
#     workflow's id-token permission is the credential, so no token is stored.
#     Running it by hand needs `npm login`, or a granular token with "Bypass
#     2FA for publish" set as NODE_AUTH_TOKEN or in .npmrc.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

DRY_RUN=0
PRINT_ONLY=0
BUMP="patch"
VERSION_ARG=""
for arg in "$@"; do
  case "$arg" in
    --dry-run)            DRY_RUN=1 ;;
    --print-next-version) PRINT_ONLY=1 ;;
    --minor)              BUMP="minor" ;;
    --major)              BUMP="major" ;;
    -*)        echo "unknown option: $arg" >&2; exit 2 ;;
    *)         VERSION_ARG="$arg" ;;
  esac
done

# latest_published queries npm for the current published version of the package.
# Returns empty string when the package has never been published.
latest_published() {
  npm view omniharness-cli version 2>/dev/null || true
}

# latest_tag reads the newest release tag already in the repository. This is a
# second guard against a just-published npm version not being visible in the
# registry yet.
latest_tag() {
  git tag --list 'v*' --sort=-v:refname 2>/dev/null \
    | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' \
    | head -1 | sed 's/^v//' || true
}

# go_version reads the one source of truth.
go_version() {
  sed -n 's/^var Version = "\([0-9][0-9.]*\)"$/\1/p' internal/version/version.go
}

# next_version prints the version that would be published, writing nothing.
#
# The baseline is internal/version/version.go. The one exception is a published
# npm version ahead of it — that means the Go line is stale, and bumping from
# the published version is the only way to avoid a publish npm will refuse.
next_version() {
  VERSION_ARG="$VERSION_ARG" BUMP="$BUMP" LATEST_PUBLISHED="$(latest_published)" \
    LATEST_TAG="$(latest_tag)" GO_VERSION="$(go_version)" node -e '
    const go = process.env.GO_VERSION;
    if (!/^[0-9]+\.[0-9]+\.[0-9]+$/.test(go)) {
      console.error("cannot read the version from internal/version/version.go");
      process.exit(1);
    }
    const latest = process.env.LATEST_PUBLISHED;
    const tag = process.env.LATEST_TAG;
    const newer = (a, b) => {
      const [x, y] = [a.split(".").map(Number), b.split(".").map(Number)];
      for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] > y[i];
      return false;
    };
    let base = go;
    for (const [candidate, source] of [[tag, "git tag v"], [latest, "npm has"]]) {
      if (candidate && /^[0-9]+\.[0-9]+\.[0-9]+$/.test(candidate) && newer(candidate, base)) {
        console.error(`note: ${source}${candidate}, ahead of ${base} — moving from ${candidate}`);
        base = candidate;
      }
    }
    const [maj, min, pat] = base.split(".").map(Number);
    if (process.env.VERSION_ARG) console.log(process.env.VERSION_ARG);
    else if (process.env.BUMP === "major") console.log(`${maj + 1}.0.0`);
    else if (process.env.BUMP === "minor") console.log(`${maj}.${min + 1}.0`);
    else console.log(`${maj}.${min}.${pat + 1}`);
  '
}

# bump_version writes the resolved version into the Go line, package.json and
# the lockfile, then prints it. Writing all three here is the point: a release
# that updates only package.json leaves `npm ci` and the Go binaries disagreeing
# about what they are.
bump_version() {
  VERSION="$(next_version)"
  VERSION="$VERSION" node -e '
    const fs = require("fs");
    const v = process.env.VERSION;
    const both = (p) => {
      const j = JSON.parse(fs.readFileSync(p, "utf8"));
      j.version = v;
      if (j.packages && j.packages[""]) j.packages[""].version = v;
      fs.writeFileSync(p, JSON.stringify(j, null, 2) + "\n");
    };
    both("npm/package.json");
    both("npm/package-lock.json");
    const go = fs.readFileSync("internal/version/version.go", "utf8");
    fs.writeFileSync("internal/version/version.go",
      go.replace(/^var Version = "[0-9.\-a-z]*"$/m, `var Version = "${v}"`));
  '
  echo "$VERSION"
}

# --print-next-version resolves the next version and stops, without publishing.
# The release uses it to build and verify the Go binaries *before* npm goes
# out, then passes the same version back in explicitly — so the two channels
# cannot disagree about what shipped, and a broken build stops the release
# rather than stranding a published npm version with no binaries.
if [[ "$PRINT_ONLY" == "1" ]]; then
  next_version
  exit 0
fi

VERSION="$(bump_version)"

# Hand the resolved version to the workflow so the git tag matches what was
# published, rather than re-deriving it.
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  echo "version=$VERSION" >> "$GITHUB_OUTPUT"
fi

# The package ships the new Ink/Mastra TUI. Build it before packaging so the
# published launcher executes the TypeScript interface rather than the legacy
# Go Bubble Tea cockpit.
cd npm
npm install --ignore-scripts

# Verify the TypeScript side before building it. This is the same suite CI
# runs on pull requests; running it here too means a release can never ship a
# tarball whose tests were never executed.
echo "Verifying: npm test"
npm test
npm run build
cd "$REPO_ROOT"

echo "Built omniharness-cli v$VERSION TypeScript CLI"

if [[ "$DRY_RUN" == "1" ]]; then
  echo "Dry run: publish skipped. Next version would be $VERSION"
  exit 0
fi

cd npm
npm publish
echo "Published omniharness-cli v$VERSION"

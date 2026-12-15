// Package version holds build metadata.
package version

// Version is the semantic version, and the one source of it: npm/package.json,
// npm/package-lock.json and anything in the docs that quotes a version are
// written from this line or checked against it (scripts/check-versions.sh).
// A git tag only marks the release. Overridden at build time via
// -ldflags "-X omniharness/internal/version.Version=...".
var Version = "2.0.0"

// Commit is the git commit, when built from a checkout.
var Commit = "dev"

// Short renders the version without the program name: "0.2.1 (abc1234)".
// cobra prints its own "<name> version <Version>", so handing it String()
// produced "omniharness version omniharness 0.2.1 (abc1234)".
func Short() string {
	return Version + " (" + Commit + ")"
}

// String renders the full version string, for output that stands on its own.
func String() string {
	return "omniharness " + Short()
}

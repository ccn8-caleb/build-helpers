// Package version holds bh's release version and the details of the build
// it was compiled from.
//
// Version: bump the patch number for every release (0.1.1, 0.1.2, …) and add
// a matching "## [x.y.z]" entry to CHANGELOG.md; a test fails without one,
// so CI does too. The minor number only moves for a milestone called out on
// purpose. See docs/development/releasing.md.
package version

import (
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"
)

// Version is the current release.
const Version = "0.3.2"

// Stage marks the release's maturity. The 0.x series is alpha: commands,
// flags and output may still change between releases. Clear it at 1.0.
const Stage = "alpha"

// ChangelogURL is where release notes live.
const ChangelogURL = "https://github.com/ccn8-caleb/build-helpers/blob/master/CHANGELOG.md"

// BuildInfo describes the commit a binary was built from.
type BuildInfo struct {
	Revision string // commit hash, "" when unknown
	Date     string // commit date, YYYY-MM-DD, "" when unknown
	Modified bool   // built from a checkout with uncommitted changes
	Release  string // module version installed from a release tag, e.g. "v0.1.0"
}

// Build reads the build details Go embeds in every binary: VCS stamps for
// `go build` in a checkout, the tag for `go install ...@v0.1.0` (and @latest,
// which resolves to the newest tag), or the pseudo-version for an untagged
// commit such as `go install ...@master`.
func Build() BuildInfo {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return BuildInfo{}
	}
	return fromBuildInfo(info)
}

// fromBuildInfo picks the build's details, best source first: the VCS stamps,
// then the commit in a pseudo-version, then a release tag. Only one of
// Revision and Release is ever set.
func fromBuildInfo(info *debug.BuildInfo) BuildInfo {
	var b BuildInfo
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Revision = s.Value
		case "vcs.time":
			if len(s.Value) >= 10 {
				b.Date = s.Value[:10]
			}
		case "vcs.modified":
			b.Modified = s.Value == "true"
		}
	}
	if b.Revision == "" {
		b.Revision, b.Date = fromPseudoVersion(info.Main.Version)
	}
	if b.Revision == "" && releaseTag.MatchString(info.Main.Version) {
		b.Release = info.Main.Version
	}
	return b
}

// releaseTag matches a plain release version such as v0.1.0 (not a
// pseudo-version, and not "(devel)").
var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// fromPseudoVersion extracts the commit and date from a Go pseudo-version
// such as v0.0.0-20261201023500-1dfb4b8e0c2a (what `go install ...@latest`
// records when the module has no release tags).
func fromPseudoVersion(v string) (rev, date string) {
	parts := strings.Split(v, "-")
	if len(parts) < 3 {
		return "", ""
	}
	rev, ts := parts[len(parts)-1], parts[len(parts)-2]
	if i := strings.LastIndex(ts, "."); i >= 0 {
		ts = ts[i+1:] // v0.1.1-0.20261201023500-... form
	}
	if len(rev) != 12 || len(ts) != 14 {
		return "", ""
	}
	return rev, ts[0:4] + "-" + ts[4:6] + "-" + ts[6:8]
}

// Label is the version as shown to people, e.g.
// "0.1.0 alpha (build 1dfb4b8, 2026-12-01)", "0.1.1 alpha (release v0.1.1)"
// or "0.1.0 alpha (dev build)".
func Label() string { return label(Build()) }

// label formats [Version] with the details of build b; see [Label] for the
// forms.
func label(b BuildInfo) string {
	v := Version
	if Stage != "" {
		v += " " + Stage
	}
	if b.Release != "" {
		return v + " (release " + b.Release + ")"
	}
	if b.Revision == "" {
		return v + " (dev build)"
	}
	rev := b.Revision
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if b.Modified {
		rev += "-dirty"
	}
	if b.Date != "" {
		return fmt.Sprintf("%s (build %s, %s)", v, rev, b.Date)
	}
	return fmt.Sprintf("%s (build %s)", v, rev)
}

// LabelFor is Label with a known commit, for builds that can't read their
// own VCS stamp (the docs export runs under `go run`).
func LabelFor(revision, date string) string {
	return label(BuildInfo{Revision: revision, Date: date})
}

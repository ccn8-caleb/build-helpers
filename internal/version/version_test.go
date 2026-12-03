package version

import (
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
)

// TestChangelogHasVersion enforces the release rule: every Version needs a
// "## [x.y.z] — YYYY-MM-DD — Title" entry in CHANGELOG.md.
func TestChangelogHasVersion(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(Version) {
		t.Fatalf("Version %q is not x.y.z", Version)
	}
	data, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	entry := regexp.MustCompile(`(?m)^## \[` + regexp.QuoteMeta(Version) + `\] — \d{4}-\d{2}-\d{2} — \S.*$`)
	if !entry.Match(data) {
		t.Fatalf("CHANGELOG.md has no entry for %s.\nAdd a section headed like:\n\n## [%s] — YYYY-MM-DD — Short title\n\n"+
			"(see docs/development/releasing.md)", Version, Version)
	}
	// The newest entry must be the current version: releases go on top.
	first := regexp.MustCompile(`(?m)^## \[([^\]]+)\]`).FindSubmatch(data)
	if first == nil || string(first[1]) != Version {
		t.Errorf("the first entry in CHANGELOG.md is %q; the current version %s should be on top", first[1], Version)
	}
}

func TestLabel(t *testing.T) {
	stage := ""
	if Stage != "" {
		stage = " " + Stage
	}
	for _, tc := range []struct {
		b    BuildInfo
		want string
	}{
		{BuildInfo{}, Version + stage + " (dev build)"},
		{BuildInfo{Revision: "1dfb4b8e0c2a77", Date: "2026-12-01"}, Version + stage + " (build 1dfb4b8, 2026-12-01)"},
		{BuildInfo{Revision: "1dfb4b8e0c2a77", Modified: true}, Version + stage + " (build 1dfb4b8-dirty)"},
		{BuildInfo{Release: "v0.1.1"}, Version + stage + " (release v0.1.1)"},
	} {
		if got := label(tc.b); got != tc.want {
			t.Errorf("label(%+v) = %q, want %q", tc.b, got, tc.want)
		}
	}
}

func TestFromBuildInfo(t *testing.T) {
	vcs := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "1dfb4b8e0c2a771234567890"},
		{Key: "vcs.time", Value: "2026-12-01T02:50:12Z"},
		{Key: "vcs.modified", Value: "false"},
	}}
	if got := fromBuildInfo(vcs); got.Revision != "1dfb4b8e0c2a771234567890" || got.Date != "2026-12-01" || got.Modified {
		t.Errorf("from VCS stamps: %+v", got)
	}

	for v, want := range map[string]BuildInfo{
		"v0.0.0-20261201025012-1dfb4b8e0c2a":   {Revision: "1dfb4b8e0c2a", Date: "2026-12-01"},
		"v0.1.1-0.20261201025012-1dfb4b8e0c2a": {Revision: "1dfb4b8e0c2a", Date: "2026-12-01"},
		"v0.1.0":                               {Release: "v0.1.0"},
		"v1.12.3":                              {Release: "v1.12.3"},
		"(devel)":                              {},
		"":                                     {},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: v}}
		if got := fromBuildInfo(info); got != want {
			t.Errorf("from %q: %+v, want %+v", v, got, want)
		}
	}
	if !strings.HasPrefix(ChangelogURL, "https://") {
		t.Errorf("ChangelogURL = %q", ChangelogURL)
	}
}

func TestLabels(t *testing.T) {
	// The test binary has build info, whatever it holds.
	if got := Label(); !strings.HasPrefix(got, Version+" "+Stage+" (") {
		t.Errorf("Label() = %q", got)
	}
	_ = Build()
	if got := LabelFor("1dfb4b8e0c2a", "2026-12-01"); got != Version+" "+Stage+" (build 1dfb4b8, 2026-12-01)" {
		t.Errorf("LabelFor = %q", got)
	}
}

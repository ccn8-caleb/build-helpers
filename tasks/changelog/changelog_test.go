package changelog

import (
	"strings"
	"testing"
)

func TestParseFragment(t *testing.T) {
	f, err := ParseFragment("### Fixed\n\n- **Region help.** It said ECS\n  used the registry's.\n\n### Added\n* Command tests.\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := f["Fixed"]; len(got) != 1 || got[0] != "- **Region help.** It said ECS\n  used the registry's." {
		t.Errorf("Fixed = %q", got)
	}
	if got := f["Added"]; len(got) != 1 || got[0] != "- Command tests." {
		t.Errorf("Added = %q", got)
	}
	if md := f.Markdown(); md != "### Added\n\n- Command tests.\n\n### Fixed\n\n- **Region help.** It said ECS\n  used the registry's.\n" {
		t.Errorf("Markdown =\n%s", md)
	}

	for _, bad := range []string{
		"",
		"Some text\n### Added\n- x\n",
		"### Improved\n- x\n",
		"## Added\n- x\n",
		"### Added\nnot a list item\n",
	} {
		if _, err := ParseFragment(bad); err == nil {
			t.Errorf("ParseFragment(%q) accepted", bad)
		}
	}
}

func TestVersions(t *testing.T) {
	goSrc := "package version\n\n// Version is …\nconst Version = \"0.1.10\"\n\nconst Stage = \"alpha\"\n"
	jsSrc := "export const APP_VERSION = '0.6.15';\nexport const BUILD = 'dev';\n"
	for src, want := range map[string]string{goSrc: "0.1.10", jsSrc: "0.6.15"} {
		v, err := ReadVersion(src)
		if err != nil || v != want {
			t.Errorf("ReadVersion = %q, %v; want %s", v, err, want)
		}
	}
	if out, _ := SetVersion(goSrc, "0.1.11"); !strings.Contains(out, `const Version = "0.1.11"`) || !strings.Contains(out, `Stage = "alpha"`) {
		t.Errorf("SetVersion (Go) =\n%s", out)
	}
	if out, _ := SetVersion(jsSrc, "0.7.0"); !strings.HasPrefix(out, "export const APP_VERSION = '0.7.0';\n") {
		t.Errorf("SetVersion (JS) =\n%s", out)
	}
	if _, err := ReadVersion("const Version = \"1\""); err == nil {
		t.Error("a version that isn't x.y.z was accepted")
	}

	for _, tt := range []struct {
		cur   string
		minor bool
		want  string
	}{{"0.1.9", false, "0.1.10"}, {"0.6.15", true, "0.7.0"}, {"1.2.3", false, "1.2.4"}} {
		if got, err := NextVersion(tt.cur, tt.minor); err != nil || got != tt.want {
			t.Errorf("NextVersion(%s, %v) = %s, %v", tt.cur, tt.minor, got, err)
		}
	}
	if _, err := NextVersion("1.x.0", false); err == nil {
		t.Error("bad version accepted")
	}
}

const log = `# Changelog

Preamble.

## [0.1.10] — 2026-12-03 — Every command tested

Tests.

### Added

- **Command tests.**

## [0.1.9] — 2026-12-03 — Docs

Docs only.
`

func TestInsertNewEntry(t *testing.T) {
	changes, _ := ParseFragment("### Changed\n\n- **Releases.** No bump PR.\n")
	got, err := Insert(log, Entry{Version: "0.1.11", Date: "2026-12-04", Title: "Change files", Summary: "Release notes per PR.", Changes: changes})
	if err != nil {
		t.Fatal(err)
	}
	want := "# Changelog\n\nPreamble.\n\n## [0.1.11] — 2026-12-04 — Change files\n\nRelease notes per PR.\n\n### Changed\n\n- **Releases.** No bump PR.\n\n## [0.1.10]"
	if !strings.HasPrefix(got, want) {
		t.Errorf("Insert =\n%s", got)
	}

	got, _ = Insert("# Changelog\n", Entry{Version: "0.1.0", Date: "2026-12-01", Title: "First", Changes: changes})
	if got != "# Changelog\n\n## [0.1.0] — 2026-12-01 — First\n\n### Changed\n\n- **Releases.** No bump PR.\n" {
		t.Errorf("Insert into an empty changelog =\n%q", got)
	}
}

func TestInsertGrowsUnreleasedEntry(t *testing.T) {
	changes, _ := ParseFragment("### Fixed\n\n- **Help.** Fixed.\n\n### Added\n\n- **More tests.**\n")
	got, err := Insert(log, Entry{Version: "0.1.10", Title: "ignored", Changes: changes})
	if err != nil {
		t.Fatal(err)
	}
	want := "## [0.1.10] — 2026-12-03 — Every command tested\n\nTests.\n\n### Added\n\n- **Command tests.**\n- **More tests.**\n\n### Fixed\n\n- **Help.** Fixed.\n\n## [0.1.9]"
	if !strings.Contains(got, want) {
		t.Errorf("Insert =\n%s", got)
	}
	if strings.Count(got, "## [0.1.10]") != 1 || !strings.HasSuffix(got, "Docs only.\n") {
		t.Errorf("Insert =\n%s", got)
	}

	// The newest entry, last in the file.
	got, _ = Insert("## [0.2.0] — d — t\n\n### Added\n\n- a\n", Entry{Version: "0.2.0", Changes: changes})
	if got != "## [0.2.0] — d — t\n\n### Added\n\n- a\n- **More tests.**\n\n### Fixed\n\n- **Help.** Fixed.\n" {
		t.Errorf("Insert =\n%q", got)
	}
}

func TestTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Release: every command tested":         "Every command tested",
		"Release 0.1.10: Every command tested":  "Every command tested",
		"release v0.2.0 — Bookshelf":            "Bookshelf",
		"Change files instead of version bumps": "Change files instead of version bumps",
		"Release:":                              "",
	} {
		if got := Title(in); got != want {
			t.Errorf("Title(%q) = %q, want %q", in, got, want)
		}
	}
}

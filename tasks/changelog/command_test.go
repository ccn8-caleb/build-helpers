package changelog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh changelog commands end to end in a temporary
// project, with a fake git for tags and diffs.

// project writes a project at 0.1.10 with change files, and changes into
// it for the test.
func project(t *testing.T, env *clitest.Env, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(env.Dir(), "project")
	base := map[string]string{
		"internal/version/version.go": "package version\n\nconst Version = \"0.1.10\"\n",
		"CHANGELOG.md":                "# Changelog\n\n## [0.1.10] — 2026-12-03 — Tests\n\n### Added\n\n- **Command tests.**\n",
		"changes/README.md":           "How to write a change file.\n",
	}
	for k, v := range files {
		base[k] = v
	}
	for name, content := range base {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
	return dir
}

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

var releaseArgs = []string{"changelog", "release", "--version-file", "internal/version/version.go", "--date", "2026-12-04"}

func TestReleaseBumps(t *testing.T) {
	env := clitest.New(t)
	project(t, env, map[string]string{
		"changes/b-region.md": "### Fixed\n\n- **Region help.**\n",
		"changes/a-files.md":  "### Changed\n\n- **Change files.**\n",
	})
	env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list v0.1.10")

	r := env.Run(Command(), append(releaseArgs, "--title", "Release: change files", "--summary", "No more bump PRs.")...)
	env.Expect(r, 0)
	if r.Stdout != "0.1.11\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if v := read(t, "internal/version/version.go"); !strings.Contains(v, `const Version = "0.1.11"`) {
		t.Errorf("version file =\n%s", v)
	}
	want := "# Changelog\n\n## [0.1.11] — 2026-12-04 — Change files\n\nNo more bump PRs.\n\n### Changed\n\n- **Change files.**\n\n### Fixed\n\n- **Region help.**\n\n## [0.1.10]"
	if got := read(t, "CHANGELOG.md"); !strings.HasPrefix(got, want) {
		t.Errorf("CHANGELOG.md =\n%s", got)
	}
	left, _ := filepath.Glob("changes/*")
	if len(left) != 1 || left[0] != "changes/README.md" {
		t.Errorf("left in changes/: %v", left)
	}
}

func TestReleaseGrowsUnreleased(t *testing.T) {
	env := clitest.New(t)
	project(t, env, map[string]string{"changes/late.md": "### Added\n\n- **A late change.**\n"})
	env.On("git", clitest.Reply{}, "tag --list") // v0.1.10 isn't tagged

	r := env.Run(Command(), append(releaseArgs, "--minor")...)
	env.Expect(r, 0)
	if r.Stdout != "0.1.10\n" || !strings.Contains(r.Stderr, "--minor changes nothing") {
		t.Errorf("stdout %q, stderr:\n%s", r.Stdout, r.Stderr)
	}
	if got := read(t, "CHANGELOG.md"); !strings.Contains(got, "- **Command tests.**\n- **A late change.**\n") {
		t.Errorf("CHANGELOG.md =\n%s", got)
	}
	if v := read(t, "internal/version/version.go"); !strings.Contains(v, `"0.1.10"`) {
		t.Errorf("version changed:\n%s", v)
	}

	// Run again: nothing left to do.
	r = env.Run(Command(), releaseArgs...)
	env.Expect(r, 0)
	if !strings.Contains(r.Stderr, "nothing to do") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestReleaseMaintenance(t *testing.T) {
	env := clitest.New(t)
	project(t, env, nil)
	env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list v0.1.10")
	r := env.Run(Command(), append(releaseArgs, "--title", "Release: CI upkeep", "--allow-empty")...)
	env.Expect(r, 0)
	if r.Stdout != "0.1.11\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	want := "## [0.1.11] — 2026-12-04 — CI upkeep\n\n### Changed\n\n- **Maintenance release.** No user-facing changes"
	if got := read(t, "CHANGELOG.md"); !strings.Contains(got, want) {
		t.Errorf("CHANGELOG.md =\n%s", got)
	}

	// With change files, --allow-empty changes nothing.
	env = clitest.New(t)
	project(t, env, map[string]string{"changes/x.md": "### Added\n\n- **X.**\n"})
	env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list")
	env.Expect(env.Run(Command(), append(releaseArgs, "--title", "X", "--allow-empty")...), 0)
	if got := read(t, "CHANGELOG.md"); strings.Contains(got, "Maintenance") || !strings.Contains(got, "- **X.**") {
		t.Errorf("CHANGELOG.md =\n%s", got)
	}
}

func TestReleaseFromRef(t *testing.T) {
	env := clitest.New(t)
	project(t, env, map[string]string{
		"site/js/core/version.js": "export const APP_VERSION = '0.6.15';\n",
		"changes/shelf.md":        "### Added\n\n- **Bookshelf.**\n",
	})
	env.On("git", clitest.Reply{Stdout: "export const APP_VERSION = '0.6.15';\n"}, "show origin/master:site/js/core/version.js")

	r := env.Run(Command(), "changelog", "release", "--version-file", "site/js/core/version.js",
		"--released-ref", "origin/master", "--title", "Bookshelf", "--minor", "--date", "2026-12-04")
	env.Expect(r, 0)
	if r.Stdout != "0.7.0\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	env.MustNotCall("git", "tag")
}

func TestReleaseFailures(t *testing.T) {
	env := clitest.New(t)
	project(t, env, nil)
	env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list")
	r := env.Run(Command(), append(releaseArgs, "--title", "x")...)
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "nothing to release") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env = clitest.New(t)
	project(t, env, map[string]string{"changes/x.md": "### Added\n\n- x\n"})
	env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list")
	env.Expect(env.Run(Command(), releaseArgs...), 2) // a new release needs a title
	if v := read(t, "internal/version/version.go"); !strings.Contains(v, `"0.1.10"`) {
		t.Error("version changed on a failed run")
	}

	env = clitest.New(t)
	project(t, env, map[string]string{"changes/x.md": "Just text\n"})
	env.On("git", clitest.Reply{Stdout: "v0.1.10\n"})
	env.Expect(env.Run(Command(), append(releaseArgs, "--title", "x")...), 1)

	env = clitest.New(t)
	project(t, env, map[string]string{"changes/x.md": "### Added\n\n- x\n"})
	env.On("git", clitest.Reply{Exit: 128, Stderr: "fatal: not a git repository\n"})
	env.Expect(env.Run(Command(), append(releaseArgs, "--title", "x")...), 1)
	env.Expect(env.Run(Command(), "changelog", "release", "--version-file", "missing.go"), 1)
	env.Expect(env.Run(Command(), "changelog", "release"), 2)
}

func TestCheck(t *testing.T) {
	env := clitest.New(t)
	project(t, env, map[string]string{"changes/x.md": "### Added\n\n- x\n"})
	env.On("git", clitest.Reply{Stdout: "changes/x.md\n"}, "diff --name-only --diff-filter=AM origin/development...HEAD -- changes")

	r := env.Run(Command(), "changelog", "check", "--base", "origin/development")
	env.Expect(r, 0)
	if !strings.Contains(r.Stderr, "1 change file(s) in changes, all valid") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env = clitest.New(t)
	project(t, env, nil)
	env.On("git", clitest.Reply{Stdout: "changes/README.md\n"}, "diff")
	r = env.Run(Command(), "changelog", "check", "--base", "origin/development")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no change file: add one under changes/") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "changelog", "check"), 0) // no --base: only the format

	env = clitest.New(t)
	project(t, env, map[string]string{"changes/bad.md": "### Improved\n- x\n"})
	r = env.Run(Command(), "changelog", "check")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "changes/bad.md: line 1") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env = clitest.New(t)
	project(t, env, nil)
	env.On("git", clitest.Reply{Exit: 128})
	env.Expect(env.Run(Command(), "changelog", "check", "--base", "nope"), 1)
}

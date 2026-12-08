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

// modules adds three units to the project: net (released at 0.1.2, with a
// change file), eks (a first release at 0.1.0, no changelog yet, with a
// change file) and iam (released, nothing to release).
func modules(t *testing.T, env *clitest.Env, extra map[string]string) string {
	t.Helper()
	files := map[string]string{
		"modules/aws/net/VERSION":        "0.1.2\n",
		"modules/aws/net/CHANGELOG.md":   "# Changelog\n\n## [0.1.2] — 2026-12-01 — Subnets\n\n### Added\n\n- **Subnets.**\n",
		"modules/aws/net/changes/nat.md": "### Added\n\n- **NAT gateway.**\n",
		"modules/aws/eks/VERSION":        "0.1.0\n",
		"modules/aws/eks/changes/new.md": "### Added\n\n- **The module.**\n",
		"modules/aws/iam/VERSION":        "0.2.0\n",
		"modules/aws/iam/CHANGELOG.md":   "# Changelog\n\n## [0.2.0] — 2026-12-01 — Roles\n\n### Added\n\n- **Roles.**\n",
		"modules/aws/README.md":          "Not a unit.\n",
		"modules/aws/notes/plan.md":      "No VERSION: not a unit.\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	return project(t, env, files)
}

func TestReleaseUnits(t *testing.T) {
	env := clitest.New(t)
	modules(t, env, nil)
	env.On("git", clitest.Reply{Stdout: "modules/aws/net/v0.1.2\n"}, "tag --list modules/aws/net/v0.1.2")
	env.On("git", clitest.Reply{}, "tag --list modules/aws/eks/v0.1.0")

	r := env.Run(Command(), "changelog", "release", "--units", "modules/*/*", "--date", "2026-12-09", "--title", "Release: NAT and EKS")
	env.Expect(r, 0)
	if r.Stdout != "modules/aws/eks 0.1.0\nmodules/aws/net 0.1.3\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if v := read(t, "modules/aws/net/VERSION"); v != "0.1.3\n" {
		t.Errorf("net VERSION = %q", v)
	}
	if got := read(t, "modules/aws/net/CHANGELOG.md"); !strings.HasPrefix(got, "# Changelog\n\n## [0.1.3] — 2026-12-09 — NAT and EKS\n\n### Added\n\n- **NAT gateway.**\n\n## [0.1.2]") {
		t.Errorf("net CHANGELOG.md =\n%s", got)
	}
	// A first release: the version stays, and the changelog is created.
	if v := read(t, "modules/aws/eks/VERSION"); v != "0.1.0\n" {
		t.Errorf("eks VERSION = %q", v)
	}
	if got := read(t, "modules/aws/eks/CHANGELOG.md"); got != "# Changelog\n\n## [0.1.0] — 2026-12-09 — NAT and EKS\n\n### Added\n\n- **The module.**\n" {
		t.Errorf("eks CHANGELOG.md =\n%q", got)
	}
	// Nothing to release in iam: not even looked up.
	env.MustNotCall("git", "modules/aws/iam")
	if left, _ := filepath.Glob("modules/aws/*/changes/*.md"); len(left) != 0 {
		t.Errorf("change files left: %v", left)
	}

	// Run again: nothing left to release, and that's not a failure.
	r = env.Run(Command(), "changelog", "release", "--units", "modules/*/*", "--title", "Again")
	env.Expect(r, 0)
	if r.Stdout != "" || !strings.Contains(r.Stderr, "no unit has change files: nothing to release") {
		t.Errorf("second run: %q / %q", r.Stdout, r.Stderr)
	}
}

func TestReleaseUnitsUsage(t *testing.T) {
	env := clitest.New(t)
	modules(t, env, nil)
	env.On("git", clitest.Reply{})
	for _, args := range [][]string{
		{"--units", "modules/*/*", "--allow-empty", "--title", "x"},
		{"--units", "modules/*/*", "--version-file", "VERSION"},
		{"--units", "modules/*/*", "--tag-prefix", "x/"},
		{"--title", "no version file or units"},
		{"--units", "modules/*/*"}, // eks's first release needs a title
	} {
		env.Expect(env.Run(Command(), append([]string{"changelog", "release"}, args...)...), 2)
	}
	r := env.Run(Command(), "changelog", "release", "--units", "nothing/*", "--title", "x")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, `--units "nothing/*": no directory with a VERSION file`) {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "changelog", "release", "--units", "[", "--title", "x"), 1)
}

func TestVersionFile(t *testing.T) {
	for _, src := range []string{"0.4.2", "0.4.2\n", "  0.4.2\r\n"} {
		v, err := ReadVersion(src)
		if err != nil || v != "0.4.2" {
			t.Errorf("ReadVersion(%q) = %q, %v", src, v, err)
		}
		if got, _ := SetVersion(src, "0.4.3"); got != strings.Replace(src, "0.4.2", "0.4.3", 1) {
			t.Errorf("SetVersion(%q) = %q", src, got)
		}
	}
	for _, src := range []string{"0.4.2 beta\n", "v0.4.2\n", "0.4.2\n0.4.3\n"} {
		if _, err := ReadVersion(src); err == nil {
			t.Errorf("ReadVersion(%q): no error", src)
		}
	}
}

func TestCheckUnits(t *testing.T) {
	diff := "modules/aws/net/main.tf\nmodules/aws/eks/changes/new.md\nmodules/aws/eks/VERSION\nmodules/aws/iam/variables.tf\nkubernetes/apps/x.yaml\n"
	setup := func() *clitest.Env {
		env := clitest.New(t)
		modules(t, env, nil)
		env.On("git", clitest.Reply{Stdout: "modules/aws/net/changes/nat.md\n"}, "-- modules/aws/net/changes")
		env.On("git", clitest.Reply{}, "-- modules/aws/iam/changes")
		env.On("git", clitest.Reply{Stdout: diff}, "diff --name-only origin/development...HEAD")
		return env
	}

	// net changed and has a change file; iam changed and has none; eks only
	// got a change file; kubernetes/ isn't a unit.
	env := setup()
	r := env.Run(Command(), "changelog", "check", "--base", "origin/development", "--units", "modules/*/*")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no change file for 1 changed unit(s): add one under each of\n  modules/aws/iam/changes/") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustNotCall("git", "-- modules/aws/eks/changes")

	// Without --base, only the format: 2 change files in 3 units.
	r = env.Run(Command(), "changelog", "check", "--units", "modules/*/*")
	env.Expect(r, 0)
	if !strings.Contains(r.Stderr, "2 change file(s) in 3 unit(s), all valid") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env = clitest.New(t)
	modules(t, env, map[string]string{"modules/aws/iam/changes/bad.md": "- no heading\n"})
	env.Expect(env.Run(Command(), "changelog", "check", "--units", "modules/*/*"), 1)

	env = clitest.New(t)
	modules(t, env, nil)
	env.On("git", clitest.Reply{Exit: 128})
	env.Expect(env.Run(Command(), "changelog", "check", "--base", "nope", "--units", "modules/*/*"), 1)
	env.Expect(env.Run(Command(), "changelog", "check", "--units", "modules/*/*", "--dir", "x"), 2)
	env.Expect(env.Run(Command(), "changelog", "check", "--units", "none/*"), 1)

	env = clitest.New(t)
	modules(t, env, nil)
	env.On("git", clitest.Reply{Stdout: "modules/aws/iam/main.tf\n"}, "diff --name-only origin/development...HEAD")
	env.On("git", clitest.Reply{Exit: 128}, "--diff-filter")
	env.Expect(env.Run(Command(), "changelog", "check", "--base", "origin/development", "--units", "modules/*/*"), 1)
}

const commit = "0123456789abcdef0123456789abcdef01234567"

func TestTag(t *testing.T) {
	env := clitest.New(t)
	project(t, env, map[string]string{"internal/version/version.go": "package version\n\nconst Version = \"0.1.10\"\n\nconst Stage = \"alpha\"\n"})
	env.On("git", clitest.Reply{Stdout: commit + "\n"}, "rev-parse --verify")
	env.On("git", clitest.Reply{}, "ls-remote")
	env.On("git", clitest.Reply{}, "tag --list v0.1.10")
	env.On("git", clitest.Reply{}) // tag -a, push

	// --check: a new release, nothing tagged.
	r := env.Run(Command(), "changelog", "tag", "--check", "--version-file", "internal/version/version.go")
	env.Expect(r, 0)
	if !strings.Contains(r.Stderr, "v0.1.10 is a new release") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustNotCall("git", "tag -a")

	r = env.Run(Command(), "changelog", "tag", "HEAD", "--version-file", "internal/version/version.go", "--name", "bh")
	env.Expect(r, 0)
	env.MustCall("git", "ls-remote origin refs/tags/v0.1.10 refs/tags/v0.1.10^{}")
	env.MustCall("git", "tag -a v0.1.10 "+commit+" -m bh 0.1.10 alpha: Tests -m Release notes: CHANGELOG.md at v0.1.10.")
	env.MustCall("git", "push origin refs/tags/v0.1.10")
	if !strings.Contains(r.Stderr, "tagged 0123456 as v0.1.10 and pushed it") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestTagExisting(t *testing.T) {
	// Already tagged on this commit: nothing to do, as a re-run.
	env := clitest.New(t)
	project(t, env, nil)
	env.On("git", clitest.Reply{Stdout: commit + "\n"}, "rev-parse --verify")
	env.On("git", clitest.Reply{Stdout: "aaaa\trefs/tags/v0.1.10\n" + commit + "\trefs/tags/v0.1.10^{}\n"}, "ls-remote")
	r := env.Run(Command(), "changelog", "tag", "--version-file", "internal/version/version.go")
	env.Expect(r, 0)
	if !strings.Contains(r.Stderr, "v0.1.10 already tags 0123456; nothing to do") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustNotCall("git", "push")

	// Tagged on another commit: the version gate fails, even with --check.
	env = clitest.New(t)
	project(t, env, nil)
	env.On("git", clitest.Reply{Stdout: commit + "\n"}, "rev-parse --verify")
	env.On("git", clitest.Reply{Stdout: "fedcba9876543210\trefs/tags/v0.1.10\n"}, "ls-remote")
	r = env.Run(Command(), "changelog", "tag", "--check", "--version-file", "internal/version/version.go")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "v0.1.10 was already released on fedcba9") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestTagUnits(t *testing.T) {
	env := clitest.New(t)
	modules(t, env, map[string]string{
		"modules/aws/net/VERSION":      "0.1.3\n",
		"modules/aws/net/CHANGELOG.md": "# Changelog\n\n## [0.1.3] — 2026-12-09 — NAT\n\n### Added\n\n- **NAT.**\n",
	})
	env.On("git", clitest.Reply{Stdout: commit + "\n"}, "rev-parse --verify")
	env.On("git", clitest.Reply{Stdout: "1111111111\trefs/tags/modules/aws/iam/v0.2.0\n"}, "ls-remote origin refs/tags/modules/aws/iam/")
	env.On("git", clitest.Reply{}) // other ls-remote, tag --list, tag -a, push

	// eks has no changelog entry yet: nothing is tagged.
	r := env.Run(Command(), "changelog", "tag", commit, "--units", "modules/*/*")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "modules/aws/eks/CHANGELOG.md") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustNotCall("git", "push")

	if err := os.WriteFile("modules/aws/eks/CHANGELOG.md", []byte("# Changelog\n\n## [0.1.0] — 2026-12-09 — EKS\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = env.Run(Command(), "changelog", "tag", commit, "--units", "modules/*/*")
	env.Expect(r, 0)
	env.MustCall("git", "tag -a modules/aws/eks/v0.1.0 "+commit+" -m modules/aws/eks 0.1.0: EKS -m Release notes: modules/aws/eks/CHANGELOG.md at modules/aws/eks/v0.1.0.")
	env.MustCall("git", "push origin refs/tags/modules/aws/net/v0.1.3")
	env.MustNotCall("git", "tag -a modules/aws/iam")
	if !strings.Contains(r.Stderr, "modules/aws/iam: 0.2.0 is already released") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestTagFailures(t *testing.T) {
	versionFile := []string{"--version-file", "internal/version/version.go"}
	run := func(rules func(env *clitest.Env), files map[string]string, args ...string) clitest.Result {
		env := clitest.New(t)
		project(t, env, files)
		rules(env)
		return env.Run(Command(), append([]string{"changelog", "tag"}, args...)...)
	}
	resolves := func(env *clitest.Env) { env.On("git", clitest.Reply{Stdout: commit + "\n"}, "rev-parse --verify") }

	// No such commit.
	r := run(func(env *clitest.Env) { env.On("git", clitest.Reply{Exit: 128}) }, nil, append([]string{"nope"}, versionFile...)...)
	if r.Code != 1 {
		t.Errorf("bad commit: exit %d", r.Code)
	}
	// A local tag on another commit is never moved.
	r = run(func(env *clitest.Env) {
		resolves(env)
		env.On("git", clitest.Reply{}, "ls-remote")
		env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list")
		env.On("git", clitest.Reply{Stdout: "9999999999\n"}, "rev-parse v0.1.10^{commit}")
	}, nil, versionFile...)
	if r.Code != 1 || !strings.Contains(r.Stderr, "a local tag v0.1.10 points at 9999999") {
		t.Errorf("local tag elsewhere: %d\n%s", r.Code, r.Stderr)
	}
	// A local tag on this commit is pushed as it is.
	r = run(func(env *clitest.Env) {
		resolves(env)
		env.On("git", clitest.Reply{}, "ls-remote")
		env.On("git", clitest.Reply{Stdout: "v0.1.10\n"}, "tag --list")
		env.On("git", clitest.Reply{Stdout: commit + "\n"}, "rev-parse v0.1.10^{commit}")
		env.On("git", clitest.Reply{}) // push
	}, nil, versionFile...)
	if r.Code != 0 {
		t.Errorf("local tag here: %d\n%s", r.Code, r.Stderr)
	}
	// Git failures name what failed.
	for match, want := range map[string]string{
		"ls-remote":  "looking up v0.1.10 on origin",
		"tag --list": "listing git tags",
		"tag -a":     "creating v0.1.10",
		"push":       "pushing v0.1.10",
	} {
		r = run(func(env *clitest.Env) {
			resolves(env)
			env.On("git", clitest.Reply{Exit: 1}, match)
			env.On("git", clitest.Reply{})
		}, nil, versionFile...)
		if r.Code != 1 || !strings.Contains(r.Stderr, want) {
			t.Errorf("%s failing: %d\n%s", match, r.Code, r.Stderr)
		}
	}
	// Unreadable version file and changelog.
	r = run(resolves, nil, "--version-file", "missing.go")
	if r.Code != 1 {
		t.Errorf("missing version file: %d", r.Code)
	}
	r = run(resolves, map[string]string{"internal/version/version.go": "package version\n"}, versionFile...)
	if r.Code != 1 {
		t.Errorf("no version in file: %d", r.Code)
	}
	r = run(func(env *clitest.Env) { resolves(env); env.On("git", clitest.Reply{}) }, nil,
		append(versionFile, "--changelog", "missing.md")...)
	if r.Code != 1 || !strings.Contains(r.Stderr, "changelog") {
		t.Errorf("missing changelog: %d\n%s", r.Code, r.Stderr)
	}
	r = run(resolves, nil)
	if r.Code != 2 {
		t.Errorf("no version file: %d", r.Code)
	}
}

package static

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh static commands end to end.

func TestStampCommand(t *testing.T) {
	dir := site(t)
	env := clitest.New(t)
	r := env.Run(Command(), "static", "stamp", dir, "abc123", "-x", "dict", "--version-ext", "js,css")
	env.Expect(r, 0)
	if !strings.HasPrefix(r.Stdout, "stamped 1.2.3+abc123: ") {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if sw := read(t, dir, "sw.js"); !strings.Contains(sw, "const VERSION = 'abc123';") || strings.Contains(sw, "dict/") {
		t.Errorf("sw.js =\n%s", sw)
	}

	env.Expect(env.Run(Command(), "web", "stamp", site(t), "bad build"), 2)
	noSW := site(t)
	os.Remove(filepath.Join(noSW, "sw.js"))
	env.Expect(env.Run(Command(), "static", "stamp", noSW, "abc123"), 1)
	env.Expect(env.Run(Command(), "static", "stamp", dir), 2)
}

func TestStampCompletion(t *testing.T) {
	env := clitest.New(t)
	if r := env.Run(Command(), "__complete", "static", "stamp", ""); !strings.HasSuffix(strings.TrimSpace(r.Stdout), ":16") {
		t.Errorf("SITE_DIR should complete directories: %q", r.Stdout)
	}
	if r := env.Run(Command(), "__complete", "static", "stamp", "site", ""); !strings.HasSuffix(strings.TrimSpace(r.Stdout), ":4") {
		t.Errorf("BUILD should complete nothing: %q", r.Stdout)
	}
}

func TestVersionCheckCommand(t *testing.T) {
	env := clitest.New(t)
	vf := filepath.Join(env.Dir(), "version.js")
	cl := filepath.Join(env.Dir(), "CHANGELOG.md")
	os.WriteFile(vf, []byte("export const APP_VERSION = '0.3.0';\n"), 0o644)
	os.WriteFile(cl, []byte("## [0.3.0] — 2026-12-03 — Bookshelf\n"), 0o644)

	r := env.Run(Command(), "static", "version-check", "--version-file", vf, "--changelog", cl)
	env.Expect(r, 0)
	if r.Stdout != "0.3.0\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	os.WriteFile(cl, []byte("## [0.2.9] — 2026-12-01 — Older\n"), 0o644)
	env.Expect(env.Run(Command(), "static", "version-check", "--version-file", vf, "--changelog", cl), 1)
	env.Expect(env.Run(Command(), "static", "version-check", "--version-file", vf, "--changelog", cl+".missing"), 1)
}

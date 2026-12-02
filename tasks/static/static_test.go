package static

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// site writes a minimal app shaped like the concatn8 PWAs.
func site(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"index.html": "<!doctype html>\n<html>\n<head>\n  <meta charset=\"UTF-8\">\n" +
			"  <link rel=\"manifest\" href=\"manifest.webmanifest\">\n" +
			"  <link rel=\"stylesheet\" href=\"css/base.css\">\n" +
			"  <script type=\"module\" src=\"js/app.js\"></script>\n</head>\n</html>\n",
		"manifest.webmanifest": "{}\n",
		"css/base.css":         "body{}\n",
		"js/app.js":            "import { APP_VERSION } from './core/version.js';\nimport \"../js/core/util.js\";\nconst m = await import('./core/util.js');\n",
		"js/core/util.js":      "export const x = 1;\n",
		"js/core/version.js": "export const APP_VERSION = '1.2.3';\n" +
			"export const BUILD = 'dev';\nexport const BUILD_DATE = '';\n",
		"sw.js":          "const VERSION = 'dev';\nconst PRECACHE = [];\n",
		"CNAME":          "example.com\n",
		"dict/big.json":  "{}\n",
		"data/list.json": "[]\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStamp(t *testing.T) {
	dir := site(t)
	res, err := Stamp(dir, StampOptions{
		Build:       "abc123",
		Exclude:     []string{"dict"},
		VersionExts: []string{"js", "css", "webmanifest", "json"},
		Now:         time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.AppVersion != "1.2.3" || res.Precached != 7 {
		t.Errorf("result = %+v", res)
	}

	page := read(t, dir, "index.html")
	for _, want := range []string{
		`href="manifest.webmanifest?v=abc123"`,
		`href="css/base.css?v=abc123"`,
		`src="js/app.js?v=abc123"`,
		"  <meta charset=\"UTF-8\">\n  <meta name=\"app-version\" content=\"1.2.3+abc123\">\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html lacks %q:\n%s", want, page)
		}
	}
	app := read(t, dir, "js/app.js")
	if !strings.Contains(app, `'./core/version.js?v=abc123'`) || !strings.Contains(app, `"../js/core/util.js?v=abc123"`) || !strings.Contains(app, `import('./core/util.js?v=abc123')`) {
		t.Errorf("imports not versioned:\n%s", app)
	}
	ver := read(t, dir, "js/core/version.js")
	if !strings.Contains(ver, "BUILD = 'abc123';") || !strings.Contains(ver, "BUILD_DATE = '2026-12-01';") {
		t.Errorf("version.js not stamped:\n%s", ver)
	}
	wantSW := "const VERSION = 'abc123';\nconst PRECACHE = [" +
		`"css/base.css?v=abc123","data/list.json?v=abc123","index.html","js/app.js?v=abc123",` +
		`"js/core/util.js?v=abc123","js/core/version.js?v=abc123","manifest.webmanifest?v=abc123"];` + "\n"
	if got := read(t, dir, "sw.js"); got != wantSW {
		t.Errorf("sw.js =\n%s\nwant\n%s", got, wantSW)
	}
}

func TestStampFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		file, body, build string
	}{
		"bad build":        {build: "a b"},
		"no BUILD line":    {file: "js/core/version.js", body: "export const APP_VERSION = '1.0.0';\n"},
		"no APP_VERSION":   {file: "js/core/version.js", body: "export const BUILD = 'dev';\n"},
		"no charset":       {file: "index.html", body: "<html></html>\n"},
		"sw not stampable": {file: "sw.js", body: "const VERSION = '1';\n"},
		"control":          {}, // the unchanged site stamps cleanly
	} {
		t.Run(name, func(t *testing.T) {
			dir := site(t)
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(tc.file)), []byte(tc.body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			build := tc.build
			if build == "" {
				build = "b1"
			}
			_, err := Stamp(dir, StampOptions{Build: build})
			if (err == nil) != (name == "control") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestCheckVersion(t *testing.T) {
	dir := t.TempDir()
	vf := filepath.Join(dir, "version.js")
	cl := filepath.Join(dir, "CHANGELOG.md")
	os.WriteFile(vf, []byte("export const APP_VERSION = '0.2.10';\n"), 0o644)

	os.WriteFile(cl, []byte("# Changelog\n\n## [0.2.10] — 2026-12-01 — Shared web core\n"), 0o644)
	if v, err := CheckVersion(vf, cl); err != nil || v != "0.2.10" {
		t.Errorf("CheckVersion = %q, %v", v, err)
	}

	// 0.2.1 must not count as an entry for 0.2.10, nor the other way round.
	os.WriteFile(cl, []byte("# Changelog\n\n## [0.2.1] — 2026-11-30 — Older\n"), 0o644)
	if _, err := CheckVersion(vf, cl); err == nil {
		t.Error("missing entry was accepted")
	}
}

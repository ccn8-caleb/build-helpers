package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yuin/goldmark/parser"

	"github.com/ccn8-caleb/build-helpers/internal/app"
)

func newTestSite(t *testing.T) *site {
	t.Helper()
	return newSite("../../docs", app.NewRoot())
}

func get(s *site, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

var (
	linkRE = regexp.MustCompile(`(?:href|src)="([^"]+)"`)
	idRE   = regexp.MustCompile(`id="([^"]+)"`)
)

// TestLiveServerServesEverything checks every page and reference page
// renders on the dev server, with live reload switched on.
func TestLiveServerServesEverything(t *testing.T) {
	s := newTestSite(t)
	all, _, err := s.contents()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 10 {
		t.Fatalf("only %d pages found", len(all))
	}
	for _, c := range all {
		rec := get(s, c.URL)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d", c.URL, rec.Code)
		} else if !strings.Contains(rec.Body.String(), `fetch("/_reload"`) {
			t.Errorf("GET %s: live reload missing on the dev server", c.URL)
		}
	}
	// Without the trailing slash, redirect like a static host would.
	if rec := get(s, "/helpers/terraform"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/helpers/terraform/" {
		t.Errorf("GET /helpers/terraform: %d -> %q, want 301 -> /helpers/terraform/", rec.Code, rec.Header().Get("Location"))
	}
}

// TestExportLinks exports the site and checks it the way a static host
// serves it: every internal href/src on every page must be an existing
// file (no redirects), and every #anchor must exist on its target page.
func TestExportLinks(t *testing.T) {
	s := newTestSite(t)
	out := t.TempDir()
	n, err := s.export(out, "docs.example.com")
	if err != nil {
		t.Fatal(err)
	}

	files := map[string]string{} // site URL path of each HTML file -> contents
	err = filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(out, p)
		files["/"+filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != n+1 { // + 404.html
		t.Errorf("exported %d HTML files, want %d pages + 404.html", len(files), n)
	}

	checked := 0
	for file, body := range files {
		if strings.Contains(body, `fetch("/_reload"`) {
			t.Errorf("%s: exported page still has dev-server live reload", file)
		}
		base, _ := url.Parse(strings.TrimSuffix(file, "index.html"))
		for _, m := range linkRE.FindAllStringSubmatch(body, -1) {
			ref, err := url.Parse(m[1])
			if err != nil {
				t.Errorf("%s: bad link %q: %v", file, m[1], err)
				continue
			}
			if ref.Scheme != "" || ref.Host != "" {
				continue // external
			}
			target := base.ResolveReference(ref)
			p := target.Path
			if strings.HasSuffix(p, "/") {
				p += "index.html"
			}
			checked++
			if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(p))); err != nil {
				t.Errorf("%s: link %q -> %s is not a file in the export", file, m[1], p)
				continue
			}
			if frag := target.Fragment; frag != "" && !hasID(files[p], frag) {
				t.Errorf("%s: link %q -> anchor #%s not found in %s", file, m[1], frag, p)
			}
		}
	}
	if checked < 100 {
		t.Errorf("only %d links checked; is the link pattern still right?", checked)
	}

	for _, f := range []string{"index.html", "404.html", ".nojekyll", "CNAME", "_assets/site.css",
		"_assets/inter-LICENSE.txt", "helpers/terraform/index.html", "reference/bh/terraform/plan-summary/index.html"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("export is missing %s", f)
		}
	}
	if cname, _ := os.ReadFile(filepath.Join(out, "CNAME")); string(cname) != "docs.example.com\n" {
		t.Errorf("CNAME = %q", cname)
	}
	if _, err := s.export(out, ""); err == nil {
		t.Error("exporting into a non-empty directory should fail")
	}
}

func hasID(body, id string) bool {
	for _, m := range idRE.FindAllStringSubmatch(body, -1) {
		if m[1] == id {
			return true
		}
	}
	return false
}

func TestEveryCommandHasReference(t *testing.T) {
	s := newTestSite(t)
	var paths []string
	for _, c := range commands(s.root) {
		paths = append(paths, c.CommandPath())
	}
	for _, want := range []string{
		"bh", "bh github comment", "bh terraform plan-summary",
		"bh kubernetes rollout-wait", "bh completion zsh",
	} {
		found := false
		for _, p := range paths {
			found = found || p == want
		}
		if !found {
			t.Errorf("reference is missing %q (have %v)", want, paths)
		}
	}
	for _, p := range paths {
		if strings.Contains(p, "__complete") || p == "bh help" {
			t.Errorf("reference should skip %q", p)
		}
	}

	body := get(s, "/reference/bh/terraform/plan-summary/").Body.String()
	for _, want := range []string{"--deny-destroy", "-p, --plan string", "Examples"} {
		if !strings.Contains(body, want) {
			t.Errorf("plan-summary reference missing %q", want)
		}
	}
	if body := get(s, "/reference/bh/terraform/").Body.String(); !strings.Contains(body, "<code>tf</code>") {
		t.Error("terraform group reference should list its alias")
	}
}

func TestMarkdownLinkRewrite(t *testing.T) {
	s := newTestSite(t)
	render := func(pageDir, src string) string {
		ctx := parser.NewContext()
		ctx.Set(pageDirKey, pageDir)
		var out strings.Builder
		if err := s.md.Convert([]byte(src), &out, parser.WithContext(ctx)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for _, tc := range []struct{ dir, src, want string }{
		{"helpers", "[x](github.md#job-summary)", `href="/helpers/github/#job-summary"`},
		{"helpers", "[x](../guides/x.md)", `href="/guides/x/"`},
		{"helpers", "[x](../index.md#exit-codes)", `href="/#exit-codes"`},
		{"helpers", "[x](index.md)", `href="/helpers/"`},
		{".", "[x](helpers/terraform.md)", `href="/helpers/terraform/"`},
		{".", "![d](img/diagram.png)", `src="/img/diagram.png"`},
		{"helpers", "[x](https://e.com/x.md)", `href="https://e.com/x.md"`},
		{"helpers", "[x](/reference/bh/)", `href="/reference/bh/"`},
		{"helpers", "[x](#local)", `href="#local"`},
	} {
		if got := render(tc.dir, tc.src); !strings.Contains(got, tc.want) {
			t.Errorf("in %s/, %s rendered %q, want %s", tc.dir, tc.src, got, tc.want)
		}
	}
}

func TestNotFound(t *testing.T) {
	s := newTestSite(t)
	for _, u := range []string{"/nope/", "/reference/bh/nope/", "/../go.mod"} {
		if rec := get(s, u); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", u, rec.Code)
		}
	}
}

func TestGoFingerprintWatchesSources(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module x\n")
	write("cmd/docs/site.go", "package main\n")
	write("cmd/docs/layout.html", "<p>")
	write("docs/index.md", "# x\n")

	base := goFingerprint(root)
	for _, tc := range []struct {
		rel     string
		changes bool
	}{
		{"cmd/docs/site.go", true},     // nested "docs" dir is source, not content
		{"cmd/docs/layout.html", true}, // embedded template
		{"cmd/docs/assets/site.css", true},
		{"tasks/new/new.go", true}, // new file
		{"docs/index.md", false},   // content is read live, no rebuild
		{"docs/extra.go", false},
		{"bin/bh.go", false},
	} {
		write(tc.rel, "changed "+tc.rel)
		got := goFingerprint(root)
		if (got != base) != tc.changes {
			t.Errorf("writing %s: fingerprint changed=%v, want %v", tc.rel, got != base, tc.changes)
		}
		base = got
	}
}

func TestAssets(t *testing.T) {
	s := newTestSite(t)
	for _, tc := range []struct{ path, contentType string }{
		{"/_assets/site.css", "text/css"},
		{"/_assets/badge.svg", "image/svg+xml"},
		{"/_assets/inter-latin.woff2", "font/woff2"},
		{"/_assets/inter-LICENSE.txt", "text/plain"},
	} {
		rec := get(s, tc.path)
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), tc.contentType) {
			t.Errorf("GET %s: status %d, type %q", tc.path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

// Help text is written for the terminal, so the reference must show it as
// typed: <placeholders> were once dropped as raw HTML, and a__b pairs could
// turn into bold (the tag-name page checks both underscores survive).
func TestReferenceShowsHelpTextAsTyped(t *testing.T) {
	s := newTestSite(t)
	for _, c := range commands(s.root) {
		body := get(s, refURL(c)).Body.String()
		if strings.Contains(body, "raw HTML omitted") {
			t.Errorf("%s: part of the help text was dropped as HTML", refURL(c))
		}
	}
	for path, want := range map[string][]string{
		"/reference/bh/release/deploy/":          {"deploy &lt;registry&gt;/&lt;name&gt;:&lt;tag&gt; to the service"},
		"/reference/bh/docker/tag-name/":         {"&lt;branch-slug&gt;__&lt;sha8&gt;[-dirty][-&lt;build&gt;]", "feature-login__1a2b3c4d-42"},
		"/reference/bh/":                         {"Run 'bh completion &lt;shell&gt; --help'"},
		"/reference/bh/kubernetes/rollout-wait/": {"<code>kubectl rollout status</code>"},
		// Cobra's completion help: tab-indented commands and #### headings.
		"/reference/bh/completion/zsh/": {`bh completion zsh &gt; &quot;${fpath[1]}/_bh&quot;`, "<h4"},
	} {
		body := get(s, path).Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: missing %q", path, w)
			}
		}
	}
}

func TestEscapeProse(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"deploy <registry>/<name>", `deploy \<registry\>/\<name\>`},
		{"CI_REGISTRY_*", `CI\_REGISTRY\_\*`},
		{"run `terraform fmt -check` on <dir>", "run `terraform fmt -check` on \\<dir\\>"},
		{"a ` unmatched <x>", "a ` unmatched \\<x\\>"},
		{`"## [x.y.z]" & more`, `"## \[x.y.z\]" \& more`},
		{"plain text, nothing to do", "plain text, nothing to do"},
	} {
		if got := escapeProse(tc.in); got != tc.want {
			t.Errorf("escapeProse(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

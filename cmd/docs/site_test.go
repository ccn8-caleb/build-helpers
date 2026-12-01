package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/concatn8/build-helpers/internal/app"
)

func newTestSite(t *testing.T) *site {
	t.Helper()
	return newSite("../../docs", app.NewRoot("test"))
}

func get(s *site, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

var (
	hrefRE = regexp.MustCompile(`href="([^"]+)"`)
	idRE   = regexp.MustCompile(`id="([^"]+)"`)
)

// TestSiteLinks renders every page and reference page, then checks that
// every internal link and #anchor on the site resolves.
func TestSiteLinks(t *testing.T) {
	s := newTestSite(t)
	pages, err := s.pages()
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) == 0 {
		t.Fatal("no pages found in docs/")
	}

	var urls []string
	for _, p := range pages {
		urls = append(urls, p.URL)
	}
	for _, c := range commands(s.root) {
		urls = append(urls, refURL(c))
	}

	bodies := map[string]string{}
	for _, u := range urls {
		rec := get(s, u)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d", u, rec.Code)
			continue
		}
		bodies[u] = rec.Body.String()
	}

	for from, body := range bodies {
		base, _ := url.Parse(from)
		for _, m := range hrefRE.FindAllStringSubmatch(body, -1) {
			ref, err := url.Parse(m[1])
			if err != nil {
				t.Errorf("%s: bad link %q: %v", from, m[1], err)
				continue
			}
			if ref.Scheme != "" || ref.Host != "" {
				continue // external
			}
			target := base.ResolveReference(ref)
			page := target.Path
			targetBody, ok := bodies[page]
			if !ok {
				rec := get(s, page)
				if rec.Code == http.StatusOK && target.Fragment == "" {
					continue // an asset: stylesheet, font, image
				}
				if rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusFound {
					page = rec.Header().Get("Location")
					targetBody, ok = bodies[page]
				}
				if !ok {
					t.Errorf("%s: link %q -> %s does not resolve (status %d)", from, m[1], target.Path, rec.Code)
					continue
				}
			}
			if frag := target.Fragment; frag != "" && !hasID(targetBody, frag) {
				t.Errorf("%s: link %q -> anchor #%s not found on %s", from, m[1], frag, page)
			}
		}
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
		"ci", "ci github comment", "ci terraform plan-summary",
		"ci kubernetes rollout-wait", "ci completion zsh",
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
		if strings.Contains(p, "__complete") || p == "ci help" {
			t.Errorf("reference should skip %q", p)
		}
	}

	body := get(s, "/reference/ci/terraform/plan-summary").Body.String()
	for _, want := range []string{"--deny-destroy", "-p, --plan string", "Examples"} {
		if !strings.Contains(body, want) {
			t.Errorf("plan-summary reference missing %q", want)
		}
	}
	if body := get(s, "/reference/ci/terraform").Body.String(); !strings.Contains(body, "<code>tf</code>") {
		t.Error("terraform group reference should list its alias")
	}
}

func TestMarkdownLinkRewrite(t *testing.T) {
	s := newTestSite(t)
	var out strings.Builder
	src := "[a](../guides/x.md#y) [b](index.md) [c](https://e.com/x.md) [d](/reference/ci) [e](sub/index.md)"
	if err := s.md.Convert([]byte(src), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`href="../guides/x#y"`, `href="./"`, `href="https://e.com/x.md"`, `href="/reference/ci"`, `href="sub/"`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("rendered %q, want it to contain %s", out.String(), want)
		}
	}
}

func TestNotFound(t *testing.T) {
	s := newTestSite(t)
	for _, u := range []string{"/nope", "/reference/ci/nope", "/../go.mod"} {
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
		{"bin/ci.go", false},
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

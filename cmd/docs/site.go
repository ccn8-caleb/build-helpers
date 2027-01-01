package main

import (
	"bytes"
	"embed"
	"fmt"
	"hash/fnv"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/ccn8-caleb/build-helpers/internal/version"
)

// layoutHTML is the source of [layout].
//
//go:embed layout.html
var layoutHTML string

// assets holds the stylesheet, the Inter font (with its OFL license) and
// the badge, served at /_assets/. The look follows Kanji Nexus.
//
//go:embed assets
var assets embed.FS

// layout is the page skeleton every page is rendered into, with a [view] as
// its data.
var layout = template.Must(template.New("layout").Parse(layoutHTML))

// sectionOrder fixes the sidebar order of docs/ subdirectories; others
// follow alphabetically.
var sectionOrder = []string{"guides", "helpers", "codebase", "development", "decisions"}

// openSections are the sidebar sections that start open: the ones for using
// bh. The rest are long lists to look things up in, so they stay folded
// until a page in them is open.
var openSections = []string{"guides", "helpers"}

// sectionTitles are the sidebar headings of docs/ subdirectories. One that
// isn't listed gets its own name, capitalised.
var sectionTitles = map[string]string{
	"guides":      "How-to guides",
	"helpers":     "How the helpers work",
	"codebase":    "Inside the code",
	"development": "Development",
	"decisions":   "Decision records",
}

// site renders the documentation and serves it: Markdown pages from dir, the
// command reference from root, and the code reference from the module's
// source. mu guards the fields below it, which the watcher and concurrent
// requests share.
type site struct {
	dir   string
	root  *cobra.Command
	md    goldmark.Markdown
	start int64

	mu       sync.Mutex
	buildErr string
	codeRels []string // packages from the last contents() call, for the sidebar
}

// page is one Markdown file. Every URL ends in "/" (docs/a/b.md is
// /a/b/, docs/a/index.md is /a/), so an export can store each page as
// <url>/index.html and any static host serves it.
type page struct {
	URL     string // site URL
	File    string // path on disk
	Rel     string // path relative to the docs dir, e.g. "helpers/terraform.md"
	Title   string
	Section string
	Source  string // repository path, shown under the page
}

// navItem is one link in the sidebar.
type navItem struct {
	Title, URL   string
	Pad          int // left padding in px; nests reference entries
	Active, Mono bool
}

// navSection is a heading in the sidebar with its links. The top-level pages
// come first, in a section without a title.
type navSection struct {
	Title string
	Open  bool // unfolded when the page loads
	Items []navItem
}

// add appends a link, and unfolds the section when it's the current page.
func (n *navSection) add(it navItem) {
	n.Items = append(n.Items, it)
	n.Open = n.Open || it.Active
}

// view is the data layout.html renders one page from.
type view struct {
	AssetVersion string // busts browser and CDN caches after a rebuild or deploy
	VersionLabel string // "0.1.0 alpha (build 1dfb4b8, 2026-12-01)"
	Live         bool   // dev server: live reload and build-error banner
	Title        string
	Nav          []navSection
	Content      template.HTML
	Token        string
	BuildErr     string
	Source       string
}

// content is what renderHTML needs to produce one page.
type content struct {
	Title, URL string
	Markdown   []byte
	Source     string // shown as "Source: ..." under hand-written pages
	PageDir    string // docs-relative directory of the source file, for resolving relative links
}

// newSite returns the site for the Markdown pages in dir and the command tree
// root, with the Markdown converter set up: GitHub-flavoured, automatic
// heading IDs, and relative links rewritten by [mdLinks].
func newSite(dir string, root *cobra.Command) *site {
	// Commands Cobra adds lazily at Execute time; add them now so the
	// reference documents them.
	root.InitDefaultCompletionCmd()
	root.InitDefaultVersionFlag()
	return &site{
		dir:   dir,
		root:  root,
		start: time.Now().UnixNano(),
		md: goldmark.New(
			goldmark.WithExtensions(extension.GFM),
			goldmark.WithParserOptions(
				parser.WithAutoHeadingID(),
				parser.WithASTTransformers(util.Prioritized(mdLinks{}, 100)),
			),
		),
	}
}

// setBuildErr records the compiler output of a failed rebuild, which every
// page then shows, or clears it with "".
func (s *site) setBuildErr(msg string) {
	s.mu.Lock()
	s.buildErr = msg
	s.mu.Unlock()
}

// getBuildErr returns the last rebuild's compiler output, or "" when it
// built.
func (s *site) getBuildErr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buildErr
}

// ServeHTTP routes a request of the dev server: the live-reload token, the
// embedded assets, or a page.
func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case p == "/_reload":
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, s.token())
	case strings.HasPrefix(p, "/_assets/"):
		sub, _ := fs.Sub(assets, "assets")
		w.Header().Set("Cache-Control", "no-cache")
		http.StripPrefix("/_assets/", http.FileServer(http.FS(sub))).ServeHTTP(w, r)
	default:
		s.serveContent(w, r)
	}
}

// serveContent serves the page at the request's path. It rebuilds the list of
// pages on every request, so an edit shows on the next reload. In order, it
// tries: a page, a page without its trailing slash (redirected, as static
// hosts do), /reference/ (redirected to the root command), a file stored in
// docs/, then the not-found page.
func (s *site) serveContent(w http.ResponseWriter, r *http.Request) {
	all, pages, err := s.contents()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	p := r.URL.Path
	for _, c := range all {
		switch p {
		case c.URL:
			s.serve(w, http.StatusOK, c, pages)
			return
		case strings.TrimSuffix(c.URL, "/"):
			// Static hosts redirect /a/b to /a/b/ too; behave the same.
			http.Redirect(w, r, c.URL, http.StatusMovedPermanently)
			return
		}
	}
	if p == "/reference/" || p == "/reference" {
		http.Redirect(w, r, refURL(s.root), http.StatusFound)
		return
	}
	// Non-Markdown files (images, ...) stored alongside the pages.
	if file := filepath.Join(s.dir, filepath.FromSlash(path.Clean(p))); !strings.HasSuffix(file, ".md") {
		if fi, err := os.Stat(file); err == nil && !fi.IsDir() {
			http.ServeFile(w, r, file)
			return
		}
	}
	s.serve(w, http.StatusNotFound, notFound(p), pages)
}

// serve renders c as a live page and writes it with status.
func (s *site) serve(w http.ResponseWriter, status int, c content, pages []page) {
	html, err := s.renderHTML(c, pages, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(html)
}

// notFound is the page for a path with no content, naming p unless it's empty
// (the export's 404.html, which serves every path).
func notFound(p string) content {
	md := "# Not found\n\nThere's no page here. Pick one from the menu, or start at the [overview](/).\n"
	if p != "" {
		md = "# Not found\n\nNo page at `" + p + "`. Pick one from the menu, or start at the [overview](/).\n"
	}
	return content{Title: "Not found", URL: p, Markdown: []byte(md)}
}

// contents lists every page on the site: the Markdown pages, one generated
// reference page per command, then the code reference: an index and one
// page per Go package.
func (s *site) contents() ([]content, []page, error) {
	pages, err := s.pages()
	if err != nil {
		return nil, nil, err
	}
	var all []content
	for _, pg := range pages {
		src, err := os.ReadFile(pg.File)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, content{
			Title:    pg.Title,
			URL:      pg.URL,
			Markdown: src,
			Source:   pg.Source,
			PageDir:  path.Dir(pg.Rel),
		})
	}
	for _, c := range commands(s.root) {
		all = append(all, content{Title: c.CommandPath(), URL: refURL(c), Markdown: []byte(commandMarkdown(c))})
	}

	pkgs, err := loadCode(s.moduleRoot())
	if err != nil {
		return nil, nil, fmt.Errorf("code reference: %w", err)
	}
	rels := make([]string, len(pkgs))
	all = append(all, content{Title: "Code reference", URL: "/code/", Markdown: []byte(codeIndexMarkdown(pkgs))})
	for i, p := range pkgs {
		rels[i] = p.Rel
		all = append(all, content{Title: p.Rel, URL: codeURL(p.Rel), Markdown: []byte(codeMarkdown(p, pkgs))})
	}
	s.mu.Lock()
	s.codeRels = rels
	s.mu.Unlock()
	return all, pages, nil
}

// renderHTML renders one page into the layout. live adds the dev-server
// extras (live reload, build-error banner) and is false for exports.
func (s *site) renderHTML(c content, pages []page, live bool) ([]byte, error) {
	ctx := parser.NewContext()
	ctx.Set(pageDirKey, c.PageDir)
	var body bytes.Buffer
	if err := s.md.Convert(c.Markdown, &body, parser.WithContext(ctx)); err != nil {
		return nil, err
	}
	v := view{
		AssetVersion: s.assetVersion(),
		VersionLabel: versionLabel(),
		Live:         live,
		Title:        c.Title,
		Nav:          s.nav(pages, c.URL),
		Content:      template.HTML(body.String()),
		Source:       c.Source,
	}
	if live {
		v.Token = s.token()
		v.BuildErr = s.getBuildErr()
	}
	var out bytes.Buffer
	if err := layout.Execute(&out, v); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// assetVersionOverride is set for exports (e.g. to the commit SHA).
var assetVersionOverride string

// exportBuildDate is the commit date passed to exports (YYYY-MM-DD).
var exportBuildDate string

// versionLabel is the release shown at the foot of the sidebar. Exports run
// under `go run`, which carries no VCS stamp, so they pass the commit in.
func versionLabel() string {
	if assetVersionOverride != "" {
		return version.LabelFor(assetVersionOverride, exportBuildDate)
	}
	return version.Label()
}

// assetVersion is the ?v= on asset URLs: the commit in an export, or the time
// the server started, so a rebuilt server's stylesheet is fetched again.
func (s *site) assetVersion() string {
	if assetVersionOverride != "" {
		return assetVersionOverride
	}
	return fmt.Sprint(s.start)
}

// pages lists the Markdown files under s.dir, in sidebar order.
func (s *site) pages() ([]page, error) {
	var pages []page
	err := filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		rel, _ := filepath.Rel(s.dir, p)
		rel = filepath.ToSlash(rel)
		section := ""
		if i := strings.Index(rel, "/"); i >= 0 {
			section = rel[:i]
		}
		pages = append(pages, page{
			URL:     pageURL(rel),
			File:    p,
			Rel:     rel,
			Title:   titleOf(p, strings.TrimSuffix(rel, ".md")),
			Section: section,
			Source:  "docs/" + rel,
		})
		return nil
	})
	// The changelog lives at the repository root, next to the docs folder.
	if cl := filepath.Join(s.dir, "..", "CHANGELOG.md"); err == nil {
		if _, statErr := os.Stat(cl); statErr == nil {
			pages = append(pages, page{URL: "/changelog/", File: cl, Rel: "changelog.md", Title: "Changelog", Source: "CHANGELOG.md"})
		}
	}
	slices.SortStableFunc(pages, func(a, b page) int {
		if c := sectionRank(a.Section) - sectionRank(b.Section); c != 0 {
			return c
		}
		if a.Section != b.Section {
			return strings.Compare(a.Section, b.Section)
		}
		if a.Section == "" && (a.URL == "/changelog/") != (b.URL == "/changelog/") {
			// The changelog closes the top-level pages: the others are
			// where a new reader starts.
			if a.URL == "/changelog/" {
				return 1
			}
			return -1
		}
		// Section index pages first, then by URL.
		ai, bi := path.Base(a.Rel) == "index.md", path.Base(b.Rel) == "index.md"
		if ai != bi {
			if ai {
				return -1
			}
			return 1
		}
		return strings.Compare(a.URL, b.URL)
	})
	return pages, err
}

// pageURL maps a docs-relative Markdown path to its site URL:
// "index.md" → "/", "helpers/index.md" → "/helpers/",
// "helpers/terraform.md" → "/helpers/terraform/".
func pageURL(rel string) string {
	rel = strings.TrimSuffix(rel, ".md")
	if path.Base(rel) == "index" {
		rel = path.Dir(rel)
	}
	if rel == "." || rel == "" {
		return "/"
	}
	return "/" + rel + "/"
}

// sectionRank is a section's place in the sidebar: top-level pages first,
// then [sectionOrder], then every other section together.
func sectionRank(section string) int {
	if section == "" {
		return -1
	}
	if i := slices.Index(sectionOrder, section); i >= 0 {
		return i
	}
	return len(sectionOrder)
}

// titleOf returns the first "# " heading of a Markdown file.
func titleOf(file, fallback string) string {
	data, err := os.ReadFile(file)
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if t, ok := strings.CutPrefix(line, "# "); ok {
				return strings.TrimSpace(t)
			}
		}
	}
	return fallback
}

// nav builds the sidebar: the Markdown pages by section, the command
// reference (indented by depth), and the code reference. current is the URL
// of the page being rendered, whose link is marked active.
func (s *site) nav(pages []page, current string) []navSection {
	var out []navSection
	for _, pg := range pages {
		title := sectionTitles[pg.Section]
		if title == "" && pg.Section != "" {
			title = strings.ToUpper(pg.Section[:1]) + pg.Section[1:]
		}
		if len(out) == 0 || out[len(out)-1].Title != title {
			out = append(out, navSection{Title: title, Open: slices.Contains(openSections, pg.Section)})
		}
		sec := &out[len(out)-1]
		itemTitle := pg.Title
		if pg.URL == "/" {
			itemTitle = "Overview" // the brand link above already shows the site name
		}
		sec.add(navItem{Title: itemTitle, URL: pg.URL, Active: pg.URL == current})
	}
	ref := navSection{Title: "Command reference"}
	depth := len(strings.Fields(s.root.CommandPath()))
	for _, c := range commands(s.root) {
		ref.add(navItem{
			Title:  c.CommandPath(),
			URL:    refURL(c),
			Pad:    10 + 12*(len(strings.Fields(c.CommandPath()))-depth),
			Active: refURL(c) == current,
			Mono:   true,
		})
	}

	code := navSection{Title: "Code reference"}
	code.add(navItem{Title: "Packages", URL: "/code/", Active: current == "/code/"})
	s.mu.Lock()
	rels := s.codeRels
	s.mu.Unlock()
	for _, rel := range rels {
		code.add(navItem{Title: rel, URL: codeURL(rel), Pad: 22, Active: codeURL(rel) == current, Mono: true})
	}
	return append(out, ref, code)
}

// token changes whenever the server restarts, a page file changes or the
// build status changes; open pages poll it and reload on change.
func (s *site) token() string {
	h := fnv.New64a()
	fmt.Fprint(h, s.start, s.getBuildErr())
	_ = filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				fmt.Fprint(h, p, fi.ModTime().UnixNano(), fi.Size())
			}
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum64())
}

// pageDirKey carries the current page's docs-relative directory to mdLinks.
var pageDirKey = parser.NewContextKey()

// mdLinks rewrites relative links into absolute site URLs, resolved against
// the page's own location, so the same Markdown reads correctly on GitHub
// and on the site: from helpers/terraform.md, "github.md#job-summary"
// becomes "/helpers/github/#job-summary" and "../index.md" becomes "/".
// Links to images and other files resolve the same way, minus the ".md" rule.
type mdLinks struct{}

// Transform rewrites the document's relative link and image destinations in
// place. Absolute, external, mailto: and same-page links are left alone.
func (mdLinks) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	dir, _ := pc.Get(pageDirKey).(string)
	if dir == "" {
		dir = "."
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var dest *[]byte
		switch n := n.(type) {
		case *ast.Link:
			dest = &n.Destination
		case *ast.Image:
			dest = &n.Destination
		default:
			return ast.WalkContinue, nil
		}
		d := string(*dest)
		if d == "" || strings.Contains(d, "://") || strings.HasPrefix(d, "/") ||
			strings.HasPrefix(d, "#") || strings.HasPrefix(d, "mailto:") {
			return ast.WalkContinue, nil
		}
		target, frag, hasFrag := strings.Cut(d, "#")
		var abs string
		if strings.HasSuffix(target, ".md") {
			abs = pageURL(path.Join(dir, target))
		} else {
			abs = path.Join("/", dir, target)
		}
		if hasFrag {
			abs += "#" + frag
		}
		*dest = []byte(abs)
		return ast.WalkContinue, nil
	})
}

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
)

//go:embed layout.html
var layoutHTML string

// assets holds the stylesheet, the Inter font (with its OFL license) and
// the badge, served at /_assets/. The look follows Kanji Nexus.
//
//go:embed assets
var assets embed.FS

var layout = template.Must(template.New("layout").Parse(layoutHTML))

// sectionOrder fixes the sidebar order of docs/ subdirectories; others
// follow alphabetically.
var sectionOrder = []string{"helpers", "guides", "development"}

var sectionTitles = map[string]string{
	"helpers":     "How the helpers work",
	"guides":      "Guides",
	"development": "Development",
}

type site struct {
	dir   string
	root  *cobra.Command
	md    goldmark.Markdown
	start int64

	mu       sync.Mutex
	buildErr string
}

type page struct {
	URL, File, Title, Section string
}

type navItem struct {
	Title, URL   string
	Pad          int // left padding in px; nests reference entries
	Active, Mono bool
}

type navSection struct {
	Title string
	Items []navItem
}

type view struct {
	AssetVersion string // busts browser caches after a rebuild
	Title        string
	Nav          []navSection
	Content      template.HTML
	Token        string
	BuildErr     string
	Source       string
}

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

func (s *site) setBuildErr(msg string) {
	s.mu.Lock()
	s.buildErr = msg
	s.mu.Unlock()
}

func (s *site) getBuildErr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buildErr
}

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
	case p == "/reference" || p == "/reference/":
		http.Redirect(w, r, refURL(s.root), http.StatusFound)
	case strings.HasPrefix(p, "/reference/"):
		s.serveReference(w, r)
	default:
		s.servePage(w, r)
	}
}

func (s *site) servePage(w http.ResponseWriter, r *http.Request) {
	pages, err := s.pages()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, pg := range pages {
		switch r.URL.Path {
		case pg.URL:
			src, err := os.ReadFile(pg.File)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.render(w, http.StatusOK, pg.Title, pg.URL, src, filepath.ToSlash(pg.File), pages)
			return
		case strings.TrimSuffix(pg.URL, "/"):
			http.Redirect(w, r, pg.URL, http.StatusMovedPermanently)
			return
		}
	}
	// Non-Markdown assets (images, ...) stored alongside the pages.
	if asset := filepath.Join(s.dir, filepath.FromSlash(path.Clean(r.URL.Path))); !strings.HasSuffix(asset, ".md") {
		if fi, err := os.Stat(asset); err == nil && !fi.IsDir() {
			http.ServeFile(w, r, asset)
			return
		}
	}
	s.render(w, http.StatusNotFound, "Not found", r.URL.Path,
		[]byte("# Not found\n\nNo page at `"+r.URL.Path+"`. Pick one from the sidebar.\n"), "", pages)
}

func (s *site) serveReference(w http.ResponseWriter, r *http.Request) {
	pages, err := s.pages()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, c := range commands(s.root) {
		if refURL(c) == r.URL.Path {
			s.render(w, http.StatusOK, c.CommandPath(), r.URL.Path, []byte(commandMarkdown(c)), "", pages)
			return
		}
	}
	s.render(w, http.StatusNotFound, "Not found", r.URL.Path,
		[]byte("# Unknown command\n\nNo command matches `"+r.URL.Path+"`. It may have been renamed; see the sidebar.\n"), "", pages)
}

func (s *site) render(w http.ResponseWriter, status int, title, url string, src []byte, source string, pages []page) {
	var body bytes.Buffer
	if err := s.md.Convert(src, &body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	v := view{
		AssetVersion: fmt.Sprint(s.start),
		Title:        title,
		Nav:          s.nav(pages, url),
		Content:      template.HTML(body.String()),
		Token:        s.token(),
		BuildErr:     s.getBuildErr(),
		Source:       source,
	}
	var out bytes.Buffer
	if err := layout.Execute(&out, v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = out.WriteTo(w)
}

// pages lists the Markdown files under s.dir. docs/a/b.md is served at
// /a/b and docs/a/index.md at /a/.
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
		rel = filepath.ToSlash(strings.TrimSuffix(rel, ".md"))
		url := "/" + rel
		if path.Base(rel) == "index" {
			url = strings.TrimSuffix(url, "index")
		}
		section := ""
		if i := strings.Index(rel, "/"); i >= 0 {
			section = rel[:i]
		}
		pages = append(pages, page{URL: url, File: p, Title: titleOf(p, rel), Section: section})
		return nil
	})
	slices.SortStableFunc(pages, func(a, b page) int {
		if c := sectionRank(a.Section) - sectionRank(b.Section); c != 0 {
			return c
		}
		if a.Section != b.Section {
			return strings.Compare(a.Section, b.Section)
		}
		// index pages first, then by URL.
		ai, bi := strings.HasSuffix(a.URL, "/"), strings.HasSuffix(b.URL, "/")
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

func (s *site) nav(pages []page, current string) []navSection {
	var out []navSection
	for _, pg := range pages {
		title := sectionTitles[pg.Section]
		if title == "" && pg.Section != "" {
			title = strings.ToUpper(pg.Section[:1]) + pg.Section[1:]
		}
		if len(out) == 0 || out[len(out)-1].Title != title {
			out = append(out, navSection{Title: title})
		}
		sec := &out[len(out)-1]
		itemTitle := pg.Title
		if pg.URL == "/" {
			itemTitle = "Overview" // the brand link above already shows the site name
		}
		sec.Items = append(sec.Items, navItem{Title: itemTitle, URL: pg.URL, Active: pg.URL == current})
	}
	ref := navSection{Title: "Command reference"}
	depth := len(strings.Fields(s.root.CommandPath()))
	for _, c := range commands(s.root) {
		ref.Items = append(ref.Items, navItem{
			Title:  c.CommandPath(),
			URL:    refURL(c),
			Pad:    10 + 12*(len(strings.Fields(c.CommandPath()))-depth),
			Active: refURL(c) == current,
			Mono:   true,
		})
	}
	return append(out, ref)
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

// mdLinks rewrites relative links to Markdown files ("../guides/x.md#y")
// into site URLs ("../guides/x#y"), so the same files read correctly on
// GitHub and on the site.
type mdLinks struct{}

func (mdLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		link, ok := n.(*ast.Link)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		dest := string(link.Destination)
		if strings.Contains(dest, "://") || strings.HasPrefix(dest, "/") || strings.HasPrefix(dest, "#") {
			return ast.WalkContinue, nil
		}
		target, frag, _ := strings.Cut(dest, "#")
		if !strings.HasSuffix(target, ".md") {
			return ast.WalkContinue, nil
		}
		target = strings.TrimSuffix(target, ".md")
		if path.Base(target) == "index" {
			target = strings.TrimSuffix(target, "index")
			if target == "" {
				target = "./"
			}
		}
		if frag != "" {
			target += "#" + frag
		}
		link.Destination = []byte(target)
		return ast.WalkContinue, nil
	})
}

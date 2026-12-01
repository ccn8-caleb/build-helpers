package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// export writes the whole site as static files into dir, ready for any
// static host (GitHub Pages in .github/workflows/docs.yml):
//
//	index.html, <page>/index.html   every page and reference page
//	404.html                         the not-found page
//	_assets/                         stylesheet, font, badge
//	<other files from docs/>         images and the like
//	.nojekyll                        so Pages serves _assets/ as-is
//	CNAME                            when cname is set
//
// dir is created if needed and must be empty, so a stale page from an
// earlier export can never be deployed by mistake.
func (s *site) export(dir, cname string) (int, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	if entries, err := os.ReadDir(dir); err != nil {
		return 0, err
	} else if len(entries) > 0 {
		return 0, fmt.Errorf("export directory %s is not empty", dir)
	}

	all, pages, err := s.contents()
	if err != nil {
		return 0, err
	}
	write := func(rel string, data []byte) error {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, data, 0o644)
	}

	for _, c := range all {
		html, err := s.renderHTML(c, pages, false)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", c.URL, err)
		}
		if err := write(strings.TrimPrefix(c.URL, "/")+"index.html", html); err != nil {
			return 0, err
		}
	}
	html, err := s.renderHTML(notFound(""), pages, false)
	if err != nil {
		return 0, err
	}
	if err := write("404.html", html); err != nil {
		return 0, err
	}

	// Embedded assets.
	sub, _ := fs.Sub(assets, "assets")
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		return write("_assets/"+p, data)
	})
	if err != nil {
		return 0, err
	}

	// Non-Markdown files kept alongside the pages (images, ...).
	err = filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".md") {
			return err
		}
		rel, _ := filepath.Rel(s.dir, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return write(filepath.ToSlash(rel), data)
	})
	if err != nil {
		return 0, err
	}

	if err := write(".nojekyll", nil); err != nil {
		return 0, err
	}
	if cname != "" {
		if err := write("CNAME", []byte(cname+"\n")); err != nil {
			return 0, err
		}
	}
	return len(all), nil
}

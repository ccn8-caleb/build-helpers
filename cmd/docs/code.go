package main

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/doc"
	"go/doc/comment"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The code reference documents the module's Go packages from their source
// and doc comments, the way `go doc` does, so the pages can't drift from the
// code. Packages are parsed on every request, like the Markdown pages, so a
// saved comment shows up on the next reload.

// codeRoots are the directories whose packages get a code reference page,
// in sidebar order.
var codeRoots = []string{"internal", "tasks", "cmd", "testenv"}

// sourceBaseURL is where "source" links point: the deployed branch.
const sourceBaseURL = "https://github.com/ccn8-caleb/build-helpers/blob/master/"

// codePkg is one package of the module, parsed.
type codePkg struct {
	Rel        string // directory relative to the module root, e.g. "internal/cli"
	ImportPath string
	Doc        *doc.Package // every declaration, exported or not
	Files      []string     // source files, relative to the module root
	fset       *token.FileSet
	astFiles   map[string]*ast.File // by file name, for comments inside declarations
	Err        error                // parse error; the page shows it instead
}

// codeURL maps "internal/cli" to /code/internal/cli/.
func codeURL(rel string) string { return "/code/" + rel + "/" }

// moduleRoot is the repository root: the parent of the docs directory.
func (s *site) moduleRoot() string { return filepath.Join(s.dir, "..") }

// modulePath reads the module path from go.mod.
func modulePath(root string) (string, error) {
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(m), `"`), nil
		}
	}
	return "", fmt.Errorf("no module line in go.mod")
}

// loadCode parses every package under codeRoots. A package that doesn't
// parse is returned with Err set rather than failing the whole site.
func loadCode(root string) ([]*codePkg, error) {
	mod, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	var pkgs []*codePkg
	for _, top := range codeRoots {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if name := d.Name(); name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(root, p)
			pkg, err := parsePackage(root, filepath.ToSlash(rel), mod)
			if err != nil {
				return err
			}
			if pkg != nil {
				pkgs = append(pkgs, pkg)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return pkgs, nil
}

// parsePackage parses the non-test Go files in root/rel. It returns nil if
// the directory has none.
func parsePackage(root, rel, mod string) (*codePkg, error) {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	pkg := &codePkg{Rel: rel, ImportPath: mod + "/" + rel, fset: token.NewFileSet(), astFiles: map[string]*ast.File{}}
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file := filepath.Join(root, filepath.FromSlash(rel), name)
		f, err := parser.ParseFile(pkg.fset, file, nil, parser.ParseComments)
		if err != nil {
			pkg.Err = err
			continue
		}
		files = append(files, f)
		pkg.astFiles[pkg.fset.File(f.Pos()).Name()] = f
		pkg.Files = append(pkg.Files, rel+"/"+name)
	}
	if len(files) == 0 && pkg.Err == nil {
		return nil, nil
	}
	if pkg.Err == nil {
		// PreserveAST keeps function bodies out of our way but the AST intact
		// for printing declarations with their field comments.
		pkg.Doc, pkg.Err = doc.NewFromFiles(pkg.fset, files, pkg.ImportPath, doc.AllDecls|doc.PreserveAST)
	}
	return pkg, nil
}

// headingID is goldmark's auto heading ID for text: ASCII letters and
// digits lowercased, spaces, "-" and "_" as "-", everything else dropped.
// Code pages compute anchors with it so links match the rendered IDs.
func headingID(text string) string {
	var b strings.Builder
	for _, c := range []byte(strings.TrimSpace(text)) {
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + 'a' - 'A')
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case c == ' ', c == '\t', c == '-', c == '_':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// Headings for each kind of declaration. Their IDs are the anchors.
func funcHeading(f *doc.Func) string {
	if f.Recv != "" {
		return "func (" + strings.TrimPrefix(f.Recv, "*") + ") " + f.Name
	}
	return "func " + f.Name
}

// typeHeading is a type's heading, such as "type Registry".
func typeHeading(t *doc.Type) string { return "type " + t.Name }

// The headings of the constant and variable groups, exported and under
// Internals. All the constants of a package share one heading, so a link to
// any of them goes there.
const (
	constHeading         = "Constants"
	varHeading           = "Variables"
	internalConstHeading = "Internal constants"
	internalVarHeading   = "Internal variables"
)

// anchors maps every declared name in a package ("FlagEnv",
// "Registry.Provider" for methods, constant and variable names) to the
// heading ID it's documented under.
func (p *codePkg) anchors() map[string]string {
	a := map[string]string{}
	if p.Doc == nil {
		return a
	}
	values := func(vs []*doc.Value, exported, internal string) {
		for _, v := range vs {
			for _, n := range v.Names {
				h := exported
				if !token.IsExported(n) && p.Doc.Name != "main" {
					h = internal
				}
				a[n] = headingID(h)
			}
		}
	}
	values(p.Doc.Consts, constHeading, internalConstHeading)
	values(p.Doc.Vars, varHeading, internalVarHeading)
	for _, f := range p.Doc.Funcs {
		a[f.Name] = headingID(funcHeading(f))
	}
	for _, t := range p.Doc.Types {
		a[t.Name] = headingID(typeHeading(t))
		values(t.Consts, constHeading, internalConstHeading)
		values(t.Vars, varHeading, internalVarHeading)
		for _, f := range t.Funcs {
			a[f.Name] = headingID(funcHeading(f))
		}
		for _, m := range t.Methods {
			a[t.Name+"."+m.Name] = headingID(funcHeading(m))
		}
	}
	return a
}

// codeIndexMarkdown renders /code/: every package with its one-line summary.
func codeIndexMarkdown(pkgs []*codePkg) string {
	var b strings.Builder
	b.WriteString("# Code reference\n\n")
	b.WriteString("Every Go package in the repository, generated from its source and doc comments, as " +
		"`go doc` shows them. Each page lists the exported API first and the package's internals after " +
		"it, with a link to every declaration's source.\n\n" +
		"For how the pieces fit together, start with [Architecture](/development/architecture/) and " +
		"[Adding commands](/development/adding-commands/). To change what a page says, edit the doc " +
		"comment in the code: see [Code reference](/development/code-reference/).\n\n")
	b.WriteString("| Package | Summary |\n| --- | --- |\n")
	for _, p := range pkgs {
		summary := "(does not parse)"
		if p.Doc != nil {
			summary = p.Doc.Synopsis(p.Doc.Doc)
		}
		fmt.Fprintf(&b, "| [`%s`](%s) | %s |\n", p.Rel, codeURL(p.Rel), cell(summary))
	}
	return b.String()
}

// codeMarkdown renders one package's page.
func codeMarkdown(p *codePkg, all []*codePkg) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", p.Rel)
	if p.Err != nil {
		fmt.Fprintf(&b, "This package doesn't parse right now, so it can't be documented:\n\n```text\n%v\n```\n", p.Err)
		return b.String()
	}
	d := p.Doc
	if d.Name == "main" {
		fmt.Fprintf(&b, "`package main`: the `%s` program, built with `go build ./%s`.\n\n", path.Base(p.Rel), p.Rel)
	} else {
		fmt.Fprintf(&b, "```go\nimport \"%s\"\n```\n\n", p.ImportPath)
	}
	r := &codeRenderer{pkg: p, all: all, b: &b}
	b.WriteString(r.comment(d.Doc))

	b.WriteString(p.filesMarkdown())

	if d.Name == "main" {
		// A program has no API: everything is internal, so one section.
		r.section("## ", "### ", constHeading, varHeading, func(string) bool { return true })
		return b.String()
	}
	r.section("## ", "### ", constHeading, varHeading, token.IsExported)
	internal := func(name string) bool { return !token.IsExported(name) }
	if r.has(internal) {
		b.WriteString("## Internals\n\nUnexported declarations: not part of the package's API, but what you'll " +
			"read and change when extending it.\n\n")
		r.section("### ", "#### ", internalConstHeading, internalVarHeading, internal)
	}
	return b.String()
}

// filesMarkdown is the page's table of source files: each file, linked to
// its source, with the declarations it holds, linked to their entry on the
// page, in source order. Methods are left out; they're under their type.
func (p *codePkg) filesMarkdown() string {
	var b strings.Builder
	b.WriteString("| Source file | Declares |\n| --- | --- |\n")
	anchors := p.anchors()
	for _, file := range p.Files {
		var names []string
		add := func(id *ast.Ident) {
			if a, ok := anchors[id.Name]; ok {
				names = append(names, fmt.Sprintf("[`%s`](#%s)", id.Name, a))
			}
		}
		for name, f := range p.astFiles {
			if filepath.Base(name) != path.Base(file) {
				continue
			}
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil {
						add(d.Name)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch spec := spec.(type) {
						case *ast.TypeSpec:
							add(spec.Name)
						case *ast.ValueSpec:
							for _, id := range spec.Names {
								add(id)
							}
						}
					}
				}
			}
		}
		fmt.Fprintf(&b, "| [%s](%s%s) | %s |\n", path.Base(file), sourceBaseURL, file, strings.Join(names, ", "))
	}
	b.WriteString("\n")
	return b.String()
}

// codeRenderer writes one package's page to b. all is every package on the
// site, for resolving doc links between them.
type codeRenderer struct {
	pkg *codePkg
	all []*codePkg
	b   *strings.Builder
}

// has reports whether any declaration's name passes keep.
func (r *codeRenderer) has(keep func(string) bool) bool {
	d := r.pkg.Doc
	for _, v := range slices.Concat(d.Consts, d.Vars) {
		if slices.ContainsFunc(v.Names, keep) {
			return true
		}
	}
	for _, f := range d.Funcs {
		if keep(f.Name) {
			return true
		}
	}
	for _, t := range d.Types {
		if keep(t.Name) || slices.ContainsFunc(t.Methods, func(m *doc.Func) bool { return keep(m.Name) }) {
			return true
		}
	}
	return false
}

// section writes the constants, variables, functions and types whose names
// pass keep. h2 heads each group, h3 each declaration.
//
// Each group is in source order: files in the order of the page's file
// table (by name), then by position in the file. go/doc sorts by name
// and files functions that return a type under that type as constructors;
// pages don't follow either, so a page reads in the order the code was
// written. Methods are listed under their type, also in source order.
// TestCodePagesFollowSourceOrder checks every package's page.
func (r *codeRenderer) section(h2, h3, constTitle, varTitle string, keep func(string) bool) {
	d := r.pkg.Doc
	var consts, vars []*doc.Value
	consts = append(consts, d.Consts...)
	vars = append(vars, d.Vars...)
	funcs := slices.Clone(d.Funcs)
	for _, t := range d.Types {
		consts = append(consts, t.Consts...)
		vars = append(vars, t.Vars...)
		funcs = append(funcs, t.Funcs...)
	}
	byPos := func(a, b ast.Node) int { return cmp.Compare(a.Pos(), b.Pos()) }
	valueOrder := func(a, b *doc.Value) int { return byPos(a.Decl, b.Decl) }
	funcOrder := func(a, b *doc.Func) int { return byPos(a.Decl, b.Decl) }
	slices.SortFunc(consts, valueOrder)
	slices.SortFunc(vars, valueOrder)
	slices.SortFunc(funcs, funcOrder)
	r.values(h2+constTitle, consts, keep)
	r.values(h2+varTitle, vars, keep)

	funcs = slices.DeleteFunc(funcs, func(f *doc.Func) bool { return !keep(f.Name) })
	if len(funcs) > 0 {
		r.b.WriteString(strings.TrimSuffix(h2, " ") + " Functions\n\n")
		for _, f := range funcs {
			r.fn(h3, f)
		}
	}

	var types []*doc.Type
	for _, t := range d.Types {
		if keep(t.Name) || slices.ContainsFunc(t.Methods, func(m *doc.Func) bool { return keep(m.Name) }) {
			types = append(types, t)
		}
	}
	if len(types) == 0 {
		return
	}
	slices.SortFunc(types, func(a, b *doc.Type) int { return byPos(a.Decl, b.Decl) })
	r.b.WriteString(strings.TrimSuffix(h2, " ") + " Types\n\n")
	sub := "#" + h3
	for _, t := range types {
		if keep(t.Name) {
			fmt.Fprintf(r.b, "%s%s\n\n", h3, typeHeading(t))
			r.decl(t.Decl)
			r.b.WriteString(r.comment(t.Doc))
			r.source(t.Decl)
		} else {
			// Unexported methods of an exported type, under Internals.
			fmt.Fprintf(r.b, "%sMethods of %s\n\n", h3, t.Name)
		}
		methods := slices.Clone(t.Methods)
		slices.SortFunc(methods, funcOrder)
		for _, m := range methods {
			if keep(m.Name) {
				r.fn(sub, m)
			}
		}
	}
}

// values writes the constant or variable declarations that have a name
// passing keep, under title; nothing when there are none.
func (r *codeRenderer) values(title string, vs []*doc.Value, keep func(string) bool) {
	var shown []*doc.Value
	for _, v := range vs {
		if slices.ContainsFunc(v.Names, keep) {
			shown = append(shown, v)
		}
	}
	if len(shown) == 0 {
		return
	}
	r.b.WriteString(title + "\n\n")
	for _, v := range shown {
		r.decl(v.Decl)
		r.b.WriteString(r.comment(v.Doc))
		r.source(v.Decl)
	}
}

// fn writes one function or method: its heading, its signature without the
// body, its doc comment and its source link.
func (r *codeRenderer) fn(heading string, f *doc.Func) {
	fmt.Fprintf(r.b, "%s%s\n\n", heading, funcHeading(f))
	decl := *f.Decl
	decl.Body, decl.Doc = nil, nil
	r.decl(&decl)
	r.b.WriteString(r.comment(f.Doc))
	r.source(f.Decl)
}

// decl prints a declaration as Go, with the comments inside it (struct
// field docs).
func (r *codeRenderer) decl(node ast.Node) {
	pos := r.pkg.fset.Position(node.Pos())
	var printed any = node
	if gd, ok := node.(*ast.GenDecl); ok {
		cp := *gd
		cp.Doc = nil
		printed = &printer.CommentedNode{Node: &cp, Comments: r.pkg.astFiles[pos.Filename].Comments}
	}
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 4}
	if err := cfg.Fprint(&buf, r.pkg.fset, printed); err != nil {
		fmt.Fprintf(&buf, "(can't print: %v)", err)
	}
	fmt.Fprintf(r.b, "```go\n%s\n```\n\n", buf.String())
}

// source links to the line where node is declared.
func (r *codeRenderer) source(node ast.Node) {
	pos := r.pkg.fset.Position(node.Pos())
	src := r.pkg.Rel + "/" + filepath.Base(pos.Filename)
	fmt.Fprintf(r.b, "*Source: [%s:%d](%s%s#L%d)*\n\n", path.Base(src), pos.Line, sourceBaseURL, src, pos.Line)
}

// comment renders a doc comment as Markdown. [Name] and [pkg.Name] links
// to this module's packages point at their code pages; others go to
// pkg.go.dev. `backticks` become code spans.
func (r *codeRenderer) comment(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	pr := r.pkg.Doc.Printer()
	pr.HeadingLevel = 4
	pr.HeadingID = func(*comment.Heading) string { return "" } // goldmark makes its own
	pr.DocLinkURL = func(l *comment.DocLink) string {
		name := l.Name
		if l.Recv != "" {
			name = l.Recv + "." + l.Name
		}
		for _, p := range r.all {
			if p.ImportPath == l.ImportPath || (l.ImportPath == "" && p == r.pkg) {
				if name == "" {
					return codeURL(p.Rel)
				}
				if id, ok := p.anchors()[name]; ok {
					return codeURL(p.Rel) + "#" + id
				}
				return codeURL(p.Rel)
			}
		}
		return l.DefaultURL("https://pkg.go.dev")
	}
	md := string(pr.Markdown(r.pkg.Doc.Parser().Parse(text)))
	// This repository's comments mark code with backticks, as Markdown does;
	// the printer escapes them, so undo that to get code spans.
	return strings.ReplaceAll(md, "\\`", "`") + "\n"
}

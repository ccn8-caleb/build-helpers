package main

import (
	"go/ast"
	"go/doc"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestExportedIdentifiersDocumented enforces the rule the code reference
// depends on: every package under internal/, tasks/ and testenv/ has a
// package comment, and every exported constant, variable, function, type
// and method has a doc comment. Programs (package main, under cmd/ and
// testenv/cmd/) export nothing and are skipped.
func TestExportedIdentifiersDocumented(t *testing.T) {
	pkgs, err := loadCode("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) < 8 {
		t.Fatalf("only %d packages found", len(pkgs))
	}
	for _, p := range pkgs {
		if p.Err != nil {
			t.Errorf("%s: %v", p.Rel, p.Err)
			continue
		}
		if p.Doc.Name == "main" {
			continue
		}
		missing := undocumented(p)
		if strings.TrimSpace(p.Doc.Doc) == "" {
			missing = append([]string{"package " + p.Doc.Name}, missing...)
		}
		for _, m := range missing {
			t.Errorf("%s: %s has no doc comment", p.Rel, m)
		}
	}
	if t.Failed() {
		t.Log("Add a comment starting with the name, e.g. \"// FlagEnv makes ...\". " +
			"See docs/development/code-reference.md.")
	}
}

func undocumented(p *codePkg) []string {
	var out []string
	values := func(vs []*doc.Value) {
		for _, v := range vs {
			if strings.TrimSpace(v.Doc) != "" {
				continue // the group's comment covers it
			}
			for _, spec := range v.Decl.Specs {
				vs := spec.(*ast.ValueSpec)
				if vs.Doc != nil || vs.Comment != nil {
					continue
				}
				for _, n := range vs.Names {
					if token.IsExported(n.Name) {
						out = append(out, v.Decl.Tok.String()+" "+n.Name)
					}
				}
			}
		}
	}
	funcs := func(fs []*doc.Func) {
		for _, f := range fs {
			if token.IsExported(f.Name) && strings.TrimSpace(f.Doc) == "" {
				out = append(out, funcHeading(f))
			}
		}
	}
	values(p.Doc.Consts)
	values(p.Doc.Vars)
	funcs(p.Doc.Funcs)
	for _, t := range p.Doc.Types {
		values(t.Consts)
		values(t.Vars)
		funcs(t.Funcs)
		if !token.IsExported(t.Name) {
			continue // its exported methods aren't reachable from outside
		}
		if strings.TrimSpace(t.Doc) == "" {
			out = append(out, typeHeading(t))
		}
		funcs(t.Methods)
	}
	return out
}

// TestHeadingIDMatchesGoldmark checks that the anchors the code pages link
// to are the IDs goldmark gives their headings.
func TestHeadingIDMatchesGoldmark(t *testing.T) {
	s := newTestSite(t)
	for _, h := range []string{"func FlagEnv", "func (Registry) Login", "type tagFlags", "Internal constants", "func ParseRegistry_v2"} {
		html, err := s.renderHTML(content{Title: "x", URL: "/x/", Markdown: []byte("## " + h + "\n")}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if want := `id="` + headingID(h) + `"`; !strings.Contains(string(html), want) {
			t.Errorf("heading %q: rendered without %s", h, want)
		}
	}
}

// TestCodePages checks the generated pages: exported API before the
// internals, doc links resolved to code pages, and code spans kept.
func TestCodePages(t *testing.T) {
	pkgs, err := loadCode("../..")
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, p := range pkgs {
		pages[p.Rel] = codeMarkdown(p, pkgs)
	}

	docker := pages["tasks/docker"]
	api, internals, ok := strings.Cut(docker, "## Internals")
	if !ok {
		t.Fatal("tasks/docker: no Internals section")
	}
	if !strings.Contains(api, "### func ParseRegistry") || strings.Contains(api, "func runLogin") {
		t.Error("tasks/docker: exported functions should come before the internals, unexported ones after")
	}
	if !strings.Contains(internals, "#### func runLogin") {
		t.Error("tasks/docker: runLogin missing from the internals")
	}
	if !strings.Contains(docker, "](/code/internal/cli/#func-flagenv)") {
		t.Error("tasks/docker: [cli.FlagEnv] doc link not resolved to the code reference")
	}
	if strings.Contains(docker, "\\`") {
		t.Error("tasks/docker: escaped backticks left in the Markdown")
	}
	if !strings.Contains(pages["cmd/docs"], "### func headingID") {
		t.Error("cmd/docs: a program's page should list its declarations")
	}
}

// TestCodePagesFollowSourceOrder enforces how code pages are organised, on
// every package's page as generated: each declaration appears once; within
// each group (constants, variables, functions, types, and the same under
// Internals) declarations follow the source, by file in the page's source
// file list and then by line; and each type's methods follow it in source
// order. See section in code.go.
func TestCodePagesFollowSourceOrder(t *testing.T) {
	pkgs, err := loadCode("../..")
	if err != nil {
		t.Fatal(err)
	}
	group := regexp.MustCompile(`^#{2,3} (Constants|Variables|Functions|Types|Internal constants|Internal variables|Internals)$`)
	typeHead := regexp.MustCompile(`^#{3,4} (type \S+|Methods of \S+)$`)
	src := regexp.MustCompile(`^\*Source: \[([^:\]]+):(\d+)\]`)
	for _, p := range pkgs {
		if p.Err != nil {
			continue
		}
		fileIndex := map[string]int{}
		for i, f := range p.Files {
			fileIndex[path.Base(f)] = i
		}
		type pos struct{ file, line int }
		less := func(a, b pos) bool { return a.file < b.file || a.file == b.file && a.line < b.line }
		seen := map[pos]bool{}
		var last, lastType, lastMethod pos
		inTypes, typeDeclNext := false, false
		for _, line := range strings.Split(codeMarkdown(p, pkgs), "\n") {
			if m := group.FindStringSubmatch(line); m != nil {
				last, lastType, lastMethod = pos{}, pos{}, pos{}
				inTypes = m[1] == "Types"
				continue
			}
			if inTypes && typeHead.MatchString(line) {
				typeDeclNext = strings.Contains(line, " type ")
				lastMethod = pos{}
				continue
			}
			m := src.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[2])
			at := pos{fileIndex[m[1]], n}
			if seen[at] {
				t.Errorf("%s: %s:%d is documented twice", p.Rel, m[1], n)
			}
			seen[at] = true
			prev := &last
			switch {
			case inTypes && typeDeclNext:
				prev, typeDeclNext = &lastType, false
			case inTypes:
				prev = &lastMethod
			}
			if !less(*prev, at) {
				t.Errorf("%s: %s:%d comes after a later declaration in its group", p.Rel, m[1], n)
			}
			*prev = at
		}
	}
}

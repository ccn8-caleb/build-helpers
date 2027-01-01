package main

import (
	"go/ast"
	"go/doc"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestEverythingDocumented enforces the rule the code reference depends on:
// every package under internal/, tasks/, cmd/ and testenv/ has a package
// comment, and every constant, variable, function, type and method has a
// doc comment, exported or not. The internals are on the pages too, and
// they're what someone changing the code reads.
func TestEverythingDocumented(t *testing.T) {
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

// undocumented lists p's declarations without a doc comment. A comment on
// a const or var group covers all of it.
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
					out = append(out, v.Decl.Tok.String()+" "+n.Name)
				}
			}
		}
	}
	funcs := func(fs []*doc.Func) {
		for _, f := range fs {
			if strings.TrimSpace(f.Doc) == "" {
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
		if strings.TrimSpace(t.Doc) == "" {
			out = append(out, typeHeading(t))
		}
		funcs(t.Methods)
	}
	return out
}

// TestEveryFileInTheWalkthrough checks that docs/codebase/ covers the whole
// repository: every file git tracks is named there, by its full path in
// backticks. What's under docs/ and changes/ is content rather than code, so
// it's left out.
func TestEveryFileInTheWalkthrough(t *testing.T) {
	out, err := exec.Command("git", "-C", "../..", "ls-files").Output()
	if err != nil {
		t.Skipf("not a git checkout: %v", err)
	}
	pages, err := filepath.Glob("../../docs/codebase/*.md")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no pages in docs/codebase (%v)", err)
	}
	var text strings.Builder
	for _, p := range pages {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text.Write(data)
	}
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("`([^`\n]+)`").FindAllStringSubmatch(text.String(), -1) {
		named[m[1]] = true
	}
	tracked := map[string]bool{}
	for _, f := range strings.Fields(string(out)) {
		tracked[f] = true
		if strings.HasPrefix(f, "docs/") || strings.HasPrefix(f, "changes/") {
			continue
		}
		if !named[f] {
			t.Errorf("%s isn't described in docs/codebase/: add it to the page for its package", f)
		}
	}
	// And the other way round: a path to a source file that's gone.
	source := regexp.MustCompile(`^(cmd|internal|tasks|testenv|tools|\.github)/\S+\.(go|sh|yml|yaml|html|css|json)$`)
	for f := range named {
		if source.MatchString(f) && !tracked[f] {
			t.Errorf("docs/codebase/ describes %s, which git doesn't track", f)
		}
	}
}

// TestReferenceIgnoresTheRunner checks that a site exported in GitHub
// Actions doesn't show that run's repository and pull request as defaults.
func TestReferenceIgnoresTheRunner(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "leaked/repository")
	t.Setenv("GITHUB_REF", "refs/pull/98765/merge")
	t.Setenv("GITHUB_API_URL", "https://leaked.example.com")
	clearRunnerEnv()
	body := get(newTestSite(t), "/reference/bh/github/comment/").Body.String()
	for _, leak := range []string{"leaked", "98765"} {
		if strings.Contains(body, leak) {
			t.Errorf("the reference for bh github comment shows %q from the environment", leak)
		}
	}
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
	if !strings.Contains(docker, "/tasks/docker/registry.go) | [`ProviderAWS`](#constants)") {
		t.Error("tasks/docker: the file table should list each file's declarations in source order")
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
// Internals) declarations follow the source, by file in the page's file
// table and then by line; and each type's methods follow it in source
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

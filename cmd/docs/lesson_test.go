package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	// fenceRE matches a fenced code block: its language, then its content.
	fenceRE = regexp.MustCompile("(?ms)^```(\\w+)\n(.*?)^```$")
	// pipelineRE matches a bh command in a pipeline file, in a list item or
	// after "run:". It leaves out the install, which starts with go.
	pipelineRE = regexp.MustCompile(`(?m)^\s*(?:- )?(?:run: )?(bh .*)$`)
	// durationRE matches a step's time, which differs from run to run.
	durationRE = regexp.MustCompile(`\d+\.\ds`)
)

// lessonStep is a block of commands in the lesson, with what the page says
// it prints ("" when it doesn't say).
type lessonStep struct{ script, want string }

// lessonSteps reads the steps from the page: each sh block, and the text
// block after it. The install is left out, since the test builds its own
// bh. The bh commands of each pipeline file become a step too.
func lessonSteps(page string) []lessonStep {
	var steps []lessonStep
	for _, m := range fenceRE.FindAllStringSubmatch(page, -1) {
		switch lang, body := m[1], m[2]; {
		case lang == "sh" && !strings.Contains(body, "go install"):
			steps = append(steps, lessonStep{script: body})
		case lang == "text":
			steps[len(steps)-1].want = body
		case lang == "yaml":
			var script strings.Builder
			for _, c := range pipelineRE.FindAllStringSubmatch(body, -1) {
				fmt.Fprintf(&script, "BH_REPORT=pipeline.json; export BH_REPORT\n%s || echo 'exit code:' $?\n", c[1])
			}
			steps = append(steps, lessonStep{script: script.String()})
		}
	}
	return steps
}

// TestGetStarted follows the lesson in docs/get-started.md the way a reader
// does: it pastes each block into one shell, and compares what's printed
// with what the page shows. The pipelines' commands have to pass.
func TestGetStarted(t *testing.T) {
	page, err := os.ReadFile("../../docs/get-started.md")
	if err != nil {
		t.Fatal(err)
	}
	steps := lessonSteps(string(page))
	if len(steps) != 8 { // six to paste, and two pipelines
		t.Fatalf("found %d steps in the lesson, want 8: are its code blocks still sh, text and yaml?", len(steps))
	}

	dir := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "bin", "bh"), "../bh").CombinedOutput(); err != nil {
		t.Fatalf("building bh: %v\n%s", err, out)
	}
	const mark = "--- end of step ---\n"
	var script strings.Builder
	for _, s := range steps {
		script.WriteString(s.script + "echo '" + strings.TrimSpace(mark) + "'\n")
	}
	cmd := exec.Command("sh")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(script.String())
	// Only this: CI's own variables would change what bh prints.
	cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin", "HOME=" + dir}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	got := strings.Split(string(out), mark)
	if len(got) != len(steps)+1 {
		t.Fatalf("%d of %d steps ran:\n%s", len(got)-1, len(steps), out)
	}
	for i, s := range steps {
		g, w := tidy(got[i]), tidy(s.want)
		switch {
		case s.want != "" && g != w:
			t.Errorf("the page doesn't show what this prints:\n%s\nprinted:\n%s\npage:\n%s", s.script, g, w)
		case s.want == "" && strings.Contains(g, "exit code:"):
			t.Errorf("a pipeline command failed:\n%s\nprinted:\n%s", s.script, g)
		}
	}
}

// tidy makes two outputs comparable: times become 0.0s, and spaces at the
// end of a line, which the page can't show, are dropped.
func tidy(s string) string {
	lines := strings.Split(durationRE.ReplaceAllString(s, "0.0s"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// TestSidebar checks what a new reader sees first: the lesson near the top,
// the guides open, and the long lists folded until you're in one.
func TestSidebar(t *testing.T) {
	s := newTestSite(t)
	_, pages, err := s.contents()
	if err != nil {
		t.Fatal(err)
	}
	open := func(url string) map[string]bool {
		m := map[string]bool{}
		for _, sec := range s.nav(pages, url) {
			m[sec.Title] = sec.Open
		}
		return m
	}
	nav := s.nav(pages, "/")
	var top []string
	for _, it := range nav[0].Items {
		top = append(top, it.Title)
	}
	if got := strings.Join(top, ", "); got != "Overview, Get started, Changelog" {
		t.Errorf("top of the sidebar: %s", got)
	}
	if nav[1].Title != "How-to guides" {
		t.Errorf("first section is %q, want the guides", nav[1].Title)
	}
	if o := open("/"); !o["How-to guides"] || !o["How the helpers work"] || o["Inside the code"] || o["Command reference"] || o["Code reference"] {
		t.Errorf("open on the front page: %v", o)
	}
	if o := open("/reference/bh/run/"); !o["Command reference"] || o["Code reference"] {
		t.Errorf("open on a command's page: %v", o)
	}
	if o := open("/codebase/"); !o["Inside the code"] {
		t.Errorf("open in the walkthrough: %v", o)
	}
}

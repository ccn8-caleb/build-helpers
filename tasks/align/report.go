package align

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

// What a rule came to for a project.
const (
	Aligned  = "aligned"
	Drifted  = "drifted"
	Excepted = "excepted" // the policy turns the rule off for the project
	// Unchecked means bh couldn't tell, which is never reported as aligned.
	Unchecked = "unchecked"
)

// Report is the result of [Run]. Its JSON is what bh align check --format
// json prints; Schema goes up when a change to it would break a reader.
type Report struct {
	Schema    int             `json:"schema"`
	Generated time.Time       `json:"generated"`
	Owner     string          `json:"owner"`
	Projects  []ProjectReport `json:"projects"`
	// Undeclared lists the owner's repositories the policy doesn't mention.
	Undeclared      []string `json:"undeclared,omitempty"`
	UndeclaredError string   `json:"undeclared_error,omitempty"`
}

// ProjectReport is one project's results, in the order of the rules.
type ProjectReport struct {
	Repository string   `json:"repository"`
	Name       string   `json:"name"`
	Suite      string   `json:"suite"`
	SuiteName  string   `json:"suite_name"`
	Profile    string   `json:"profile"`
	Private    bool     `json:"private"`
	Results    []Result `json:"results"`
}

// Result is what one rule came to for one project.
type Result struct {
	Rule   string `json:"rule"`
	Status string `json:"status"`
	// Details says what drifted, why it couldn't be checked, or the reason
	// for the exception.
	Details []string `json:"details,omitempty"`
	Source  string   `json:"source"`
	Fix     string   `json:"fix"`
}

// Count returns how many results have status.
func (r *Report) Count(status string) int {
	n := 0
	for _, p := range r.Projects {
		for _, res := range p.Results {
			if res.Status == status {
				n++
			}
		}
	}
	return n
}

// OK reports whether everything was checked and nothing has drifted.
func (r *Report) OK() bool {
	return r.Count(Drifted) == 0 && r.Count(Unchecked) == 0 && len(r.Undeclared) == 0 && r.UndeclaredError == ""
}

// Totals is the line under a report, such as "2 projects: 9 aligned, 1
// drifted, 1 excepted, 0 unchecked".
func (r *Report) Totals() string {
	noun := "projects"
	if len(r.Projects) == 1 {
		noun = "project"
	}
	return fmt.Sprintf("%d %s: %d aligned, %d drifted, %d excepted, %d unchecked", len(r.Projects), noun,
		r.Count(Aligned), r.Count(Drifted), r.Count(Excepted), r.Count(Unchecked))
}

// JSON prints the whole report.
func (r *Report) JSON(w io.Writer) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(r)
}

// Text prints a table per suite of what isn't aligned, or with all, of every
// result, then the totals.
func (r *Report) Text(w io.Writer, all bool) {
	for _, s := range r.suites() {
		fmt.Fprintf(w, "%s\n", s.name)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, p := range s.projects {
			shown := 0
			for _, res := range p.Results {
				if !all && (res.Status == Aligned || res.Status == Excepted) {
					continue
				}
				shown++
				fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", p.Repository, word(res.Status), res.Rule, strings.Join(res.Details, "; "))
			}
			if shown == 0 {
				fmt.Fprintf(tw, "  %s\t%s\n", p.Repository, quiet(p))
			}
		}
		tw.Flush()
		fmt.Fprintln(w)
	}
	for _, line := range r.undeclaredLines() {
		fmt.Fprintf(w, "%s\n\n", line)
	}
	fmt.Fprintln(w, r.Totals())
}

// Markdown prints the report as [Report.Text] does, with a table of
// projects first, for a job's summary page.
func (r *Report) Markdown(w io.Writer, all bool) {
	if r.OK() {
		fmt.Fprint(w, "### Alignment: every project follows the policy\n\n")
	} else {
		fmt.Fprint(w, "### Alignment: some projects need attention\n\n")
	}
	fmt.Fprintln(w, "| Suite | Project | Aligned | Drifted | Excepted | Unchecked |")
	fmt.Fprintln(w, "| --- | --- | --- | --- | --- | --- |")
	for _, s := range r.suites() {
		for _, p := range s.projects {
			one := Report{Projects: []ProjectReport{p}}
			fmt.Fprintf(w, "| %s | %s | %d | %d | %d | %d |\n", cell(s.name), cell(p.Name),
				one.Count(Aligned), one.Count(Drifted), one.Count(Excepted), one.Count(Unchecked))
		}
	}
	header := false
	for _, s := range r.suites() {
		for _, p := range s.projects {
			for _, res := range p.Results {
				if !all && (res.Status == Aligned || res.Status == Excepted) {
					continue
				}
				if !header {
					fmt.Fprint(w, "\n| Project | Rule | Result | Details | Fix |\n| --- | --- | --- | --- | --- |\n")
					header = true
				}
				fmt.Fprintf(w, "| %s | %s | %s | %s | %s |\n", cell(p.Name), cell(res.Rule), res.Status, cell(strings.Join(res.Details, "; ")), res.Fix)
			}
		}
	}
	for _, line := range r.undeclaredLines() {
		fmt.Fprintf(w, "\n%s\n", line)
	}
	fmt.Fprintf(w, "\n%s\n", r.Totals())
}

// suiteGroup is a suite's projects, for the reports people read.
type suiteGroup struct {
	name     string
	projects []ProjectReport
}

// suites groups the projects by suite, in the order they were checked.
func (r *Report) suites() []suiteGroup {
	var out []suiteGroup
	for _, p := range r.Projects {
		i := slices.IndexFunc(out, func(g suiteGroup) bool { return g.name == p.SuiteName })
		if i < 0 {
			out = append(out, suiteGroup{name: p.SuiteName})
			i = len(out) - 1
		}
		out[i].projects = append(out[i].projects, p)
	}
	return out
}

// undeclaredLines says which repositories the policy doesn't mention, or why bh
// couldn't look for them.
func (r *Report) undeclaredLines() []string {
	var out []string
	if len(r.Undeclared) > 0 {
		out = append(out, "In neither projects nor excluded: "+strings.Join(r.Undeclared, ", "))
	}
	if r.UndeclaredError != "" {
		out = append(out, "Couldn't look for repositories the policy doesn't mention: "+r.UndeclaredError)
	}
	return out
}

// quiet is what a project with nothing to show gets instead.
func quiet(p ProjectReport) string {
	if len(p.Results) == 0 {
		return "no rules for its profile, " + p.Profile
	}
	return Aligned
}

// word makes what needs attention stand out in plain text.
func word(status string) string {
	if status == Drifted || status == Unchecked {
		return strings.ToUpper(status)
	}
	return status
}

// cell escapes text for a markdown table: details can hold text from the
// repositories.
func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "<", "&lt;").Replace(s)
}

package align

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Policy is what a set of repositories should look like: the projects it
// covers and the rules they follow.
type Policy struct {
	// SchemaFile is the "$schema" editors read. bh ignores it.
	SchemaFile string `json:"$schema,omitempty"`

	Owner string `json:"owner"`
	// Branch is the branch each project's files are read from.
	Branch   string             `json:"branch"`
	Suites   map[string]Suite   `json:"suites"`
	Profiles map[string]string  `json:"profiles"`
	Projects map[string]Project `json:"projects"`
	// Excluded names the owner's other repositories, each with the reason
	// it's left out.
	Excluded map[string]string `json:"excluded,omitempty"`

	Rules []Rule `json:"-"`
}

// Suite is a group of projects that belong together.
type Suite struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Project is one repository the policy covers. Its key in
// [Policy.Projects] is the repository's name on GitHub.
type Project struct {
	Name           string   `json:"name"`
	Suite          string   `json:"suite"`
	Profile        string   `json:"profile"`
	VersionFile    string   `json:"version-file,omitempty"`
	RequiredChecks []string `json:"required-checks,omitempty"`
	GeneratedFrom  string   `json:"generated-from,omitempty"`
	// Except turns rules off for this project: rule ID to reason.
	Except map[string]string `json:"except,omitempty"`
}

// Rule is one thing expected of every project with one of its profiles.
type Rule struct {
	ID string `json:"id"`
	// Source is where the rule is written down for people: a file relative
	// to the policy directory's parent, with the #anchor of a heading.
	Source   string   `json:"source"`
	Profiles []string `json:"profiles"`
	Checks   []Check  `json:"checks"`
	// Fix says who can fix drift: "auto" (a tool can write it), "brief" (it
	// has to fit the project) or "report" (it takes judgement).
	Fix string `json:"fix"`
}

// LoadPolicy reads projects.json and rules.json from dir and checks them:
// unknown fields, references to a suite, profile, project or rule that
// doesn't exist, exceptions without a reason, and sources that don't lead to
// a heading are all errors, reported together.
func LoadPolicy(dir string) (*Policy, error) {
	var p Policy
	if err := decodeFile(filepath.Join(dir, "projects.json"), &p); err != nil {
		return nil, err
	}
	var rules rulesFile
	if err := decodeFile(filepath.Join(dir, "rules.json"), &rules); err != nil {
		return nil, err
	}
	p.Rules = rules.Rules
	if err := p.validate(filepath.Dir(filepath.Clean(dir))); err != nil {
		return nil, err
	}
	return &p, nil
}

// rulesFile is rules.json.
type rulesFile struct {
	SchemaFile string `json:"$schema"`
	Rules      []Rule `json:"rules"`
}

// rulesFor returns the rules that apply to a project's profile, including
// the ones it has an exception for.
func (p *Policy) rulesFor(project Project) []Rule {
	var out []Rule
	for _, r := range p.Rules {
		if slices.Contains(r.Profiles, project.Profile) {
			out = append(out, r)
		}
	}
	return out
}

// validate checks what decoding can't: missing values, and references between
// the parts of the policy. It collects every problem, so one run shows them
// all. root is the directory rule sources are relative to.
func (p *Policy) validate(root string) error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if p.Owner == "" {
		bad("projects.json: owner is missing")
	}
	if p.Branch == "" {
		bad("projects.json: branch is missing")
	}
	if len(p.Projects) == 0 {
		bad("projects.json: no projects")
	}
	if len(p.Rules) == 0 {
		bad("rules.json: no rules")
	}

	seen := map[string]bool{}
	for i, r := range p.Rules {
		if r.ID == "" {
			bad("rules.json: rule %d has no id", i+1)
			continue
		}
		if seen[r.ID] {
			bad("rule %s: listed twice", r.ID)
		}
		seen[r.ID] = true
		if len(r.Checks) == 0 {
			bad("rule %s: no checks", r.ID)
		}
		if len(r.Profiles) == 0 {
			bad("rule %s: no profiles", r.ID)
		}
		for _, name := range r.Profiles {
			if _, ok := p.Profiles[name]; !ok {
				bad("rule %s: unknown profile %q", r.ID, name)
			}
		}
		if !slices.Contains([]string{"auto", "brief", "report"}, r.Fix) {
			bad("rule %s: fix must be auto, brief or report, not %q", r.ID, r.Fix)
		}
		if err := checkSource(root, r.Source); err != nil {
			bad("rule %s: source: %w", r.ID, err)
		}
	}

	for _, repo := range sortedKeys(p.Projects) {
		pr := p.Projects[repo]
		if pr.Name == "" {
			bad("project %s: no name", repo)
		}
		if _, ok := p.Suites[pr.Suite]; !ok {
			bad("project %s: unknown suite %q", repo, pr.Suite)
		}
		if _, ok := p.Profiles[pr.Profile]; !ok {
			bad("project %s: unknown profile %q", repo, pr.Profile)
		}
		if _, ok := p.Projects[pr.GeneratedFrom]; pr.GeneratedFrom != "" && !ok {
			bad("project %s: generated from unknown project %q", repo, pr.GeneratedFrom)
		}
		if _, ok := p.Excluded[repo]; ok {
			bad("project %s: also in excluded", repo)
		}
		applies := p.rulesFor(pr)
		for _, id := range sortedKeys(pr.Except) {
			if !slices.ContainsFunc(applies, func(r Rule) bool { return r.ID == id }) {
				bad("project %s: exception for %q, which isn't a rule for its profile", repo, id)
			}
			if strings.TrimSpace(pr.Except[id]) == "" {
				bad("project %s: exception for %s has no reason", repo, id)
			}
		}
	}
	for _, repo := range sortedKeys(p.Excluded) {
		if strings.TrimSpace(p.Excluded[repo]) == "" {
			bad("excluded %s: no reason", repo)
		}
	}
	return errors.Join(errs...)
}

// checkSource checks that source, "file#anchor", leads to a heading.
func checkSource(root, source string) error {
	file, anchor, ok := strings.Cut(source, "#")
	if !ok || file == "" || anchor == "" {
		return fmt.Errorf("%q must be a file and a heading, like docs/conventions.md#changelog", source)
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return err
	}
	if !slices.Contains(anchors(string(data)), anchor) {
		return fmt.Errorf("%s has no heading #%s", file, anchor)
	}
	return nil
}

var (
	// heading matches a Markdown heading and captures its text.
	heading = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*\s*$`)
	// codeFence matches the start or end of a code block, where a # is no
	// heading.
	codeFence = regexp.MustCompile("^\\s*(```|~~~)")
)

// anchors returns the anchors GitHub gives a Markdown file's headings.
func anchors(markdown string) []string {
	var out []string
	count := map[string]int{}
	fenced := false
	for _, line := range strings.Split(markdown, "\n") {
		if codeFence.MatchString(line) {
			fenced = !fenced
		}
		m := heading.FindStringSubmatch(line)
		if fenced || m == nil {
			continue
		}
		a := strings.Map(func(r rune) rune {
			switch {
			case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
				return unicode.ToLower(r)
			case r == ' ':
				return '-'
			}
			return -1
		}, m[1])
		n := count[a]
		count[a]++
		if n > 0 {
			a = fmt.Sprintf("%s-%d", a, n)
		}
		out = append(out, a)
	}
	return out
}

// decodeFile reads a JSON file into v with [decodeStrict]. Errors name the file.
func decodeFile(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := decodeStrict(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// decodeStrict decodes one JSON value, and fails on a field v doesn't have
// or anything after the value.
func decodeStrict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// sortedKeys returns m's keys in order, so results and errors come out the same
// every time.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

package align

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// Check is one test of a repository. Its kind, in the policy's JSON,
// decides its other fields:
//
//   - repository-setting: a field of the repository in GitHub's API
//     ("setting") has a value ("equals").
//   - branch-rules: the rulesets on "branch" have every rule type in
//     "require", allow only "merge-methods", need no more than "approvals"
//     approvals, and require exactly the project's required checks.
//   - file: "path" exists and contains every string in "contains".
//   - workflows-match: every regular expression in "matches" matches a value
//     in some workflow. Comments in the YAML don't count.
//   - workflow-permissions: every workflow sets permissions at the top, with
//     no write access, or on each of its jobs.
//   - workflow-version: every workflow that sets the environment variable
//     "env" gives it the same version, at least "min", and one does.
type Check struct {
	Kind string
	checker
}

// checker is a kind of check. run returns what's wrong, or an error when it
// couldn't tell.
type checker interface {
	validate() error
	run(ctx context.Context, r *repository, p Project) ([]string, error)
}

// UnmarshalJSON decodes a check by its kind, and fails on a field that kind
// doesn't have.
func (c *Check) UnmarshalJSON(data []byte) error {
	var k kind
	if err := json.Unmarshal(data, &k); err != nil {
		return err
	}
	switch k.Kind {
	case "repository-setting":
		c.checker = &repositorySetting{}
	case "branch-rules":
		c.checker = &branchRules{}
	case "file":
		c.checker = &fileCheck{}
	case "workflows-match":
		c.checker = &workflowsMatch{}
	case "workflow-permissions":
		c.checker = &workflowPermissions{}
	case "workflow-version":
		c.checker = &workflowVersion{}
	default:
		return fmt.Errorf("unknown kind of check %q", k.Kind)
	}
	c.Kind = k.Kind
	if err := decodeStrict(data, c.checker); err != nil {
		return fmt.Errorf("%s check: %w", k.Kind, err)
	}
	if err := c.validate(); err != nil {
		return fmt.Errorf("%s check: %w", k.Kind, err)
	}
	return nil
}

type kind struct {
	Kind string `json:"kind"`
}

type repositorySetting struct {
	kind
	Setting string `json:"setting"`
	Equals  any    `json:"equals"`
}

func (c *repositorySetting) validate() error {
	if c.Setting == "" || c.Equals == nil {
		return errors.New("needs setting and equals")
	}
	return nil
}

func (c *repositorySetting) run(_ context.Context, r *repository, _ Project) ([]string, error) {
	got, ok := r.settings[c.Setting]
	if !ok {
		return nil, fmt.Errorf("GitHub didn't return %s: the token may not be allowed to see it", c.Setting)
	}
	if !reflect.DeepEqual(got, c.Equals) {
		return []string{fmt.Sprintf("%s is %v, not %v", c.Setting, got, c.Equals)}, nil
	}
	return nil, nil
}

type branchRules struct {
	kind
	Branch       string   `json:"branch"`
	Require      []string `json:"require"`
	MergeMethods []string `json:"merge-methods"`
	Approvals    int      `json:"approvals"`
}

func (c *branchRules) validate() error {
	if c.Branch == "" || len(c.Require) == 0 {
		return errors.New("needs branch and require")
	}
	if len(c.MergeMethods) > 0 && !slices.Contains(c.Require, "pull_request") {
		return errors.New("merge-methods needs pull_request in require")
	}
	return nil
}

func (c *branchRules) run(ctx context.Context, r *repository, p Project) ([]string, error) {
	if len(p.RequiredChecks) == 0 {
		return nil, errors.New("the policy lists no required-checks for this project")
	}
	rules, err := r.branchRules(ctx, c.Branch)
	if err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return []string{fmt.Sprintf("no ruleset covers %s", c.Branch)}, nil
	}

	var problems, contexts []string
	have := map[string]bool{}
	mergeOK := false
	for _, rule := range rules {
		have[rule.Type] = true
		switch rule.Type {
		case "pull_request":
			if n := rule.Parameters.Approvals; n > c.Approvals {
				problems = append(problems, fmt.Sprintf("%s needs %d approval(s), not %d", c.Branch, n, c.Approvals))
			}
			// Every ruleset applies, so one that's strict enough will do.
			allowed := rule.Parameters.MergeMethods
			if len(allowed) > 0 && !slices.ContainsFunc(allowed, func(m string) bool { return !slices.Contains(c.MergeMethods, m) }) {
				mergeOK = true
			}
		case "required_status_checks":
			for _, s := range rule.Parameters.StatusChecks {
				contexts = append(contexts, s.Context)
			}
		}
	}
	for _, want := range c.Require {
		if !have[want] {
			problems = append(problems, fmt.Sprintf("%s has no %s rule", c.Branch, want))
		}
	}
	if len(c.MergeMethods) > 0 && have["pull_request"] && !mergeOK {
		problems = append(problems, fmt.Sprintf("%s allows other merge methods than %s", c.Branch, strings.Join(c.MergeMethods, ", ")))
	}
	if missing := without(p.RequiredChecks, contexts); len(missing) > 0 {
		problems = append(problems, fmt.Sprintf("%s doesn't require the check(s) %s", c.Branch, strings.Join(missing, ", ")))
	}
	if extra := without(contexts, p.RequiredChecks); len(extra) > 0 {
		problems = append(problems, fmt.Sprintf("%s requires check(s) the policy doesn't list: %s", c.Branch, strings.Join(extra, ", ")))
	}
	return problems, nil
}

// without returns the values of a that aren't in b.
func without(a, b []string) []string {
	var out []string
	for _, v := range a {
		if !slices.Contains(b, v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

type fileCheck struct {
	kind
	Path     string   `json:"path"`
	Contains []string `json:"contains"`
}

func (c *fileCheck) validate() error {
	if c.Path == "" {
		return errors.New("needs path")
	}
	return nil
}

func (c *fileCheck) run(ctx context.Context, r *repository, _ Project) ([]string, error) {
	files, err := r.files(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(files, c.Path) {
		return []string{"no " + c.Path}, nil
	}
	if len(c.Contains) == 0 {
		return nil, nil
	}
	data, err := r.read(ctx, c.Path)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, s := range c.Contains {
		if !strings.Contains(string(data), s) {
			problems = append(problems, fmt.Sprintf("%s doesn't mention %s", c.Path, s))
		}
	}
	return problems, nil
}

type workflowsMatch struct {
	kind
	Matches []string `json:"matches"`

	patterns []*regexp.Regexp
}

func (c *workflowsMatch) validate() error {
	if len(c.Matches) == 0 {
		return errors.New("needs matches")
	}
	for _, m := range c.Matches {
		re, err := regexp.Compile(m)
		if err != nil {
			return err
		}
		c.patterns = append(c.patterns, re)
	}
	return nil
}

func (c *workflowsMatch) run(ctx context.Context, r *repository, _ Project) ([]string, error) {
	flows, err := r.workflows(ctx)
	if err != nil {
		return nil, err
	}
	var values []string
	for _, f := range flows {
		walk(f.content, func(_ string, v any) {
			if s, ok := v.(string); ok {
				values = append(values, s)
			}
		})
	}
	var problems []string
	for _, re := range c.patterns {
		if !slices.ContainsFunc(values, re.MatchString) {
			problems = append(problems, fmt.Sprintf("no workflow has %s", re))
		}
	}
	return problems, nil
}

type workflowPermissions struct{ kind }

func (c *workflowPermissions) validate() error { return nil }

func (c *workflowPermissions) run(ctx context.Context, r *repository, _ Project) ([]string, error) {
	flows, err := r.workflows(ctx)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, f := range flows {
		switch perms := f.content["permissions"].(type) {
		case nil:
			if !everyJobHasPermissions(f) {
				problems = append(problems, f.name+" sets no permissions at the top, or on every job")
			}
		case string:
			if perms != "read-all" {
				problems = append(problems, fmt.Sprintf("%s gives every job %s", f.name, perms))
			}
		case map[string]any:
			for _, scope := range sortedKeys(perms) {
				if perms[scope] == "write" {
					problems = append(problems, fmt.Sprintf("%s gives every job %s: write", f.name, scope))
				}
			}
		default:
			return nil, fmt.Errorf("%s: can't read its permissions", f.name)
		}
	}
	return problems, nil
}

func everyJobHasPermissions(f workflow) bool {
	jobs, _ := f.content["jobs"].(map[string]any)
	for _, j := range jobs {
		if job, ok := j.(map[string]any); !ok || job["permissions"] == nil {
			return false
		}
	}
	return len(jobs) > 0
}

type workflowVersion struct {
	kind
	Env string `json:"env"`
	Min string `json:"min"`
}

func (c *workflowVersion) validate() error {
	if c.Env == "" || !semver.IsValid(c.Min) {
		return errors.New("needs env, and min as a version like v0.2.0")
	}
	return nil
}

func (c *workflowVersion) run(ctx context.Context, r *repository, _ Project) ([]string, error) {
	flows, err := r.workflows(ctx)
	if err != nil {
		return nil, err
	}
	var problems, versions []string
	for _, f := range flows {
		var found []string
		walk(f.content, func(key string, v any) {
			env, ok := v.(map[string]any)
			if key != "env" || !ok || env[c.Env] == nil {
				return
			}
			if s := fmt.Sprint(env[c.Env]); !slices.Contains(found, s) {
				found = append(found, s)
			}
		})
		slices.Sort(found)
		for _, v := range found {
			switch {
			case !semver.IsValid(v):
				problems = append(problems, fmt.Sprintf("%s: %s is %q, not a version", f.name, c.Env, v))
			case semver.Compare(v, c.Min) < 0:
				problems = append(problems, fmt.Sprintf("%s: %s is %s, older than %s", f.name, c.Env, v, c.Min))
			}
			if !slices.Contains(versions, v) {
				versions = append(versions, v)
			}
		}
	}
	switch {
	case len(versions) == 0:
		problems = append(problems, "no workflow sets "+c.Env)
	case len(versions) > 1:
		problems = append(problems, fmt.Sprintf("workflows set different %s: %s", c.Env, strings.Join(versions, ", ")))
	}
	return problems, nil
}

// walk calls visit for every value in a decoded YAML document, with the key
// it's under ("" for a list item).
func walk(v any, visit func(key string, v any)) {
	switch v := v.(type) {
	case map[string]any:
		for k, item := range v {
			visit(k, item)
			walk(item, visit)
		}
	case []any:
		for _, item := range v {
			visit("", item)
			walk(item, visit)
		}
	}
}

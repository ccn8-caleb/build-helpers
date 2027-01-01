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

// kind is the field every check has. Embedding it lets a check's strict decoding
// accept it.
type kind struct {
	Kind string `json:"kind"`
}

// repositorySetting is the repository-setting check.
type repositorySetting struct {
	kind
	Setting string `json:"setting"`
	Equals  any    `json:"equals"`
}

// validate needs both fields.
func (c *repositorySetting) validate() error {
	if c.Setting == "" || c.Equals == nil {
		return errors.New("needs setting and equals")
	}
	return nil
}

// run compares the setting. One GitHub left out is an error, not drift: it
// leaves out what the token may not see.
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

// branchRules is the branch-rules check.
type branchRules struct {
	kind
	Branch       string   `json:"branch"`
	Require      []string `json:"require"`
	MergeMethods []string `json:"merge-methods"`
	Approvals    int      `json:"approvals"`
}

// validate needs a branch and at least one rule type. Merge methods are part of
// the pull_request rule, so they need that one.
func (c *branchRules) validate() error {
	if c.Branch == "" || len(c.Require) == 0 {
		return errors.New("needs branch and require")
	}
	if len(c.MergeMethods) > 0 && !slices.Contains(c.Require, "pull_request") {
		return errors.New("merge-methods needs pull_request in require")
	}
	return nil
}

// run compares the branch's rules, put together from every ruleset, with what's
// required.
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

// fileCheck is the file check.
type fileCheck struct {
	kind
	Path     string   `json:"path"`
	Contains []string `json:"contains"`
}

// validate needs a path.
func (c *fileCheck) validate() error {
	if c.Path == "" {
		return errors.New("needs path")
	}
	return nil
}

// run looks for the file, and only reads it when it has to contain something.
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

// workflowsMatch is the workflows-match check.
type workflowsMatch struct {
	kind
	Matches []string `json:"matches"`

	patterns []*regexp.Regexp
}

// validate needs an expression, and compiles them all, so a bad one is an error
// in the policy.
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

// run looks for each expression in the text values of every workflow.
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

// workflowPermissions is the workflow-permissions check.
type workflowPermissions struct{ kind }

// validate accepts everything: the check has no fields.
func (c *workflowPermissions) validate() error { return nil }

// run looks at each workflow's top-level permissions, and at its jobs' when
// there are none.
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

// everyJobHasPermissions reports whether the workflow has jobs and each sets its
// own permissions.
func everyJobHasPermissions(f workflow) bool {
	jobs, _ := f.content["jobs"].(map[string]any)
	for _, j := range jobs {
		if job, ok := j.(map[string]any); !ok || job["permissions"] == nil {
			return false
		}
	}
	return len(jobs) > 0
}

// workflowVersion is the workflow-version check.
type workflowVersion struct {
	kind
	Env string `json:"env"`
	Min string `json:"min"`
}

// validate needs the variable's name and a version to compare with.
func (c *workflowVersion) validate() error {
	if c.Env == "" || !semver.IsValid(c.Min) {
		return errors.New("needs env, and min as a version like v0.2.0")
	}
	return nil
}

// run finds the variable in every env block, at any level of a workflow.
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

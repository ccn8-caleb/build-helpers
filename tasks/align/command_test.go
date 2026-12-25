package align

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run bh align check end to end: a policy on disk, and a fake
// GitHub API that only answers reads.

const projectsJSON = `{
  "owner": "acme",
  "branch": "development",
  "suites": {"web": {"name": "Web apps", "description": ""}, "ops": {"name": "Operations", "description": ""}},
  "profiles": {"app": "", "generated": ""},
  "projects": {
    "shop": {"name": "Shop", "suite": "web", "profile": "app", "required-checks": ["lint"]},
    "infra": {"name": "Infra", "suite": "ops", "profile": "app", "required-checks": ["lint"],
      "except": {"ruleset": "Private, and rulesets cost money."}},
    "profile": {"name": "Profile", "suite": "web", "profile": "generated", "generated-from": "shop"}
  },
  "excluded": {"old": "Superseded."}
}`

const rulesJSON = `{"rules": [
  {"id": "default-branch", "source": "docs/rules.md#settings", "profiles": ["app"], "fix": "auto",
   "checks": [{"kind": "repository-setting", "setting": "default_branch", "equals": "development"}]},
  {"id": "ruleset", "source": "docs/rules.md#settings", "profiles": ["app"], "fix": "auto",
   "checks": [{"kind": "branch-rules", "branch": "master", "require": ["pull_request", "deletion"], "merge-methods": ["merge"]}]},
  {"id": "pointer", "source": "docs/rules.md#files", "profiles": ["app"], "fix": "auto",
   "checks": [{"kind": "file", "path": "CLAUDE.md", "contains": ["build-rules"]}]},
  {"id": "ci", "source": "docs/rules.md#files", "profiles": ["app"], "fix": "brief",
   "checks": [{"kind": "workflow-permissions"}, {"kind": "workflow-version", "env": "BH_VERSION", "min": "v0.2.0"},
              {"kind": "workflows-match", "matches": ["\\bbh report summary\\b"]}]}
]}`

const goodWorkflow = `on: push
permissions: {contents: read}
env: {BH_VERSION: v0.10.0}
jobs:
  lint: {steps: [{run: bh report summary}]}
`

const goodRules = `[
  {"type": "deletion"},
  {"type": "pull_request", "parameters": {"required_approving_review_count": 0, "allowed_merge_methods": ["merge"]}},
  {"type": "required_status_checks", "parameters": {"required_status_checks": [{"context": "lint"}]}}
]`

type fakeRepo struct {
	settings, rules string
	files           map[string]string // nil: no development branch
}

func goodRepo() fakeRepo {
	return fakeRepo{
		settings: `{"default_branch": "development", "private": false}`,
		rules:    goodRules,
		files:    map[string]string{"CLAUDE.md": "Follow build-rules.", ".github/workflows/ci.yml": goodWorkflow, "docs/ci.yml": "x"},
	}
}

// organization, first in setup's owned, makes acme an organization.
const organization = "(organization)"

// setup writes the policy and starts the fake API.
func setup(t *testing.T, repos map[string]fakeRepo, owned ...string) *clitest.Env {
	t.Helper()
	env := clitest.New(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if r.URL.Path == "/users/acme" {
			kind := "User"
			if len(owned) > 0 && owned[0] == organization {
				kind = "Organization"
			}
			fmt.Fprintf(w, `{"type": %q}`, kind)
			return
		}
		if (r.URL.Path == "/user/repos" && !slices.Contains(owned, organization)) || (r.URL.Path == "/orgs/acme/repos" && slices.Contains(owned, organization)) {
			var out []string
			for _, n := range owned {
				if n == organization {
					continue
				}
				out = append(out, fmt.Sprintf(`{"name": %q, "owner": {"login": "Acme"}, "default_branch": %q, "archived": %t, "fork": %t}`,
					n, map[bool]string{true: "main", false: "development"}[n == "blog"], n == "old", n == "forked"))
			}
			out = append(out, `{"name": "theirs", "owner": {"login": "someone"}}`)
			fmt.Fprintf(w, "[%s]", strings.Join(out, ","))
			return
		}
		name, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/repos/acme/"), "/")
		repo, ok := repos[name]
		file, isFile := strings.CutPrefix(rest, "contents/")
		switch {
		case !ok:
			http.Error(w, "Not Found", http.StatusNotFound)
		case rest == "":
			fmt.Fprint(w, repo.settings)
		case rest == "rules/branches/master" && repo.rules == "":
			http.Error(w, "Upgrade to GitHub Pro", http.StatusForbidden)
		case rest == "rules/branches/master":
			fmt.Fprint(w, repo.rules)
		case rest == "git/trees/development" && repo.files != nil:
			var tree []map[string]string
			for f := range repo.files {
				tree = append(tree, map[string]string{"path": f, "type": "blob"})
			}
			json.NewEncoder(w).Encode(map[string]any{"tree": tree})
		case isFile && r.URL.Query().Get("ref") == "development":
			json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(repo.files[file])) + "\n"})
		default:
			http.Error(w, "Not Found", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	env.Set("GITHUB_API_URL", srv.URL)
	env.Set("GITHUB_TOKEN", "secret")
	writePolicy(t, env, projectsJSON, rulesJSON)
	return env
}

func writePolicy(t *testing.T, env *clitest.Env, projects, rules string) {
	t.Helper()
	for name, content := range map[string]string{
		"policy/projects.json": projects, "policy/rules.json": rules, "docs/rules.md": "# Rules\n## Settings\n## Files\n",
	} {
		p := filepath.Join(env.Dir(), name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func check(env *clitest.Env, args ...string) clitest.Result {
	return env.Run(Command(), append([]string{"align", "check", "--policy", filepath.Join(env.Dir(), "policy")}, args...)...)
}

func TestCheckAligned(t *testing.T) {
	env := setup(t, map[string]fakeRepo{"shop": goodRepo(), "infra": goodRepo()}, "shop", "infra", "profile", "old")
	r := check(env)
	env.Expect(r, 0)
	for _, want := range []string{
		"Operations\n  infra  aligned\n", "Web apps\n", "no rules for its profile, generated",
		"3 projects: 7 aligned, 0 drifted, 1 excepted, 0 unchecked",
	} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.Stdout)
		}
	}
	r = check(env, "infra", "--all")
	env.Expect(r, 0)
	if !strings.Contains(r.Stdout, "Private, and rulesets cost money.") {
		t.Errorf("--all doesn't show the exception's reason:\n%s", r.Stdout)
	}
}

func TestCheckDrift(t *testing.T) {
	shop := fakeRepo{
		settings: `{"default_branch": "master"}`,
		rules: `[{"type": "pull_request", "parameters": {"required_approving_review_count": 1, "allowed_merge_methods": ["merge", "squash"]}},
			{"type": "required_status_checks", "parameters": {"required_status_checks": [{"context": "build"}]}}]`,
		files: map[string]string{
			"CLAUDE.md":                  "Nothing here.",
			".github/workflows/a.yml":    "permissions: write-all\nenv: {BH_VERSION: v0.1.9}\n# bh report summary\n",
			".github/workflows/b.yaml":   "permissions: {contents: write}\njobs: {x: {env: {BH_VERSION: latest}}}\n",
			".github/workflows/c.yml":    "jobs: {x: {permissions: {}}, y: {steps: []}}\n",
			".github/workflows/jobs.yml": "jobs: {x: {permissions: {pages: write}}}\n",
		},
	}
	env := setup(t, map[string]fakeRepo{"shop": shop}, "shop")
	r := check(env, "shop")
	env.Expect(r, 1)
	for _, want := range []string{
		"default_branch is master, not development",
		"master needs 1 approval(s), not 0", "master has no deletion rule", "master allows other merge methods than merge",
		"master doesn't require the check(s) lint", "requires check(s) the policy doesn't list: build",
		"CLAUDE.md doesn't mention build-rules",
		"a.yml gives every job write-all", "b.yaml gives every job contents: write", "c.yml sets no permissions",
		"a.yml: BH_VERSION is v0.1.9, older than v0.2.0", `b.yaml: BH_VERSION is "latest", not a version`,
		"workflows set different BH_VERSION", `no workflow has \bbh report summary\b`,
		"4 drifted",
	} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.Stdout)
		}
	}
	if strings.Contains(r.Stdout, "jobs.yml") {
		t.Errorf("a workflow with permissions on every job is fine:\n%s", r.Stdout)
	}
}

func TestCheckMissingThings(t *testing.T) {
	shop := goodRepo()
	shop.rules, shop.files = "[]", map[string]string{"README.md": ""}
	env := setup(t, map[string]fakeRepo{"shop": shop})
	r := check(env, "shop")
	env.Expect(r, 1)
	for _, want := range []string{"no ruleset covers master", "no CLAUDE.md", "no workflow sets BH_VERSION"} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.Stdout)
		}
	}
}

// What bh can't read is unchecked, never aligned.
func TestCheckUnchecked(t *testing.T) {
	infra := goodRepo()
	infra.settings, infra.files = `{}`, nil
	shop := goodRepo()
	shop.rules = ""
	shop.files[".github/workflows/ci.yml"] = "a: [unclosed"
	env := setup(t, map[string]fakeRepo{"infra": infra, "shop": shop}, "infra")
	r := check(env, "-o", "json")
	env.Expect(r, 1)
	var rep Report
	if err := json.Unmarshal([]byte(r.Stdout), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Schema != 1 || rep.Count(Unchecked) != 5 || rep.Count(Aligned) != 2 || rep.Count(Drifted) != 0 {
		t.Errorf("%s\n%s", rep.Totals(), r.Stdout)
	}
	for _, want := range []string{"didn't return default_branch", "no development branch", "403 Forbidden", "ci.yml"} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.Stdout)
		}
	}

	env = setup(t, nil)
	r = check(env, "--suite", "web")
	env.Expect(r, 1)
	if !strings.Contains(r.Stdout, "no such repository, or the token can't read it") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
	r = check(env)
	if !strings.Contains(r.Stdout, "the token lists no repositories of acme") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
}

func TestCheckUndeclaredMarkdown(t *testing.T) {
	shop := goodRepo()
	shop.settings = `{"default_branch": "a|b"}`
	env := setup(t, map[string]fakeRepo{"shop": shop, "infra": goodRepo()}, "shop", "infra", "surprise")
	r := check(env, "--format", "markdown")
	env.Expect(r, 1)
	for _, want := range []string{
		"### Alignment: some projects need attention", "| Web apps | Shop | 3 | 1 | 0 | 0 |",
		`| Shop | default-branch | drifted | default_branch is a\|b, not development | auto |`,
		"In neither projects nor excluded: surprise",
	} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.Stdout)
		}
	}
	if strings.Contains(r.Stdout, "theirs") {
		t.Error("someone else's repository is reported")
	}
	r = check(env, "infra", "--format", "markdown")
	env.Expect(r, 0)
	if !strings.Contains(r.Stdout, "every project follows the policy") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
}

func TestCheckOrganization(t *testing.T) {
	repos := map[string]fakeRepo{"shop": goodRepo(), "infra": goodRepo()}
	env := setup(t, repos, organization, "shop", "infra")
	env.Expect(check(env), 0)

	env = setup(t, repos, organization, "shop", "infra", "surprise")
	r := check(env)
	env.Expect(r, 1)
	if !strings.Contains(r.Stdout, "In neither projects nor excluded: surprise") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}
}

func TestCheckUsage(t *testing.T) {
	env := setup(t, nil)
	for _, args := range [][]string{{"nope"}, {"--suite", "nope"}, {"--suite", "web", "shop"}, {"--format", "xml"}} {
		env.Expect(check(env, args...), 2)
	}
	env.Set("GITHUB_TOKEN", "")
	env.Expect(check(env), 2)
}

func TestBadPolicy(t *testing.T) {
	env := setup(t, nil)
	for name, tt := range map[string]struct{ projects, rules, want string }{
		"unknown field":     {strings.Replace(projectsJSON, `"owner"`, `"ownr"`, 1), rulesJSON, `unknown field "ownr"`},
		"trailing data":     {projectsJSON + "{}", rulesJSON, "unexpected data"},
		"empty":             {"{}", `{"rules": []}`, "no rules"},
		"suite":             {strings.Replace(projectsJSON, `"suite": "ops"`, `"suite": "x"`, 1), rulesJSON, `unknown suite "x"`},
		"profile":           {strings.Replace(projectsJSON, `"profile": "generated"`, `"profile": "x"`, 1), rulesJSON, `unknown profile "x"`},
		"generated from":    {strings.Replace(projectsJSON, `"generated-from": "shop"`, `"generated-from": "x"`, 1), rulesJSON, `unknown project "x"`},
		"exception":         {strings.Replace(projectsJSON, `{"ruleset": `, `{"rulset": `, 1), rulesJSON, `exception for "rulset"`},
		"no reason":         {strings.Replace(projectsJSON, "Private, and rulesets cost money.", " ", 1), rulesJSON, "exception for ruleset has no reason"},
		"covered, excluded": {strings.Replace(projectsJSON, `"old"`, `"shop"`, 1), rulesJSON, "also in excluded"},
		"excluded reason":   {strings.Replace(projectsJSON, "Superseded.", "", 1), rulesJSON, "excluded old: no reason"},
		"source heading":    {projectsJSON, strings.Replace(rulesJSON, "#files", "#gone", 1), "no heading #gone"},
		"source file":       {projectsJSON, strings.Replace(rulesJSON, "docs/rules.md#files", "docs/x.md#files", 1), "no such file"},
		"source form":       {projectsJSON, strings.Replace(rulesJSON, "docs/rules.md#files", "docs/rules.md", 1), "must be a file and a heading"},
		"fix":               {projectsJSON, strings.Replace(rulesJSON, `"brief"`, `"magic"`, 1), "fix must be"},
		"twice":             {projectsJSON, strings.Replace(rulesJSON, `"id": "pointer"`, `"id": "ci"`, 1), "listed twice"},
		"rule profile":      {projectsJSON, strings.Replace(rulesJSON, `["app"]`, `["x"]`, 1), `unknown profile "x"`},
	} {
		writePolicy(t, env, tt.projects, tt.rules)
		r := check(env)
		if r.Code != 1 || !strings.Contains(r.Stderr, tt.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", name, r.Code, r.Stderr, tt.want)
		}
	}
	os.RemoveAll(filepath.Join(env.Dir(), "policy"))
	env.Expect(check(env), 1)
}

func TestCompletion(t *testing.T) {
	env := setup(t, nil)
	policy := filepath.Join(env.Dir(), "policy")
	r := env.Run(Command(), "__complete", "align", "check", "--policy", policy, "")
	if !strings.Contains(r.Stdout, "infra\n") {
		t.Errorf("repositories: %q", r.Stdout)
	}
	r = env.Run(Command(), "__complete", "align", "check", "--policy", policy, "--suite", "")
	if !strings.Contains(r.Stdout, "ops\n") {
		t.Errorf("suites: %q", r.Stdout)
	}
	r = env.Run(Command(), "__complete", "align", "check", "--policy", "/nope", "")
	if strings.Contains(r.Stdout, "infra") {
		t.Errorf("without a policy: %q", r.Stdout)
	}
}

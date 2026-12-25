package align

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

func TestInit(t *testing.T) {
	env := setup(t, map[string]fakeRepo{"shop": goodRepo()}, "shop", "infra", "blog", "old", "forked")
	dir := filepath.Join(env.Dir(), "new", `our "policy"`)
	run := func(args ...string) clitest.Result {
		return env.Run(Command(), append([]string{"align", "init", "--policy", dir}, args...)...)
	}
	r := run("--owner", "acme")
	env.Expect(r, 0)
	if got := strings.Count(r.Stdout, "\n"); got != len(starterFiles) {
		t.Errorf("printed %d paths:\n%s", got, r.Stdout)
	}
	p, err := LoadPolicy(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := sortedKeys(p.Projects); !slices.Equal(got, []string{"blog", "infra", "shop"}) {
		t.Errorf("projects = %v", got)
	}
	if p.Excluded["old"] != "Archived." || p.Excluded["forked"] != "A fork." {
		t.Errorf("excluded = %v", p.Excluded)
	}
	if p.Branch != "development" || len(p.Rules) != 3 {
		t.Errorf("branch %q, %d rules", p.Branch, len(p.Rules))
	}

	// The policy it writes works with check: shop has no README.
	r = env.Run(Command(), "align", "check", "--policy", dir, "shop")
	env.Expect(r, 1)
	if !strings.Contains(r.Stdout, "no README.md") || !strings.Contains(r.Stdout, "2 aligned, 1 drifted") {
		t.Errorf("stdout:\n%s", r.Stdout)
	}

	before, _ := os.ReadFile(filepath.Join(dir, "projects.json"))
	r = run("--owner", "other", "--blank")
	env.Expect(r, 1)
	after, _ := os.ReadFile(filepath.Join(dir, "projects.json"))
	if !strings.Contains(r.Stderr, "projects.json already exists") || string(before) != string(after) {
		t.Errorf("overwrote, or didn't say why not: %s", r.Stderr)
	}
}

// One file in the way stops it before it writes the others.
func TestInitWritesAllOrNothing(t *testing.T) {
	env := setup(t, nil)
	dir := filepath.Join(env.Dir(), "docs")
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("mine"), 0o644)
	r := env.Run(Command(), "align", "init", "--policy", dir, "--owner", "acme", "--blank")
	env.Expect(r, 1)
	if _, err := os.Stat(filepath.Join(dir, "projects.json")); err == nil {
		t.Error("wrote projects.json")
	}
}

func TestInitBlankAndErrors(t *testing.T) {
	env := setup(t, nil, "old", "forked")
	dir := filepath.Join(env.Dir(), "blank")
	r := env.Run(Command(), "align", "init", "--policy", dir, "--owner", "acme")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "archived or a fork") {
		t.Errorf("stderr: %s", r.Stderr)
	}

	env.Set("GITHUB_TOKEN", "")
	env.Expect(env.Run(Command(), "align", "init", "--policy", dir, "--owner", "acme"), 2)
	env.Expect(env.Run(Command(), "align", "init", "--policy", dir), 2)
	env.Expect(env.Run(Command(), "align", "init", "--policy", dir, "--owner", "acme/shop", "--blank"), 2)

	env.Expect(env.Run(Command(), "align", "init", "--policy", dir, "--owner", "acme", "--blank", "--branch", "trunk"), 0)
	p, err := LoadPolicy(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "trunk" || p.Projects["my-repository"].Name == "" {
		t.Errorf("policy = %+v", p)
	}

	env = setup(t, nil)
	r = env.Run(Command(), "align", "init", "--policy", filepath.Join(env.Dir(), "x"), "--owner", "acme")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "the token lists no repositories") {
		t.Errorf("stderr: %s", r.Stderr)
	}
}

// The schemas are written by hand, so check they have exactly the fields bh
// reads.
func TestSchemasMatch(t *testing.T) {
	type object struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	read := func(name string, path ...string) object {
		t.Helper()
		raw, err := starter.ReadFile("starter/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range path {
			var m map[string]json.RawMessage
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			raw = m[key]
		}
		var o object
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("%s %v: %v", name, path, err)
		}
		return o
	}
	same := func(name string, o object, v any) {
		t.Helper()
		var fields []string
		var add func(reflect.Type)
		add = func(typ reflect.Type) {
			for i := range typ.NumField() {
				f := typ.Field(i)
				tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if f.Anonymous {
					add(f.Type)
				} else if tag != "" && tag != "-" {
					fields = append(fields, tag)
				}
			}
		}
		add(reflect.TypeOf(v))
		slices.Sort(fields)
		if got := sortedKeys(o.Properties); !slices.Equal(got, fields) {
			t.Errorf("%s: the schema has %v, bh reads %v", name, got, fields)
		}
		for _, r := range o.Required {
			if !slices.Contains(fields, r) {
				t.Errorf("%s: requires unknown field %s", name, r)
			}
		}
	}
	same("policy", read("projects.schema.json"), Policy{})
	same("suite", read("projects.schema.json", "properties", "suites", "additionalProperties"), Suite{})
	same("project", read("projects.schema.json", "properties", "projects", "additionalProperties"), Project{})
	same("rules", read("rules.schema.json"), rulesFile{})
	same("rule", read("rules.schema.json", "properties", "rules", "items"), Rule{})

	raw, _ := starter.ReadFile("starter/rules.schema.json")
	var s struct {
		Definitions struct {
			Check struct {
				OneOf []object `json:"oneOf"`
			} `json:"check"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]any{
		"repository-setting": repositorySetting{}, "branch-rules": branchRules{}, "file": fileCheck{},
		"workflows-match": workflowsMatch{}, "workflow-permissions": workflowPermissions{}, "workflow-version": workflowVersion{},
	}
	for _, o := range s.Definitions.Check.OneOf {
		var k struct {
			Const string `json:"const"`
		}
		json.Unmarshal(o.Properties["kind"], &k)
		v, ok := kinds[k.Const]
		if !ok {
			t.Errorf("schema has unknown kind %q", k.Const)
			continue
		}
		same(k.Const, o, v)
		delete(kinds, k.Const)
	}
	if len(kinds) > 0 {
		t.Errorf("kinds missing from the schema: %v", sortedKeys(kinds))
	}
}

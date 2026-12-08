package terraform

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const samplePlan = `{
  "format_version": "1.2",
  "resource_changes": [
    {"address": "aws_s3_bucket.logs",      "change": {"actions": ["create"]}},
    {"address": "aws_iam_role.app",        "change": {"actions": ["update"]}},
    {"address": "aws_instance.web",        "change": {"actions": ["delete", "create"]}},
    {"address": "aws_instance.blue",       "change": {"actions": ["create", "delete"]}},
    {"address": "aws_sqs_queue.old",       "change": {"actions": ["delete"]}},
    {"address": "aws_vpc.main",            "change": {"actions": ["no-op"]}},
    {"address": "data.aws_ami.ubuntu",     "change": {"actions": ["read"]}}
  ]
}`

func TestSummarize(t *testing.T) {
	s, err := Summarize(strings.NewReader(samplePlan))
	if err != nil {
		t.Fatal(err)
	}
	want := &Summary{
		Create:  []string{"aws_s3_bucket.logs"},
		Update:  []string{"aws_iam_role.app"},
		Replace: []string{"aws_instance.web", "aws_instance.blue"},
		Delete:  []string{"aws_sqs_queue.old"},
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("Summarize() = %+v, want %+v", s, want)
	}
	if s.Destroys() != 3 {
		t.Errorf("Destroys() = %d, want 3", s.Destroys())
	}
	if md := s.Markdown(); !strings.Contains(md, "1 to add, 1 to change, 2 to replace, 1 to destroy") ||
		!strings.Contains(md, "[!WARNING]") {
		t.Errorf("Markdown() missing counts or warning:\n%s", md)
	}
}

func TestSummarizeNoChanges(t *testing.T) {
	s, err := Summarize(strings.NewReader(`{"format_version":"1.2","resource_changes":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Text() != "No changes.\n" {
		t.Errorf("Text() = %q", s.Text())
	}
}

func TestSummarizeRejectsNonPlan(t *testing.T) {
	if _, err := Summarize(strings.NewReader(`{"foo": 1}`)); err == nil {
		t.Error("expected an error for non-plan JSON")
	}
}

func TestModuleDirs(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{
		"main.tf",
		"modules/net/main.tf",
		"modules/net/vars.tf",
		"envs/prod/main.tf",
		"envs/prod/.terraform/modules/x/main.tf", // provider/module cache: skipped
		"docs/README.md",
	} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ModuleDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{root, filepath.Join(root, "envs/prod"), filepath.Join(root, "modules/net")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ModuleDirs() = %v, want %v", got, want)
	}
}

func TestTestDirs(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{
		"modules/net/main.tf",
		"modules/net/tests/net.tftest.hcl", // tests folder
		"modules/dns/main.tf",
		"modules/dns/dns.tftest.json", // next to the .tf files
		"modules/untested/main.tf",
		"envs/prod/main.tf",
		"envs/prod/.terraform/modules/x/main.tf",
		"envs/prod/.terraform/modules/x/tests/x.tftest.hcl", // cache: skipped
		"docs/tests/stray.tftest.hcl",                       // no .tf files: not a module
	} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := TestDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "modules/dns"), filepath.Join(root, "modules/net")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TestDirs() = %v, want %v", got, want)
	}
	if _, err := TestDirs(filepath.Join(root, "missing")); err == nil {
		t.Error("TestDirs of a missing root: no error")
	}
}

package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
)

func TestCommandWords(t *testing.T) {
	for _, tt := range []struct {
		argv    string
		words   string
		omitted int
		name    string
	}{
		{"terraform test -filter=tests/a.tftest.hcl -verbose", "terraform test -filter=tests/a.tftest.hcl -verbose", 0, "terraform test"},
		// A safe flag's value is kept; any other value isn't.
		{"terraform plan -var token=s3cret -var-file prod.tfvars", "terraform plan -var -var-file=prod.tfvars", 1, "terraform plan"},
		// terraform's name is the subcommand, whatever comes before or after.
		{"terraform -chdir=infra plan -out tf.plan", "terraform -chdir=infra plan -out=tf.plan", 0, "terraform plan"},
		{"tofu apply tf.plan", "tofu apply", 1, "tofu apply"},
		{"terraform state list module.eks", "terraform state list", 1, "terraform state list"},
		{"terraform -chdir=/a:b plan", "terraform -chdir plan", 1, "terraform plan"},
		{"/usr/bin/kubectl rollout status deploy/api -n prod", "kubectl rollout status deploy/api -n=prod", 0, "kubectl rollout status deploy/api"},
		{"kubectl -n prod --context=eks get pods -l app=api", "kubectl -n=prod --context=eks get pods -l=app=api", 0, "kubectl get pods"},
		// A URL as a safe flag's value can hold credentials.
		{"kubectl apply -f https://user:pass@example.com/x.yaml", "kubectl apply -f", 1, "kubectl apply"},
		// A one-dash flag of more than one letter may have its value attached.
		{"mysql -pS3cret -h db", "mysql -h", 2, "mysql"},
		{"kubectl -nprod get pods", "kubectl", 3, "kubectl"},
		{"curl https://user:pass@example.com/x -o out", "curl -o", 2, "curl"},
		{"helm upgrade api ./chart --set image.tag=1.2 --version 1.4.0", "helm upgrade api --set --version=1.4.0", 2, "helm upgrade api"},
		{"sh -c echo hi", "sh -c", 2, "sh"},
		// After --, the flags may be another program's.
		{"go test -run TestA -- -run X", "go test -run=TestA --", 2, "go test"},
		{"make", "make", 0, "make"},
	} {
		words, omitted := CommandWords(strings.Fields(tt.argv))
		if strings.Join(words, " ") != tt.words || omitted != tt.omitted {
			t.Errorf("CommandWords(%s) = %q, %d; want %q, %d", tt.argv, words, omitted, tt.words, tt.omitted)
		}
		if got := Name(strings.Fields(tt.argv)); got != tt.name {
			t.Errorf("Name(%s) = %q, want %q", tt.argv, got, tt.name)
		}
	}
	if words, n := CommandWords(nil); words != nil || n != 0 {
		t.Errorf("CommandWords(nil) = %q, %d", words, n)
	}
}

func TestAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out", "report.json")
	at := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	a := Record{Name: "terraform test", Command: []string{"terraform", "test"}, Dir: ".", Started: at,
		DurationMS: 1500, Outcome: OK, Summary: map[string]int{"passed": 3, "failed": 0}, BhVersion: "0.1.18"}
	b := Record{Name: "smoke", Command: []string{"sh", "-c"}, OmittedArgs: 1, Dir: ".", Started: at,
		RunID: "5f0c9a2e7d41b388", ExitCode: 143, Outcome: Failed, Signal: "SIGTERM", BhVersion: "0.1.18",
		BhBuild: "1043b47c2a1e", CI: &CI{Platform: "github", Job: "check"}}
	if err := Append(path, a); err != nil {
		t.Fatal(err)
	}
	if err := Append(path, b); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != Schema || !reflect.DeepEqual(doc.Records, []Record{a, b}) {
		t.Errorf("report:\n%s", data)
	}
	// The field names are the format's contract.
	for _, want := range []string{`"schema": 1`, `"duration_ms": 1500`, `"exit_code": 143`, `"run_id": "5f0c9a2e7d41b388"`, `"signal": "SIGTERM"`, `"bh_build": "1043b47c2a1e"`, `"omitted_args": 1`, `"bh_version"`, `"started": "2026-12-10T09:30:00Z"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("report lacks %s:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), `"error"`) || strings.Count(string(data), `"signal"`) != 1 || strings.Count(string(data), `"ci"`) != 1 {
		t.Errorf("empty fields aren't left out:\n%s", data)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".bh-report-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}

	// An empty file is a new report.
	empty := filepath.Join(t.TempDir(), "empty.json")
	os.WriteFile(empty, []byte("\n"), 0o644)
	if err := Append(empty, a); err != nil {
		t.Errorf("empty file: %v", err)
	}
}

// TestAppendUnfinished: a finished record takes the place of its own run's
// unfinished one, and of no other.
func TestAppendUnfinished(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	killed := Record{Name: "apply", RunID: "a", Outcome: Unfinished, ExitCode: -1}
	started := Record{Name: "test", RunID: "b", Outcome: Unfinished, ExitCode: -1}
	other := Record{Name: "lint", RunID: "c", Outcome: OK}
	ended := Record{Name: "test", RunID: "b", Outcome: Failed, ExitCode: 1, OutOfMemory: true}
	next := Record{Name: "plan", RunID: "b", Outcome: OK}
	for _, r := range []Record{killed, started, other, ended, next} {
		if err := Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(path, data)
	if err != nil || !reflect.DeepEqual(doc.Records, []Record{killed, ended, other, next}) {
		t.Errorf("%v\n%s", err, data)
	}
	for _, want := range []string{`"outcome": "unfinished"`, `"exit_code": -1`, `"out_of_memory": true`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("no %s in the file", want)
		}
	}
}

func TestAppendRefuses(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"notes.json": "these are my notes",
		"v2.json":    `{"schema": 2, "records": []}`,
	} {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte(content), 0o644)
		err := Append(path, Record{Name: "x"})
		if err == nil || !strings.Contains(err.Error(), "not overwriting it") {
			t.Errorf("%s: %v", name, err)
		}
		if data, _ := os.ReadFile(path); string(data) != content {
			t.Errorf("%s was changed: %s", name, data)
		}
	}
	if err := Append(dir, Record{}); err == nil {
		t.Error("appending to a directory worked")
	}
}

func TestCIOf(t *testing.T) {
	if CIOf(ci.Env{Platform: ci.Local}) != nil {
		t.Error("a local run has a ci block")
	}
	env := ci.Env{Platform: ci.GitHub, Build: "212", Job: "check", SHA: "abc", Ref: "development", URL: "https://x/runs/1"}
	want := &CI{Platform: "github", Pipeline: "212", Job: "check", Commit: "abc", Ref: "development", URL: "https://x/runs/1"}
	if got := CIOf(env); !reflect.DeepEqual(got, want) {
		t.Errorf("CIOf = %+v", got)
	}
}

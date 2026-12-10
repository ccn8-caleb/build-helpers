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
		{"terraform test -filter=tests/a.tftest.hcl -verbose", "terraform test -filter -verbose", 1, "terraform test"},
		{"/usr/bin/kubectl rollout status deploy/api -n prod", "kubectl rollout status deploy/api -n", 1, "kubectl rollout status deploy/api"},
		// A value that may be a secret ends the leading words.
		{"curl https://user:pass@example.com/x -o out", "curl -o", 2, "curl"},
		// A path starting with "." isn't a plain word either.
		{"helm upgrade api ./chart --set image.tag=1.2", "helm upgrade api --set", 2, "helm upgrade api"},
		{"terraform plan -var token=s3cret", "terraform plan -var", 1, "terraform plan"},
		{"sh -c echo hi", "sh -c", 2, "sh"},
		{"go test -- -run X", "go test -- -run", 1, "go test"},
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
		ExitCode: 4, Outcome: Failed, BhVersion: "0.1.18", CI: &CI{Platform: "github", Job: "check"}}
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
	for _, want := range []string{`"schema": 1`, `"duration_ms": 1500`, `"exit_code": 4`, `"omitted_args": 1`, `"bh_version"`, `"started": "2026-12-10T09:30:00Z"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("report lacks %s:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), `"error"`) || strings.Count(string(data), `"ci"`) != 1 {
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

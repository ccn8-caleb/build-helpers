// Package report writes bh's run reports: a JSON document of records, one
// per command a step ran, that later steps and jobs read (decision 004).
//
// A report is a [Document] with a schema version and a list of [Record]s.
// [Append] adds records to a report file, creating it if needed, so every
// step of a job can share one file:
//
//	{
//	  "schema": 1,
//	  "records": [
//	    {"name": "terraform test", "command": ["terraform", "test", "-filter"], "dir": "modules/aws/eks",
//	     "started": "2026-12-10T09:14:02Z", "duration_ms": 4210, "exit_code": 0, "outcome": "ok",
//	     "summary": {"passed": 3, "failed": 0}, "bh_version": "0.1.18", "ci": {"platform": "github", ...}}
//	  ]
//	}
//
// Records never hold flag values or arguments that may carry secrets:
// [CommandWords] keeps a command's leading words and its flag names only.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
)

// Schema is the version of the report format this bh writes. A report
// with another version is left alone rather than rewritten.
const Schema = 1

// Outcomes of a record.
const (
	OK     = "ok"     // the command ran and exited 0
	Failed = "failed" // the command ran and exited non-zero
	Error  = "error"  // the command couldn't be started (not found, say)
)

// Document is a report file.
type Document struct {
	Schema  int      `json:"schema"`
	Records []Record `json:"records"`
}

// Record is one command run.
type Record struct {
	// Name is the step's name: --name, or the command's leading words.
	Name string `json:"name"`
	// Command is the command's leading words and flag names, from
	// [CommandWords]; OmittedArgs counts the arguments left out.
	Command     []string `json:"command"`
	OmittedArgs int      `json:"omitted_args,omitempty"`
	// Dir is the directory the command ran in, as given ("." for the
	// current one).
	Dir        string    `json:"dir"`
	Started    time.Time `json:"started"`
	DurationMS int64     `json:"duration_ms"`
	ExitCode   int       `json:"exit_code"`
	Outcome    string    `json:"outcome"`
	// Error says why the command couldn't be started, with Outcome Error.
	Error string `json:"error,omitempty"`
	// Summary is a tool's own summary when bh recognises one, such as
	// terraform test's counts.
	Summary   map[string]int `json:"summary,omitempty"`
	BhVersion string         `json:"bh_version"`
	CI        *CI            `json:"ci,omitempty"`
}

// CI is the pipeline a record was made in. It's left out of records made
// outside CI.
type CI struct {
	Platform string `json:"platform"`
	Pipeline string `json:"pipeline,omitempty"`
	Job      string `json:"job,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Ref      string `json:"ref,omitempty"`
	URL      string `json:"url,omitempty"`
}

// CIOf turns the detected CI context into a record's, or nil outside CI.
func CIOf(env ci.Env) *CI {
	if env.Platform == ci.Local {
		return nil
	}
	return &CI{Platform: env.Platform, Pipeline: env.Build, Job: env.Job, Commit: env.SHA, Ref: env.Ref, URL: env.URL}
}

// Append adds records to the report at path, creating it (and its
// directory) if it doesn't exist. It refuses a file that isn't a report,
// or is one of another schema version, rather than overwrite it. The new
// file replaces the old one in one rename, so a reader never sees half a
// report; two processes appending at the same moment can still lose one
// of their writes.
func Append(path string, records ...Record) error {
	doc := Document{Schema: Schema}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("reading report %s: %w", path, err)
	case len(strings.TrimSpace(string(data))) > 0:
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("report %s isn't a bh report (%v); not overwriting it", path, err)
		}
		if doc.Schema != Schema {
			return fmt.Errorf("report %s has schema %d, this bh writes %d; not overwriting it", path, doc.Schema, Schema)
		}
	}
	doc.Records = append(doc.Records, records...)
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("writing report %s: %w", path, err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bh-report-*")
	if err != nil {
		return fmt.Errorf("writing report %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(out, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("writing report %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing report %s: %w", path, err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("writing report %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing report %s: %w", path, err)
	}
	return nil
}

// plainWord is a leading command word that's safe to record: a subcommand
// or a resource like deploy/api. Anything with "=", "@", ":" or spaces
// (key=value pairs, URLs with credentials, image references) ends the
// leading words.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// CommandWords returns what a record may say about a command line: the
// program's name, the plain words that follow it up to the first flag or
// the first word that isn't plain, and the names of its flags without
// their values. It also returns how many arguments it left out. Flag
// values and later arguments can carry secrets (`-var`, tokens, URLs with
// credentials), and which words are a flag's value can't be told without
// knowing every tool, so all of them are left out.
//
// For example, `terraform test -filter=tests/a.tftest.hcl -verbose` gives
// terraform, test, -filter, -verbose, and `kubectl rollout status
// deploy/api -n prod` gives kubectl, rollout, status, deploy/api, -n
// (with prod left out).
func CommandWords(argv []string) ([]string, int) {
	if len(argv) == 0 {
		return nil, 0
	}
	words := []string{filepath.Base(argv[0])}
	omitted := 0
	leading := true
	for _, a := range argv[1:] {
		switch {
		case a == "--" || a == "-":
			words = append(words, a)
		case strings.HasPrefix(a, "-"):
			leading = false
			name, _, hasValue := strings.Cut(a, "=")
			words = append(words, name)
			if hasValue {
				omitted++
			}
		case leading && plainWord.MatchString(a):
			words = append(words, a)
		default:
			leading = false
			omitted++
		}
	}
	return words, omitted
}

// Name is the default step name for a command: its program and leading
// plain words, such as "terraform test" or "kubectl rollout status
// deploy/api".
func Name(argv []string) string {
	words, _ := CommandWords(argv)
	var name []string
	for _, w := range words {
		if strings.HasPrefix(w, "-") {
			break
		}
		name = append(name, w)
	}
	return strings.Join(name, " ")
}

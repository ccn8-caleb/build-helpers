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
//	    {"name": "terraform test", "run_id": "5f0c9a2e7d41b388", "command": ["terraform", "test"], "dir": "modules/aws/eks",
//	     "started": "2026-12-10T09:14:02Z", "duration_ms": 4210, "exit_code": 0, "outcome": "ok",
//	     "summary": {"passed": 3, "failed": 0}, "bh_version": "0.1.18", "bh_build": "1043b47c2a1e",
//	     "ci": {"platform": "github", ...}}
//	  ]
//	}
//
// Records never hold flag values or arguments that may carry secrets:
// [CommandWords] keeps a command's leading words, its flag names, and the
// values of the flags bh knows are safe.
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
	OK      = "ok"      // the command ran and exited 0
	Changes = "changes" // it passed and reported changes: terraform plan -detailed-exitcode's exit 2
	Failed  = "failed"  // the command ran and exited non-zero, or was killed
	Error   = "error"   // the command couldn't be started (not found, say)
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
	// RunID is shared by the records of one bh run, so the directories of
	// an --each run can be told from another run of the same name.
	RunID string `json:"run_id"`
	// Command is the command's leading words and flag names, from
	// [CommandWords]; OmittedArgs counts the arguments left out.
	Command     []string `json:"command"`
	OmittedArgs int      `json:"omitted_args,omitempty"`
	// Dir is the directory the command ran in, as given ("." for the
	// current one).
	Dir        string    `json:"dir"`
	Started    time.Time `json:"started"`
	DurationMS int64     `json:"duration_ms"`
	// ExitCode is the command's exit code, or 128 plus the signal's
	// number when a signal ended it, as a shell reports it.
	ExitCode int    `json:"exit_code"`
	Outcome  string `json:"outcome"`
	// Signal names the signal that ended the command, such as SIGTERM.
	Signal string `json:"signal,omitempty"`
	// Error says why the command couldn't be started, with Outcome Error.
	Error string `json:"error,omitempty"`
	// Summary is a tool's own summary when bh recognises one, such as
	// terraform test's counts.
	Summary   map[string]int `json:"summary,omitempty"`
	BhVersion string         `json:"bh_version"`
	// BhBuild is the commit bh was built from (with "-modified" for
	// uncommitted changes), or its release tag when that's all it knows.
	BhBuild string `json:"bh_build,omitempty"`
	CI      *CI    `json:"ci,omitempty"`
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
	default:
		if doc, err = Parse(path, data); err != nil {
			return fmt.Errorf("%w; not overwriting it", err)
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

// Parse reads a report from data, read from path (which only names it in
// errors). Empty data is an empty report; anything else must be a bh
// report of this [Schema].
func Parse(path string, data []byte) (Document, error) {
	doc := Document{Schema: Schema}
	if len(strings.TrimSpace(string(data))) == 0 {
		return doc, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return Document{}, fmt.Errorf("report %s isn't a bh report (%v)", path, err)
	}
	if doc.Schema != Schema {
		return Document{}, fmt.Errorf("report %s has schema %d, this bh writes %d", path, doc.Schema, Schema)
	}
	return doc, nil
}

// CommandWords returns what a record may say about a command line, and
// how many arguments it left out. Flag values and arguments can carry
// secrets (`-var`, tokens, URLs with credentials), and which words are a
// flag's value can't be told without knowing the tool, so a record keeps
// only:
//
//   - the program's name and the plain words after it, up to the first
//     word that isn't plain or a flag bh doesn't know. For terraform and
//     tofu that's the subcommand alone (`terraform apply tf.plan` keeps
//     apply), or two words for the ones that take another (`state list`).
//   - flag names without their values: `--name`, a one-letter `-n`, and
//     `-name` only for tools whose flags all look like that (terraform,
//     tofu, go). Elsewhere `-pS3cret` may be a short flag with its value
//     attached, so it's left out.
//   - the value of a flag bh knows to be safe for the tool, such as
//     terraform's -filter and kubectl's -n, as `-flag=value`, when the
//     value is plain.
//
// For example, `terraform -chdir=infra test -filter=tests/a.tftest.hcl
// -var token=x` gives terraform, -chdir=infra, test,
// -filter=tests/a.tftest.hcl, -var (one left out), and `kubectl -n prod
// rollout status deploy/api` gives kubectl, -n=prod, rollout, status,
// deploy/api.
func CommandWords(argv []string) ([]string, int) {
	d := describe(argv)
	return d.words, d.omitted
}

// Name is the default step name for a command: its program and leading
// words from [CommandWords], without flags, such as "terraform plan" (for
// `terraform -chdir=infra plan -out tf.plan` too) or "kubectl rollout
// status deploy/api".
func Name(argv []string) string { return strings.Join(describe(argv).name, " ") }

// tool is what bh knows about a program's command line.
type tool struct {
	// longFlags: every flag is -name or --name (Go's flag package), so a
	// single dash never has a value attached.
	longFlags bool
	// subcommand: the leading words are a subcommand, plus one more word
	// for the subcommands in nested; later words are arguments.
	subcommand bool
	nested     map[string]bool
	// safe are the flags whose values a record may hold.
	safe map[string]bool
}

// terraform describes terraform's command line, and tofu's, which is the
// same.
var terraform = tool{
	longFlags: true, subcommand: true,
	nested: set("state", "workspace", "providers", "metadata"),
	safe: set("-chdir", "-filter", "-target", "-replace", "-var-file", "-out", "-test-directory", "-parallelism",
		"-backend", "-input", "-lock"),
}

// tools are the programs bh knows the command lines of.
var tools = map[string]tool{
	"terraform": terraform,
	"tofu":      terraform,
	"go":        {longFlags: true, safe: set("-run", "-tags", "-timeout", "-count")},
	"kubectl": {safe: set("-n", "--namespace", "--context", "-l", "--selector", "-f", "--filename",
		"-k", "--kustomize", "-c", "--container", "--timeout")},
	"helm": {safe: set("-n", "--namespace", "--kube-context", "-f", "--values", "--version", "--timeout")},
}

// set makes a set of words for [tool]'s fields.
func set(words ...string) map[string]bool {
	m := map[string]bool{}
	for _, w := range words {
		m[w] = true
	}
	return m
}

var (
	// plainWord is a leading command word that's safe to record: a
	// subcommand or a resource like deploy/api. Anything with "=", "@",
	// ":" or spaces (key=value pairs, URLs with credentials, image
	// references) isn't.
	plainWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	// safeValue is a value of a safe flag that may be recorded: a path, a
	// name, a duration, a label selector or a resource address.
	safeValue = regexp.MustCompile(`^[A-Za-z0-9._/][A-Za-z0-9._/,=+\[\]-]*$`)
)

// description is a command line as a record may hold it.
type description struct {
	words, name []string
	omitted     int
}

// describe walks a command line once and sorts each argument into one of
// three: a word or flag name to record, a safe flag's value to record with
// it, or something to count as omitted. leading stays true while the
// arguments are still the command's own words, so it ends at the first
// argument that isn't plain or that bh can't place. [CommandWords] and [Name]
// both come from the result, so they can't disagree.
func describe(argv []string) description {
	if len(argv) == 0 {
		return description{}
	}
	prog := filepath.Base(argv[0])
	t := tools[prog]
	d := description{words: []string{prog}, name: []string{prog}}
	leading := true
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--" || a == "-":
			d.words = append(d.words, a)
			if a == "--" {
				// What follows may be another program's flags.
				t, leading = tool{}, false
			}
		case strings.HasPrefix(a, "-"):
			name, value, hasValue := strings.Cut(a, "=")
			if !t.flagName(name) {
				d.omitted++
				leading = false
				continue
			}
			if !t.safe[name] {
				d.words = append(d.words, name)
				if hasValue {
					d.omitted++
				}
				leading = false
				continue
			}
			// A safe flag's value is known, so the words after it can
			// still be leading ones.
			if !hasValue && i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				value, hasValue = argv[i+1], true
				i++
			}
			switch {
			case !hasValue:
				d.words = append(d.words, name)
			case safeValue.MatchString(value):
				d.words = append(d.words, name+"="+value)
			default:
				d.words = append(d.words, name)
				d.omitted++
			}
		case leading && plainWord.MatchString(a) && t.takesWord(d.name[1:]):
			d.words = append(d.words, a)
			d.name = append(d.name, a)
		default:
			leading = false
			d.omitted++
		}
	}
	return d
}

// flagName reports whether name can be recorded as a flag's name.
func (t tool) flagName(name string) bool {
	return strings.HasPrefix(name, "--") || len(name) == 2 || t.longFlags
}

// takesWord reports whether another leading word fits after taken.
func (t tool) takesWord(taken []string) bool {
	switch {
	case !t.subcommand || len(taken) == 0:
		return true
	case len(taken) == 1:
		return t.nested[taken[0]]
	}
	return false
}

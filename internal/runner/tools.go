package runner

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/version"
)

// PassCodes are the non-zero exit codes of argv that bh counts as passing,
// with the word its status line shows: 2 is "changes" for terraform and
// tofu plan with -detailed-exitcode, which exits 1 for errors and 2 when
// the plan has changes.
func PassCodes(argv []string) map[int]string {
	if p := program(argv); (p == "terraform" || p == "tofu") && subcommand(argv) == "plan" {
		for _, a := range argv[1:] {
			if a == "-detailed-exitcode" || a == "--detailed-exitcode" {
				return map[int]string{2: report.Changes}
			}
		}
	}
	return nil
}

// newRunID returns a random ID shared by the records of one bh run.
func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// buildID is a record's bh_build: the short commit, marked when the build
// had uncommitted changes, or the release tag when that's all there is.
func buildID(b version.BuildInfo) string {
	switch {
	case b.Revision == "":
		return b.Release
	case len(b.Revision) > 12:
		b.Revision = b.Revision[:12]
	}
	if b.Modified {
		return b.Revision + "-modified"
	}
	return b.Revision
}

// startError is a command that couldn't be started.
type startError struct{ err error }

// Error is the message of the error that stopped the command from starting.
func (e *startError) Error() string { return e.err.Error() }

// program is a command's program name, without its directory.
func program(argv []string) string { return filepath.Base(argv[0]) }

// subcommand is the first argument that isn't a flag, or "".
func subcommand(argv []string) string {
	for _, a := range argv[1:] {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// AutomationEnv is the environment bh adds for a known tool in CI, leaving
// out any variable that's already set (lookup is os.LookupEnv). Outside CI
// it adds nothing, so a run on a terminal behaves like the tool on its own.
// For terraform and tofu: TF_IN_AUTOMATION=1, which drops the "next steps"
// hints written for people, and TF_INPUT=0, so a missing variable fails
// instead of waiting for a prompt nobody answers.
func AutomationEnv(argv []string, env ci.Env, lookup func(string) (string, bool)) []string {
	if env.Platform == ci.Local {
		return nil
	}
	var add []string
	switch program(argv) {
	case "terraform", "tofu":
		for _, kv := range []string{"TF_IN_AUTOMATION=1", "TF_INPUT=0"} {
			k, _, _ := strings.Cut(kv, "=")
			if _, set := lookup(k); !set {
				add = append(add, kv)
			}
		}
	}
	return add
}

// Summaries returns the function that reads argv's tool output into
// counts, for the tools and subcommands bh recognises; for any other
// command it returns one that finds nothing. The counts come from the
// tool's human-readable summary line, so a run that changes the output
// format (terraform's -json) has none.
//
//   - terraform test: "Success! 3 passed, 0 failed." gives passed, failed
//     (and skipped, when terraform prints it).
//   - terraform plan: "Plan: 1 to add, 0 to change, 2 to destroy." gives
//     add, change, destroy; "No changes." gives zeros.
//   - terraform apply and destroy: "Apply complete! Resources: 1 added,
//     0 changed, 0 destroyed." gives added, changed, destroyed.
func Summaries(argv []string) func(out string) map[string]int {
	parse := summaryParser(argv)
	if parse == nil {
		return func(string) map[string]int { return nil }
	}
	return func(out string) map[string]int { return parse(ansi.ReplaceAllString(out, "")) }
}

// summaryParser picks the parser for argv's tool and subcommand, or nil.
func summaryParser(argv []string) func(out string) map[string]int {
	if p := program(argv); p != "terraform" && p != "tofu" {
		return nil
	}
	switch subcommand(argv) {
	case "test":
		return lastMatch(testLine)
	case "plan":
		return func(out string) map[string]int {
			if m := lastMatch(planLine)(out); m != nil {
				return m
			}
			if strings.Contains(out, "No changes.") {
				return map[string]int{"add": 0, "change": 0, "destroy": 0}
			}
			return nil
		}
	case "apply", "destroy":
		return lastMatch(applyLine)
	}
	return nil
}

var (
	// ansi matches terminal colour and style codes: terraform colours its
	// output unless -no-color is given, CI included.
	ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// testLine is terraform test's summary line, capturing its counts.
	testLine = regexp.MustCompile(`(?m)^\s*(?:Success|Failure)! (.+?)\.?\s*$`)
	// planLine is terraform plan's.
	planLine = regexp.MustCompile(`(?m)^\s*Plan: (.+?)\.?\s*$`)
	// applyLine is terraform apply's, and destroy's.
	applyLine = regexp.MustCompile(`(?m)^\s*(?:Apply|Destroy) complete! Resources: (.+?)\.?\s*$`)
	// countPart is one count of the list: "3 passed" or "1 to add".
	countPart = regexp.MustCompile(`^(\d+) (?:to )?([a-z]+)$`)
)

// lastMatch reads the last line matching re as "N word, N word" counts.
func lastMatch(re *regexp.Regexp) func(string) map[string]int {
	return func(out string) map[string]int {
		all := re.FindAllStringSubmatch(out, -1)
		if len(all) == 0 {
			return nil
		}
		counts := map[string]int{}
		for _, part := range strings.Split(all[len(all)-1][1], ", ") {
			m := countPart.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				return nil
			}
			n, _ := strconv.Atoi(m[1])
			counts[m[2]] = n
		}
		return counts
	}
}

// FormatSummary prints counts for a status line in a fixed order: the
// order terraform prints them, then any others alphabetically.
func FormatSummary(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	order := []string{"passed", "failed", "skipped", "add", "change", "destroy", "added", "changed", "destroyed"}
	var keys []string
	seen := map[string]bool{}
	for _, k := range order {
		if _, ok := counts[k]; ok {
			keys, seen[k] = append(keys, k), true
		}
	}
	var rest []string
	for k := range counts {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	parts := make([]string, len(keys))
	for i, k := range keys {
		switch k {
		case "add", "change", "destroy":
			parts[i] = fmt.Sprintf("%d to %s", counts[k], k)
		default:
			parts[i] = fmt.Sprintf("%d %s", counts[k], k)
		}
	}
	return strings.Join(parts, ", ")
}

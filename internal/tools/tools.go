// Package tools is what bh knows about the programs it runs: how their
// command lines are built, what their exit codes and summary lines mean,
// and what to set for them in CI. `bh run` and its reports work with any
// program; one that's listed here gets more.
//
// It's one table, so teaching bh a new tool is one entry. [For] looks a
// command up. internal/report uses the command-line half to keep secrets
// out of records, and internal/runner the rest.
package tools

import (
	"path/filepath"
	"strings"
)

// Tool is what bh knows about a program. The zero value is a program it
// doesn't know, which gets the most careful treatment.
type Tool struct {
	// LongFlags: every flag is -name or --name (Go's flag package), so a
	// single dash never has a value attached.
	LongFlags bool
	// Subcommand: the leading words are a subcommand, plus one more word
	// for the subcommands in Nested; later words are arguments.
	Subcommand bool
	Nested     map[string]bool
	// Safe are the flags whose values a record may hold. Leave out any whose
	// value could be a secret.
	Safe map[string]bool

	// CIEnv are the variables to set in CI, as NAME=value.
	CIEnv []string
	// ChangesCode, when set, returns the exit code that means "it worked, and
	// there are changes" for a command line, or 0 when there isn't one.
	ChangesCode func(argv []string) int
	// Summaries read the counts from the output of a subcommand (the key),
	// without colour codes. nil counts mean there's no summary.
	Summaries map[string]func(out string) map[string]int
}

// table is every program bh knows, by name.
var table = map[string]Tool{
	"terraform": terraform,
	"tofu":      terraform,
	"go":        {LongFlags: true, Safe: set("-run", "-tags", "-timeout", "-count")},
	"kubectl": {Safe: set("-n", "--namespace", "--context", "-l", "--selector", "-f", "--filename",
		"-k", "--kustomize", "-c", "--container", "--timeout")},
	"vals": {LongFlags: true, Subcommand: true, Safe: set("-f", "-o")},
	"helm": {Safe: set("-n", "--namespace", "--kube-context", "-f", "--values", "--version", "--timeout")},
}

// set makes a set of words for [Tool]'s fields.
func set(words ...string) map[string]bool {
	m := map[string]bool{}
	for _, w := range words {
		m[w] = true
	}
	return m
}

// For returns what bh knows about argv's program, whatever directory it's
// in. An empty command is an unknown one.
func For(argv []string) Tool {
	if len(argv) == 0 {
		return Tool{}
	}
	return table[filepath.Base(argv[0])]
}

// FlagName reports whether name can only be a flag's name, so it can be
// recorded: for a tool without LongFlags, -pS3cret may be -p with a value.
func (t Tool) FlagName(name string) bool {
	return strings.HasPrefix(name, "--") || len(name) == 2 || t.LongFlags
}

// TakesWord reports whether another leading word fits after taken.
func (t Tool) TakesWord(taken []string) bool {
	switch {
	case !t.Subcommand || len(taken) == 0:
		return true
	case len(taken) == 1:
		return t.Nested[taken[0]]
	}
	return false
}

// subcommand is the first argument that isn't a flag, or "".
func subcommand(argv []string) string {
	for _, a := range argv[1:] {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

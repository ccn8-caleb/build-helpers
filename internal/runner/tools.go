package runner

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/tools"
	"github.com/ccn8-caleb/build-helpers/internal/version"
)

// PassCodes are the non-zero exit codes of argv that bh counts as passing,
// with the word its status line shows: 2 is "changes" for terraform and
// tofu plan with -detailed-exitcode, which exits 1 for errors and 2 when
// the plan has changes. [tools.Tool] says which commands have one.
func PassCodes(argv []string) map[int]string {
	if t := tools.For(argv); t.ChangesCode != nil {
		if code := t.ChangesCode(argv); code != 0 {
			return map[int]string{code: report.Changes}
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

// AutomationEnv is the environment bh adds for a known tool in CI, leaving
// out any variable that's already set (lookup is os.LookupEnv). Outside CI
// it adds nothing, so a run on a terminal behaves like the tool on its own.
// The variables are each [tools.Tool]'s CIEnv.
func AutomationEnv(argv []string, env ci.Env, lookup func(string) (string, bool)) []string {
	if env.Platform == ci.Local {
		return nil
	}
	var add []string
	for _, kv := range tools.For(argv).CIEnv {
		k, _, _ := strings.Cut(kv, "=")
		if _, set := lookup(k); !set {
			add = append(add, kv)
		}
	}
	return add
}

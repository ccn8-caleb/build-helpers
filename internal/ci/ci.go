// Package ci describes the CI system bh is running in (GitLab CI/CD, GitHub
// Actions, or none), so commands can read the branch, commit and pipeline
// number the same way on every platform.
package ci

import (
	"os"
	"strings"
)

// Platform names.
const (
	GitLab = "gitlab"
	GitHub = "github"
	Local  = "" // not in a recognised CI system
)

// Env is what bh needs to know about the current pipeline. Empty fields
// are unknown.
type Env struct {
	Platform string // GitLab, GitHub or Local
	Ref      string // branch or tag name, e.g. "feature/login" or "v1.2.0"
	SHA      string // full commit hash
	Build    string // pipeline number, the same for every job in one pipeline
}

// Detect reads the platform's predefined variables through getenv
// (os.Getenv when nil).
//
//   - GitLab: CI_COMMIT_REF_NAME, CI_COMMIT_SHA, CI_PIPELINE_IID.
//   - GitHub: GITHUB_HEAD_REF (the source branch on pull requests) or
//     GITHUB_REF_NAME, GITHUB_SHA, GITHUB_RUN_NUMBER.
func Detect(getenv func(string) string) Env {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch {
	case getenv("GITLAB_CI") == "true":
		return Env{
			Platform: GitLab,
			Ref:      getenv("CI_COMMIT_REF_NAME"),
			SHA:      getenv("CI_COMMIT_SHA"),
			Build:    getenv("CI_PIPELINE_IID"),
		}
	case getenv("GITHUB_ACTIONS") == "true":
		ref := getenv("GITHUB_HEAD_REF") // set only for pull_request events
		if ref == "" {
			ref = getenv("GITHUB_REF_NAME") // "123/merge" on PRs, hence the above
		}
		return Env{
			Platform: GitHub,
			Ref:      ref,
			SHA:      getenv("GITHUB_SHA"),
			Build:    getenv("GITHUB_RUN_NUMBER"),
		}
	}
	return Env{Platform: Local}
}

// Slug makes a branch or tag name safe for image tags, URLs and DNS
// labels, using GitLab's CI_COMMIT_REF_SLUG rules so the result matches it:
// lowercase, every character other than a-z and 0-9 replaced by "-", at
// most 63 bytes, and no leading or trailing "-". Runs of "-" are kept, as
// GitLab keeps them.
func Slug(ref string) string {
	var b []byte
	for _, c := range strings.ToLower(ref) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b = append(b, byte(c))
		} else {
			b = append(b, '-')
		}
	}
	if len(b) > 63 {
		b = b[:63]
	}
	return strings.Trim(string(b), "-")
}

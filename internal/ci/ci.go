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
	Job      string // the job's name, e.g. "deploy"
	URL      string // a link to the job (GitLab) or the workflow run (GitHub)
}

// Detect reads the platform's predefined variables through getenv
// (os.Getenv when nil).
//
//   - GitLab: CI_COMMIT_REF_NAME, CI_COMMIT_SHA, CI_PIPELINE_IID,
//     CI_JOB_NAME, CI_JOB_URL.
//   - GitHub: GITHUB_HEAD_REF (the source branch on pull requests) or
//     GITHUB_REF_NAME, GITHUB_SHA, GITHUB_RUN_NUMBER, GITHUB_JOB, and the
//     run's URL from GITHUB_SERVER_URL, GITHUB_REPOSITORY and
//     GITHUB_RUN_ID.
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
			Job:      getenv("CI_JOB_NAME"),
			URL:      getenv("CI_JOB_URL"),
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
			Job:      getenv("GITHUB_JOB"),
			URL:      runURL(getenv),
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

// runURL is the GitHub Actions workflow run's page, or "" when the
// variables that make it up aren't set. GitHub has no URL for a single
// job in its default variables.
func runURL(getenv func(string) string) string {
	server, repo, id := getenv("GITHUB_SERVER_URL"), getenv("GITHUB_REPOSITORY"), getenv("GITHUB_RUN_ID")
	if server == "" || repo == "" || id == "" {
		return ""
	}
	return server + "/" + repo + "/actions/runs/" + id
}

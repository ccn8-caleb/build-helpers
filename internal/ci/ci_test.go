package ci

import (
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetect(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want Env
	}{
		{"local", nil, Env{}},
		{"gitlab", map[string]string{
			"GITLAB_CI": "true", "CI_COMMIT_REF_NAME": "feature/x", "CI_COMMIT_SHA": "abc123", "CI_PIPELINE_IID": "42",
		}, Env{GitLab, "feature/x", "abc123", "42"}},
		{"github push", map[string]string{
			"GITHUB_ACTIONS": "true", "GITHUB_REF_NAME": "main", "GITHUB_SHA": "def456", "GITHUB_RUN_NUMBER": "7",
		}, Env{GitHub, "main", "def456", "7"}},
		{"github pull request", map[string]string{
			"GITHUB_ACTIONS": "true", "GITHUB_REF_NAME": "12/merge", "GITHUB_HEAD_REF": "feature/y", "GITHUB_SHA": "f00", "GITHUB_RUN_NUMBER": "8",
		}, Env{GitHub, "feature/y", "f00", "8"}},
	}
	for _, tt := range tests {
		if got := Detect(envOf(tt.env)); got != tt.want {
			t.Errorf("%s: Detect = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestSlug(t *testing.T) {
	tests := map[string]string{
		"main":                         "main",
		"feature/Login-Page":           "feature-login-page",
		"release/v1.2.0":               "release-v1-2-0",
		"--weird__name--":              "weird--name",
		"fix/naïve":                    "fix-na-ve",
		strings.Repeat("a", 70):        strings.Repeat("a", 63),
		strings.Repeat("a", 62) + "/b": strings.Repeat("a", 62), // cut at 63, then trailing "-" trimmed
	}
	for in, want := range tests {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

package app

import (
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/version"
)

func TestNewRoot(t *testing.T) {
	root := NewRoot()
	var groups []string
	for _, c := range root.Commands() {
		groups = append(groups, c.Name())
	}
	got := strings.Join(groups, " ")
	for _, want := range []string{"aca", "align", "changelog", "docker", "ecs", "github", "kubernetes", "release", "static", "terraform"} {
		if !strings.Contains(got, want) {
			t.Errorf("group %s missing from bh (have %s)", want, got)
		}
	}
	if !strings.HasPrefix(root.Version, version.Version) {
		t.Errorf("Version = %q", root.Version)
	}
}

package kubernetes

import (
	"strings"
	"testing"
)

func TestCheckImage(t *testing.T) {
	sha := "@sha256:" + strings.Repeat("a", 64)
	tests := []struct {
		ref           string
		requireDigest bool
		wantProblem   bool
	}{
		{"nginx:1.27", false, false},
		{"nginx", false, true},
		{"nginx:latest", false, true},
		{"registry.local:5000/team/app", false, true}, // port is not a tag
		{"registry.local:5000/team/app:v2", false, false},
		{"nginx:latest" + sha, false, false},
		{"nginx:1.27", true, true},
		{"nginx" + sha, true, false},
	}
	for _, tt := range tests {
		got := CheckImage(tt.ref, tt.requireDigest)
		if (got != "") != tt.wantProblem {
			t.Errorf("CheckImage(%q, %v) = %q, wantProblem=%v", tt.ref, tt.requireDigest, got, tt.wantProblem)
		}
	}
}

func TestLintImages(t *testing.T) {
	manifest := `apiVersion: apps/v1
kind: Deployment
spec:
  template:
    spec:
      initContainers:
        - image: busybox
      containers:
        - name: api
          image: "ghcr.io/acme/api:1.4.0"
        - name: sidecar
          image: envoyproxy/envoy:latest # TODO pin
        - name: templated
          image: {{ .Values.image }}
      # image: commented/out
`
	got, err := LintImages(strings.NewReader(manifest), "deploy.yaml", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d findings, want 2: %v", len(got), got)
	}
	if got[0].Line != 7 || got[0].Image != "busybox" {
		t.Errorf("first finding = %v", got[0])
	}
	if got[1].Line != 12 || got[1].Image != "envoyproxy/envoy:latest" {
		t.Errorf("second finding = %v", got[1])
	}
}

func TestNormalizeWorkload(t *testing.T) {
	cases := map[string]string{
		"deployment.apps/api": "deployment/api",
		"deploy/api":          "deployment/api",
		"sts/db":              "statefulset/db",
		"statefulset.apps/db": "statefulset/db",
		"ds/agent":            "daemonset/agent",
		"api":                 "api",
	}
	for in, want := range cases {
		if got := normalizeWorkload(in); got != want {
			t.Errorf("normalizeWorkload(%q) = %q, want %q", in, got, want)
		}
	}
}

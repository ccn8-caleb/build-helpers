package kubernetes

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// manifestTree creates files (empty, or with the given content after a
// "=") under a new directory and returns it.
func manifestTree(t *testing.T, files ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range files {
		name, content, _ := strings.Cut(f, "=")
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestFindManifests(t *testing.T) {
	root := manifestTree(t,
		"apps/web/kustomization.yaml",
		"apps/web/deployment.yaml", // part of the kustomization: not listed
		"apps/web/patches/replicas.yaml",
		"overlays/prod/Kustomization",
		"overlays/prod/patch.yml",
		// A Component: listed apart, its own files not listed.
		"components/ha/kustomization.yaml=apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component\npatches:\n  - target:\n      kind: Deployment\n",
		"components/ha/zone-spread.yaml",
		"tests/smoke.yaml",
		"tests/notes.md",
		".hidden/x.yaml",
	)
	got, err := FindManifests([]string{root, filepath.Join(root, "tests/smoke.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	want := Manifests{
		Kustomizations: []string{filepath.Join(root, "apps/web"), filepath.Join(root, "overlays/prod")},
		Files:          []string{filepath.Join(root, "apps/web/patches/replicas.yaml"), filepath.Join(root, "tests/smoke.yaml")},
		Components:     []string{filepath.Join(root, "components/ha")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FindManifests =\n%+v\nwant\n%+v", got, want)
	}
	if _, err := FindManifests([]string{filepath.Join(root, "missing")}); err == nil {
		t.Error("a missing path: no error")
	}
}

func TestKubeconformArgs(t *testing.T) {
	for _, tt := range []struct {
		version string
		locs    []string
		ignore  bool
		want    string
	}{
		{"", nil, false, "-strict -summary"},
		{"1.35.0", nil, true, "-strict -summary -kubernetes-version 1.35.0 -ignore-missing-schemas"},
		{"", []string{"crds/{{.ResourceKind}}.json"}, false, "-strict -summary -schema-location default -schema-location crds/{{.ResourceKind}}.json"},
	} {
		if got := strings.Join(kubeconformArgs(tt.version, tt.locs, tt.ignore), " "); got != tt.want {
			t.Errorf("kubeconformArgs(%q, %q, %v) = %q, want %q", tt.version, tt.locs, tt.ignore, got, tt.want)
		}
	}
}

func TestValidateCommand(t *testing.T) {
	root := manifestTree(t, "apps/web/kustomization.yaml", "apps/web/deployment.yaml", "tests/smoke.yaml",
		"components/ha/kustomization.yaml=kind: Component\n")
	env := clitest.New(t)
	env.On("kubectl", clitest.Reply{Stdout: "kind: Deployment\n"}, "kustomize")
	env.On("kubeconform", clitest.Reply{Stdout: "Summary: 1 resource found\n"})

	r := env.Run(Command(), "k8s", "validate", "--kubernetes-version", "1.35.0", root)
	env.Expect(r, 0)
	web := filepath.Join(root, "apps/web")
	env.MustCall("kubectl", "kustomize "+web)
	// The rendered output is piped to kubeconform.
	c := env.MustCall("kubeconform", "-strict -summary -kubernetes-version 1.35.0 -")
	if c.Stdin != "kind: Deployment\n" {
		t.Errorf("kubeconform stdin = %q", c.Stdin)
	}
	env.MustCall("kubeconform", "-strict -summary -kubernetes-version 1.35.0 "+filepath.Join(root, "tests/smoke.yaml"))
	if !strings.Contains(r.Stderr, "all valid: 1 Kustomize director(ies), 1 manifest file(s)\n1 Kustomize component(s) not rendered") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	if _, ok := env.Called("kubectl", "kustomize "+filepath.Join(root, "components/ha")); ok {
		t.Error("a Component was rendered on its own")
	}
}

func TestIsComponent(t *testing.T) {
	root := manifestTree(t,
		"comp/Kustomization=apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component  \r\n",
		"plain/kustomization.yaml=resources:\n  - deployment.yaml\n",
		"kust/kustomization.yml=kind: Kustomization\npatches:\n  - target:\n      kind: Component\n",
	)
	for dir, want := range map[string]bool{"comp": true, "plain": false, "kust": false, "missing": false} {
		if got := isComponent(filepath.Join(root, dir)); got != want {
			t.Errorf("isComponent(%s) = %v, want %v", dir, got, want)
		}
	}
}

func TestValidateCommandFailures(t *testing.T) {
	root := manifestTree(t, "a/kustomization.yaml", "b/kustomization.yaml", "c/kustomization.yaml", "raw.yaml")
	env := clitest.New(t)
	// a renders but is invalid, b doesn't render, c is fine, and the raw
	// file is invalid. Everything is checked, and every failure listed.
	env.On("kubectl", clitest.Reply{Exit: 1, Stderr: "accumulating resources: missing\n"}, "kustomize "+filepath.Join(root, "b"))
	env.On("kubectl", clitest.Reply{Stdout: "kind: Bad\n"}, "kustomize "+filepath.Join(root, "a"))
	env.On("kubectl", clitest.Reply{Stdout: "kind: Deployment\n"}, "kustomize")
	env.On("kubeconform", clitest.Reply{Exit: 1, Stdout: "raw.yaml - Deployment web is invalid\n"}, "raw.yaml")
	// The fake saved its stdin (the rendered manifests) in $d/stdin.$$.
	env.On("kubeconform", clitest.Reply{Script: `case "$(cat "$d/stdin.$$")" in *Bad*) exit 1 ;; esac`}, "-summary -")

	r := env.Run(Command(), "k8s", "validate", root)
	env.Expect(r, 1)
	want := "3 of 4 checks failed:\n  " + filepath.Join(root, "a") + "\n  " + filepath.Join(root, "b") + "\n  manifest files"
	if !strings.Contains(r.Stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
	}
	if _, ok := env.Called("kubectl", "kustomize "+filepath.Join(root, "c")); !ok {
		t.Error("c wasn't checked after earlier failures")
	}

	// Nothing to validate, or a missing path, fails.
	r = env.Run(Command(), "k8s", "validate", manifestTree(t, "README.md"))
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no Kubernetes manifests") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.Expect(env.Run(Command(), "k8s", "validate", filepath.Join(root, "missing")), 1)
}

func TestValidCount(t *testing.T) {
	for in, want := range map[string]string{
		"Summary: 4 resources found parsing stdin - Valid: 4, Invalid: 0, Errors: 0, Skipped: 0": "4 valid",
		"Summary: 3 resources found in 2 files - Valid: 2, Invalid: 0, Errors: 0, Skipped: 1":    "2 valid, 1 skipped",
		"Summary: 0 resource found in 1 file - Valid: 0, Invalid: 0, Errors: 0, Skipped: 0":      "",
		"no summary": "",
	} {
		if got := ValidCount(in); got != want {
			t.Errorf("ValidCount(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateCommandQuiet(t *testing.T) {
	root := manifestTree(t, "apps/web/kustomization.yaml", "tests/smoke.yaml")
	env := clitest.New(t)
	env.On("kubectl", clitest.Reply{Stdout: "kind: Deployment\n"}, "kustomize")
	env.On("kubeconform", clitest.Reply{Stdout: "Summary: 1 resource found - Valid: 1, Invalid: 0, Errors: 0, Skipped: 0\n"})
	r := env.Run(Command(), "k8s", "validate", root)
	env.Expect(r, 0)
	want := "==> " + filepath.Join(root, "apps/web") + " (kustomize): ok (1 valid)\n==> 1 manifest file(s): ok (1 valid)\nall valid"
	if !strings.Contains(r.Stderr, want) || strings.Contains(r.Stderr, "+ kubectl") {
		t.Errorf("stderr:\n%s\nwant it to contain:\n%s", r.Stderr, want)
	}
}

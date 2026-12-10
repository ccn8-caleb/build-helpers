package kubernetes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

const widgetCRD = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.example.com
spec:
  group: example.com
  names:
    kind: Widget
  versions:
    - name: v1
      schema:
        openAPIV3Schema:
          type: object
          properties:
            spec:
              type: object
              properties:
                port:
                  x-kubernetes-int-or-string: true
                  type: string
                note:
                  type: string
                  nullable: true
                extra:
                  type: object
                  x-kubernetes-preserve-unknown-fields: true
                  properties:
                    a:
                      type: string
                labels:
                  type: object
                  additionalProperties:
                    type: object
                    properties:
                      v:
                        type: string
                rules:
                  type: array
                  items:
                    type: object
                    properties:
                      name:
                        type: string
                template:
                  type: object
                  x-kubernetes-embedded-resource: true
                choice:
                  oneOf:
                    - properties:
                        x:
                          type: string
    - name: v1alpha1
`

func readSchema(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// at walks a schema through nested keys.
func at(t *testing.T, m map[string]any, keys ...string) map[string]any {
	t.Helper()
	for _, k := range keys {
		next, ok := m[k].(map[string]any)
		if !ok {
			t.Fatalf("no %q in %v", k, m)
		}
		m = next
	}
	return m
}

func TestCRDSchemas(t *testing.T) {
	root := manifestTree(t,
		"crds/all.yaml=apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n---  # a comment\n"+widgetCRD+"---\n",
		"crds/.hidden/skipped.yaml=not: [valid",
		"crds/notes.md=ignored",
	)
	dir := t.TempDir()
	n, err := CRDSchemas([]string{filepath.Join(root, "crds")}, dir)
	if err != nil || n != 1 {
		t.Fatalf("CRDSchemas = %d, %v; want 1 schema (v1alpha1 has none)", n, err)
	}
	s := readSchema(t, filepath.Join(dir, "example.com", "widget_v1.json"))

	if s["additionalProperties"] != false {
		t.Error("root accepts unknown fields")
	}
	for _, k := range []string{"apiVersion", "kind", "metadata"} {
		if _, ok := at(t, s, "properties")[k]; !ok {
			t.Errorf("root lacks %s", k)
		}
	}
	spec := at(t, s, "properties", "spec")
	if spec["additionalProperties"] != false {
		t.Error("spec accepts unknown fields")
	}
	props := at(t, spec, "properties")
	port := at(t, props, "port")
	if _, ok := port["type"]; ok || len(port["oneOf"].([]any)) != 2 {
		t.Errorf("int-or-string port = %v", port)
	}
	if got := at(t, props, "note")["type"]; !reflect.DeepEqual(got, []any{"string", "null"}) {
		t.Errorf("nullable note type = %v", got)
	}
	if _, ok := at(t, props, "extra")["additionalProperties"]; ok {
		t.Error("preserve-unknown-fields object was closed")
	}
	if at(t, props, "labels", "additionalProperties")["additionalProperties"] != false {
		t.Error("additionalProperties schema not made strict")
	}
	if at(t, props, "rules", "items")["additionalProperties"] != false {
		t.Error("items schema not made strict")
	}
	tmpl := at(t, props, "template")
	if tmpl["additionalProperties"] != false || at(t, tmpl, "properties")["kind"] == nil {
		t.Errorf("embedded resource = %v", tmpl)
	}
	branch := at(t, props, "choice")["oneOf"].([]any)[0].(map[string]any)
	if _, ok := branch["additionalProperties"]; ok {
		t.Error("oneOf branch was closed")
	}
}

func TestCRDSchemasErrors(t *testing.T) {
	if _, err := CRDSchemas([]string{filepath.Join(t.TempDir(), "missing")}, t.TempDir()); err == nil {
		t.Error("a missing path: no error")
	}
	root := manifestTree(t, "bad.yaml=kind: [unclosed\n")
	_, err := CRDSchemas([]string{root}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "bad.yaml (document 1)") {
		t.Errorf("invalid YAML: err = %v", err)
	}
}

func TestValidateCommandCRD(t *testing.T) {
	root := manifestTree(t, "crds/widget.yaml="+widgetCRD, "manifests/w.yaml", "empty/cm.yaml=kind: ConfigMap\n")
	env := clitest.New(t)
	env.On("kubeconform", clitest.Reply{Stdout: "Summary: 1 resource found\n"})

	r := env.Run(Command(), "k8s", "validate", "--crd", filepath.Join(root, "crds"), filepath.Join(root, "manifests"))
	env.Expect(r, 0)
	c := env.MustCall("kubeconform", "-schema-location default -schema-location ")
	if args := c.String(); !strings.Contains(args, string(filepath.Separator)+"bh-crd-schemas-") ||
		!strings.Contains(args, "{{.Group}}"+string(filepath.Separator)+"{{.ResourceKind}}_{{.ResourceAPIVersion}}.json") {
		t.Errorf("kubeconform call = %q", args)
	}

	r = env.Run(Command(), "k8s", "validate", "--crd", filepath.Join(root, "empty"), filepath.Join(root, "manifests"))
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "no CustomResourceDefinitions in --crd") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	r = env.Run(Command(), "k8s", "validate", "--crd", filepath.Join(root, "missing"), filepath.Join(root, "manifests"))
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "reading --crd") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

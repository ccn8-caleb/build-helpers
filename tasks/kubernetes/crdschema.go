package kubernetes

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"sigs.k8s.io/yaml"
)

// CRDSchemaLocation is the kubeconform schema location of the schemas
// [CRDSchemas] writes into dir: the layout of the community CRD catalog,
// with kubeconform's lower-cased kind.
func CRDSchemaLocation(dir string) string {
	return filepath.Join(dir, "{{.Group}}", "{{.ResourceKind}}_{{.ResourceAPIVersion}}.json")
}

// CRDSchemas writes a JSON schema for every version of every
// CustomResourceDefinition in paths (files, or directories searched for
// .yaml and .yml files) into dir, where [CRDSchemaLocation] finds them, and
// returns how many it wrote. Other documents in the files are skipped.
//
// The schemas are strict, as kubeconform's own are with -strict: an object
// that lists its properties rejects any other, unless the CRD keeps
// unknown fields (x-kubernetes-preserve-unknown-fields) or says what else
// it takes (additionalProperties). Kubernetes' extensions become JSON
// schema: x-kubernetes-int-or-string a string or an integer, nullable a
// null too. allOf, anyOf, oneOf and not branches are kept as they are.
func CRDSchemas(paths []string, dir string) (int, error) {
	files, err := yamlFiles(paths)
	if err != nil {
		return 0, err
	}
	written := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return written, err
		}
		for i, doc := range documents.Split(string(data), -1) {
			n, err := writeCRDSchemas(doc, dir)
			if err != nil {
				return written, fmt.Errorf("%s (document %d): %w", file, i+1, err)
			}
			written += n
		}
	}
	return written, nil
}

// documents splits a YAML stream at its "---" lines.
var documents = regexp.MustCompile(`(?m)^---[ \t]*(#.*)?$`)

// crd is the part of a CustomResourceDefinition a schema comes from.
type crd struct {
	Kind string `json:"kind"`
	Spec struct {
		Group string `json:"group"`
		Names struct {
			Kind string `json:"kind"`
		} `json:"names"`
		Versions []struct {
			Name   string `json:"name"`
			Schema struct {
				OpenAPIV3Schema map[string]any `json:"openAPIV3Schema"`
			} `json:"schema"`
		} `json:"versions"`
	} `json:"spec"`
}

// writeCRDSchemas writes the schemas of doc, if it's a CRD.
func writeCRDSchemas(doc, dir string) (int, error) {
	if strings.TrimSpace(doc) == "" {
		return 0, nil
	}
	data, err := yaml.YAMLToJSON([]byte(doc))
	if err != nil {
		return 0, err
	}
	var c crd
	if err := json.Unmarshal(data, &c); err != nil || c.Kind != "CustomResourceDefinition" {
		return 0, nil
	}
	written := 0
	for _, v := range c.Spec.Versions {
		if v.Schema.OpenAPIV3Schema == nil {
			continue
		}
		schema := strictSchema(v.Schema.OpenAPIV3Schema, true)
		out, err := json.MarshalIndent(schema, "", "  ")
		if err != nil {
			return written, err
		}
		path := filepath.Join(dir, c.Spec.Group, strings.ToLower(c.Spec.Names.Kind)+"_"+v.Name+".json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return written, err
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			return written, err
		}
		written++
	}
	return written, nil
}

// strictSchema returns s as a strict JSON schema (see [CRDSchemas]). root,
// like an embedded resource, also takes apiVersion, kind and metadata,
// which Kubernetes allows even when the schema doesn't list them.
func strictSchema(s map[string]any, root bool) map[string]any {
	out := map[string]any{}
	for k, v := range s {
		out[k] = v
	}
	if out["x-kubernetes-int-or-string"] == true {
		delete(out, "type")
		delete(out, "format")
		out["oneOf"] = []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}}
	}
	if out["nullable"] == true {
		if t, ok := out["type"].(string); ok {
			out["type"] = []any{t, "null"}
		}
	}
	props, hasProps := out["properties"].(map[string]any)
	if root || out["x-kubernetes-embedded-resource"] == true {
		if !hasProps {
			props, hasProps = map[string]any{}, true
		}
		props = copyMap(props)
		for _, k := range []string{"apiVersion", "kind"} {
			if _, ok := props[k]; !ok {
				props[k] = map[string]any{"type": "string"}
			}
		}
		if _, ok := props["metadata"]; !ok {
			props["metadata"] = map[string]any{"type": "object"}
		}
	}
	if hasProps {
		strict := map[string]any{}
		for name, p := range props {
			if pm, ok := p.(map[string]any); ok {
				strict[name] = strictSchema(pm, false)
			} else {
				strict[name] = p
			}
		}
		out["properties"] = strict
		_, setsAdditional := out["additionalProperties"]
		if !setsAdditional && out["x-kubernetes-preserve-unknown-fields"] != true {
			out["additionalProperties"] = false
		}
	}
	for _, k := range []string{"items", "additionalProperties"} {
		if m, ok := out[k].(map[string]any); ok {
			out[k] = strictSchema(m, false)
		}
	}
	// allOf, anyOf, oneOf and not stay as they are: in a CRD their branches
	// only add constraints to fields declared outside them, so closing a
	// branch to other fields would reject valid resources.
	return out
}

// copyMap is a shallow copy of m, so adding a key doesn't change the CRD's
// own schema.
func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

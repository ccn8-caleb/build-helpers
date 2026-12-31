package kubernetes

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
)

// validateCmd is `bh kubernetes validate`: [FindManifests] decides what to
// check, [CRDSchemas] adds schemas for --crd, and each Kustomize directory,
// then all the plain files together, is one step run through kubeconform.
func validateCmd() *cobra.Command {
	var (
		version         string
		schemaLocations []string
		crds            []string
		ignoreMissing   bool
		verbose         bool
	)
	cmd := &cobra.Command{
		Use:   "validate [FILE|DIR...]",
		Short: "Check manifests and rendered Kustomize directories against the Kubernetes API schemas",
		Long: "Validate Kubernetes manifests with kubeconform -strict, so a misspelt or misplaced field\n" +
			"fails here instead of at kubectl apply (or, worse, gets silently dropped).\n\n" +
			"Every directory under the paths (default: current directory) with a kustomization.yaml\n" +
			"is rendered with kubectl kustomize, and the result is validated; its own files aren't\n" +
			"validated one by one, since patches aren't whole objects. A Kustomize Component (kind:\n" +
			"Component) can't be rendered on its own: it's checked in the overlays that use it.\n" +
			"Every other .yaml/.yml file is validated as it is. Hidden directories are skipped. All of them are checked before\n" +
			"failing, and finding no manifests is a failure.\n\n" +
			"Pin --kubernetes-version to your clusters' version: the default is kubeconform's, the\n" +
			"newest schemas. Custom resources need their schemas: --crd reads them from the\n" +
			"CustomResourceDefinitions in a file or directory (the CRDs a chart or release ships),\n" +
			"--schema-location adds a location in kubeconform's syntax, and --ignore-missing-schemas\n" +
			"skips them. Schemas from --crd are strict too: a field the CRD doesn't define fails,\n" +
			"unless it keeps unknown fields. Needs kubectl and kubeconform.\n\n" +
			"Each check is one line when it passes, with kubeconform's count, and its full output\n" +
			"when it fails; -v prints everything as it happens. In GitHub Actions, passing checks'\n" +
			"output is kept in collapsed log groups.",
		Example: "  bh k8s validate --kubernetes-version 1.35.0 k8s/\n" +
			"  bh k8s validate overlays/prod tests/smoke.yaml\n" +
			"  bh k8s validate --crd vendor/gateway-api/standard-install.yaml k8s/\n" +
			"  bh k8s validate --schema-location 'https://example.com/{{.ResourceKind}}.json' crds/",
		Args: cli.Args(cobra.ArbitraryArgs),
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				args = []string{"."}
			}
			found, err := FindManifests(args)
			if err != nil {
				return cli.Failf("%v", err)
			}
			if len(found.Kustomizations) == 0 && len(found.Files) == 0 {
				return cli.Failf("no Kubernetes manifests (.yaml, .yml) found in %s", strings.Join(args, ", "))
			}
			if len(crds) > 0 {
				dir, err := os.MkdirTemp("", "bh-crd-schemas-")
				if err != nil {
					return err
				}
				defer os.RemoveAll(dir)
				n, err := CRDSchemas(crds, dir)
				if err != nil {
					return cli.Failf("reading --crd: %v", err)
				}
				if n == 0 {
					return cli.Failf("no CustomResourceDefinitions in --crd %s", strings.Join(crds, ", "))
				}
				schemaLocations = append(schemaLocations, CRDSchemaLocation(dir))
			}
			check := kubeconformArgs(version, schemaLocations, ignoreMissing)
			ctx, stderr := cmd.Context(), cmd.ErrOrStderr()
			r := steps.Reporter{W: stderr, Mode: steps.ModeFor(verbose, ci.Detect(nil))}
			var failed []string
			for _, dir := range found.Kustomizations {
				err := r.Run(dir+" (kustomize)", ValidCount, func() error {
					out, err := execx.Output(ctx, "", "kubectl", "kustomize", dir)
					if err != nil {
						return err
					}
					return execx.RunInput(ctx, "", bytes.NewReader(out), "kubeconform", append(check, "-")...)
				})
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					failed = append(failed, dir)
				}
			}
			if len(found.Files) > 0 {
				err := r.Run(fmt.Sprintf("%d manifest file(s)", len(found.Files)), ValidCount, func() error {
					return execx.RunLog(ctx, "", "kubeconform", append(check, found.Files...)...)
				})
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					failed = append(failed, "manifest files (see kubeconform's output above)")
				}
			}
			total := len(found.Kustomizations)
			if len(found.Files) > 0 {
				total++
			}
			if len(failed) > 0 {
				return cli.Failf("%d of %d checks failed:\n  %s", len(failed), total, strings.Join(failed, "\n  "))
			}
			fmt.Fprintf(stderr, "all valid: %d Kustomize director(ies), %d manifest file(s)\n",
				len(found.Kustomizations), len(found.Files))
			if n := len(found.Components); n > 0 {
				fmt.Fprintf(stderr, "%d Kustomize component(s) not rendered on their own: they're checked in the overlays that use them\n", n)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&version, "kubernetes-version", "", "Kubernetes version whose schemas to use, e.g. 1.35.0 (default: kubeconform's, the newest)")
	_ = cmd.RegisterFlagCompletionFunc("kubernetes-version", cobra.NoFileCompletions)
	cmd.Flags().StringArrayVar(&schemaLocations, "schema-location", nil, "extra schema location for custom resources, in kubeconform's syntax (repeatable); the default location is kept")
	_ = cmd.RegisterFlagCompletionFunc("schema-location", cobra.NoFileCompletions)
	cmd.Flags().StringArrayVar(&crds, "crd", nil, "file or directory of CustomResourceDefinitions to validate their custom resources against (repeatable)")
	_ = cmd.RegisterFlagCompletionFunc("crd", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
	})
	cmd.Flags().BoolVar(&ignoreMissing, "ignore-missing-schemas", false, "skip resources with no schema (custom resources) instead of failing")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "print every tool's output as it happens, not only for failures")
	return cmd
}

// ValidCount picks the count from kubeconform's last summary line
// ("Summary: 4 resources found ... - Valid: 4, Invalid: 0, Errors: 0,
// Skipped: 1") as "4 valid, 1 skipped"; "" when there's none.
var ValidCount = steps.LastLine("Summary:", func(line string) string {
	_, counts, ok := strings.Cut(line, " - ")
	if !ok {
		return ""
	}
	var notes []string
	for _, part := range strings.Split(counts, ", ") {
		name, n, _ := strings.Cut(part, ": ")
		if (name == "Valid" || name == "Skipped") && n != "0" {
			notes = append(notes, n+" "+strings.ToLower(name))
		}
	}
	return strings.Join(notes, ", ")
})

// kubeconformArgs are the kubeconform flags every check uses: strict (no
// unknown fields), a summary, and the version and schemas asked for. With
// extra schema locations, kubeconform's default is listed first, since
// giving any location replaces it.
func kubeconformArgs(version string, schemaLocations []string, ignoreMissing bool) []string {
	args := []string{"-strict", "-summary"}
	if version != "" {
		args = append(args, "-kubernetes-version", version)
	}
	if len(schemaLocations) > 0 {
		args = append(args, "-schema-location", "default")
		for _, l := range schemaLocations {
			args = append(args, "-schema-location", l)
		}
	}
	if ignoreMissing {
		args = append(args, "-ignore-missing-schemas")
	}
	return args
}

// Manifests is what [FindManifests] found to validate.
type Manifests struct {
	Kustomizations []string // directories with a kustomization file, rendered whole
	Files          []string // other .yaml and .yml files, validated as they are
	Components     []string // Kustomize Components: not validated on their own
}

// kustomizationFiles are the names kustomize looks for in a directory.
var kustomizationFiles = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// FindManifests walks paths (files or directories), skipping hidden
// directories. A directory with a kustomization file is listed in
// Kustomizations and its own files aren't listed (patches aren't whole
// objects); its subdirectories are still walked. A Kustomize Component
// (kind: Component) is listed in Components instead, since it only
// renders as part of an overlay. Every other .yaml or .yml file is listed
// in Files. A path that doesn't exist is an error.
func FindManifests(paths []string) (Manifests, error) {
	var m Manifests
	seen := map[string]bool{}
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path != root && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				if isKustomization(path) && !seen[path] {
					seen[path] = true
					if isComponent(path) {
						m.Components = append(m.Components, path)
					} else {
						m.Kustomizations = append(m.Kustomizations, path)
					}
				}
				return nil
			}
			ext := filepath.Ext(path)
			if (ext != ".yaml" && ext != ".yml") || isKustomization(filepath.Dir(path)) || seen[path] {
				return nil
			}
			seen[path] = true
			m.Files = append(m.Files, path)
			return nil
		})
		if err != nil {
			return Manifests{}, err
		}
	}
	sort.Strings(m.Kustomizations)
	sort.Strings(m.Files)
	sort.Strings(m.Components)
	return m, nil
}

// isKustomization reports whether dir holds a kustomization file.
func isKustomization(dir string) bool {
	for _, name := range kustomizationFiles {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// isComponent reports whether dir's kustomization file declares a Kustomize
// Component: a top-level kind: Component line. kubectl kustomize can't
// render a Component on its own.
func isComponent(dir string) bool {
	for _, name := range kustomizationFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if k, v, ok := strings.Cut(strings.TrimRight(line, " \t\r"), ":"); ok && k == "kind" {
				return strings.TrimSpace(v) == "Component"
			}
		}
		return false
	}
	return false
}

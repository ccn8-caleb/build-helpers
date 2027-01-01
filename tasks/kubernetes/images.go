package kubernetes

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// imageLintCmd is `bh kubernetes image-lint`: [LintImages] over every YAML
// file, with all the findings printed before it fails.
func imageLintCmd() *cobra.Command {
	var requireDigest bool
	cmd := &cobra.Command{
		Use:   "image-lint [FILE|DIR...]",
		Short: "Flag images using :latest, no tag, or (optionally) no digest in YAML manifests",
		Long: "Scan .yaml/.yml files (default: current directory, recursively) for container images\n" +
			"that use :latest or no tag. With --require-digest, every image must be pinned with @sha256:...\n" +
			"Templated values (Helm {{ }}, ${VAR}) are skipped.",
		Example: "  bh k8s image-lint k8s/\n  bh k8s image-lint --require-digest deploy.yaml",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				args = []string{"."}
			}
			files, err := yamlFiles(args)
			if err != nil {
				return err
			}
			var findings []Finding
			for _, path := range files {
				f, err := os.Open(path)
				if err != nil {
					return err
				}
				found, err := LintImages(f, path, requireDigest)
				f.Close()
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				findings = append(findings, found...)
			}

			for _, f := range findings {
				fmt.Fprintln(cmd.OutOrStdout(), f)
			}
			if len(findings) > 0 {
				return cli.Failf("%d image problem(s) in %d file(s) scanned", len(findings), len(files))
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "%d file(s) scanned, no image problems\n", len(files))
			return nil
		},
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
		},
	}
	cmd.Flags().BoolVar(&requireDigest, "require-digest", false, "require every image to be pinned with @sha256:...")
	return cmd
}

// Finding is one problematic image reference.
type Finding struct {
	File    string
	Line    int
	Image   string
	Problem string
}

// String formats the finding as image-lint prints it: file:line: image: problem.
func (f Finding) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", f.File, f.Line, f.Image, f.Problem)
}

// imageLine matches `image: foo`, `- image: "foo"`, etc. Comment lines never
// match because the pattern is anchored before `image:`.
var imageLine = regexp.MustCompile(`^\s*(?:-\s+)?image:\s*["']?([^"'\s#]+)`)

// LintImages scans YAML text for image references and reports problems.
// Templated values (Helm `{{ }}`, `${VAR}`) are skipped.
func LintImages(r io.Reader, file string, requireDigest bool) ([]Finding, error) {
	var findings []Finding
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for line := 1; sc.Scan(); line++ {
		m := imageLine.FindStringSubmatch(sc.Text())
		if m == nil || strings.ContainsAny(m[1], "{}$") {
			continue
		}
		if problem := CheckImage(m[1], requireDigest); problem != "" {
			findings = append(findings, Finding{File: file, Line: line, Image: m[1], Problem: problem})
		}
	}
	return findings, sc.Err()
}

// CheckImage returns a description of what's wrong with an image
// reference, or "" if it's acceptable.
func CheckImage(ref string, requireDigest bool) string {
	name, _, hasDigest := strings.Cut(ref, "@")
	if hasDigest {
		return "" // a digest pins the image regardless of tag
	}
	if requireDigest {
		return "not pinned to a digest (@sha256:...)"
	}
	tag := ""
	// A colon after the last slash is a tag; earlier ones are registry ports.
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		tag = name[i+1:]
	}
	switch tag {
	case "":
		return "no tag (defaults to :latest)"
	case "latest":
		return "uses :latest"
	}
	return ""
}

// yamlFiles lists the .yaml and .yml files under paths, skipping hidden
// directories below them.
func yamlFiles(paths []string) ([]string, error) {
	var files []string
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path != root && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if ext := filepath.Ext(path); ext == ".yaml" || ext == ".yml" {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

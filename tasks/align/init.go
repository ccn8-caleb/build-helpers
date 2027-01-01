package align

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/github"
)

// starter holds the files a starter policy is made from.
//
//go:embed starter
var starter embed.FS

// initCmd is `bh align init`: it lists the owner's repositories, unless
// --blank, and writes a policy that covers them. Existing files are looked for
// first, before anything is asked of GitHub.
func initCmd() *cobra.Command {
	var (
		owner, dir, branch, api string
		blank                   bool
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starter policy for your own repositories",
		Long: "Write a policy for bh align check to --policy: projects.json with every repository of\n" +
			"--owner's (a GitHub user or organization), rules.json with three common rules, a README.md\n" +
			"that explains them, and a JSON Schema for each file, so editors complete and check them.\n\n" +
			"Every repository starts in one suite with one profile, to sort from there. Archived\n" +
			"repositories and forks start out excluded. --branch defaults to the default branch most\n" +
			"of them have.\n\n" +
			"Needs GITHUB_TOKEN (or GH_TOKEN), except with --blank, which lists one example repository\n" +
			"instead of asking GitHub. Never overwrites a file.",
		Example: "  GITHUB_TOKEN=$(gh auth token) bh align init --owner acme\n" +
			"  bh align init --owner acme --blank --policy docs/alignment",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !ownerName.MatchString(owner) {
				return cli.Usagef("--owner must be a GitHub user or organization, not %q", owner)
			}
			// Look before asking GitHub, so a mistake costs nothing.
			if err := checkNew(dir); err != nil {
				return cli.Failf("%v", err)
			}
			repos := []listedRepository{{Name: "my-repository", DefaultBranch: "main"}}
			if !blank {
				token := cmp.Or(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
				if token == "" {
					return cli.Usagef("GITHUB_TOKEN or GH_TOKEN must be set (or use --blank)")
				}
				var err error
				client := &github.Client{API: strings.TrimRight(api, "/"), Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
				if repos, err = listRepositories(cmd.Context(), client, owner); err != nil {
					return cli.Failf("listing repositories: %v", err)
				}
			}
			p := starterPolicy(owner, branch, repos)
			if len(p.Projects) == 0 {
				return cli.Failf("every repository of %s is archived or a fork: use --blank and list the ones to cover", owner)
			}
			files, err := writeStarter(dir, p)
			if err != nil {
				return cli.Failf("%v", err)
			}
			for _, f := range files {
				fmt.Fprintln(cmd.OutOrStdout(), f)
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "%d project(s), %d excluded, files read from %s. Sort the projects into suites and profiles in projects.json, then run bh align check --policy %s\n",
				len(p.Projects), len(p.Excluded), p.Branch, dir)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&owner, "owner", "", "GitHub user or organization whose repositories the policy covers")
	_ = cmd.MarkFlagRequired("owner")
	f.StringVar(&dir, "policy", "alignment", "directory to write the policy to")
	_ = cmd.MarkFlagDirname("policy")
	f.StringVar(&branch, "branch", "", "branch to read files from, and expect as the default (default: the most common default branch)")
	f.BoolVar(&blank, "blank", false, "list one example repository instead of asking GitHub")
	f.StringVar(&api, "api", cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com"), "GitHub API base URL")
	for _, name := range []string{"owner", "branch", "api"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	return cmd
}

// ownerName is what --owner may be: a GitHub user or organization name.
var ownerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// starterPolicy lists repos as projects, all with the same suite and
// profile, except for the archived ones and forks, which it excludes.
func starterPolicy(owner, branch string, repos []listedRepository) *Policy {
	p := &Policy{
		SchemaFile: "./projects.schema.json",
		Owner:      owner,
		Suites:     map[string]Suite{"main": {Name: "Main", Description: "Every repository, until they're sorted into suites."}},
		Profiles:   map[string]string{"repository": "Any repository. Add profiles for the kinds that need different rules."},
		Projects:   map[string]Project{},
		Excluded:   map[string]string{},
	}
	branches := map[string]int{}
	for _, r := range repos {
		switch {
		case r.Archived:
			p.Excluded[r.Name] = "Archived."
		case r.Fork:
			p.Excluded[r.Name] = "A fork."
		default:
			p.Projects[r.Name] = Project{Name: r.Name, Suite: "main", Profile: "repository"}
			branches[r.DefaultBranch]++
		}
	}
	if p.Branch = branch; branch == "" {
		for _, b := range sortedKeys(branches) {
			if branches[b] > branches[p.Branch] {
				p.Branch = b
			}
		}
	}
	return p
}

// starterFiles are the names of the files init writes.
var starterFiles = []string{"projects.json", "rules.json", "README.md", "projects.schema.json", "rules.schema.json"}

// checkNew fails if dir already has one of the files init writes.
func checkNew(dir string) error {
	var errs []error
	for _, name := range starterFiles {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); err == nil {
			errs = append(errs, fmt.Errorf("%s already exists", path))
		} else if !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// writeStarter writes p and the files around it to dir, checks that the
// result loads, and returns the paths.
func writeStarter(dir string, p *Policy) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	// Rules link to the README relative to the directory the policy is in.
	data := struct{ Dir, Branch string }{filepath.Base(abs), p.Branch}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var paths []string
	for _, name := range starterFiles {
		var content []byte
		if name == "projects.json" {
			content, err = marshal(p)
		} else {
			content, err = render(name, data)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		path := filepath.Join(dir, name)
		if err := writeNew(path, content); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	if _, err := LoadPolicy(abs); err != nil {
		return nil, fmt.Errorf("the starter policy doesn't load: %w", err)
	}
	return paths, nil
}

// render fills in a starter file. The schemas have nothing to fill in.
func render(name string, data any) ([]byte, error) {
	src, err := starter.ReadFile("starter/" + name)
	if err != nil || strings.HasSuffix(name, ".schema.json") {
		return src, err
	}
	t, err := template.New(name).Funcs(template.FuncMap{"json": func(v string) (string, error) {
		b, err := marshal(v)
		return strings.TrimSpace(string(b)), err
	}}).Parse(string(src))
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = t.Execute(&b, data)
	return b.Bytes(), err
}

// marshal is v as indented JSON, with < and > left readable.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return b.Bytes(), err
}

// writeNew writes a file, and fails if it exists.
func writeNew(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Close())
}

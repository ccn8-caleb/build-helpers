package align

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/ccn8-caleb/build-helpers/tasks/github"
)

// repository reads one repository from GitHub, each thing at most once. Not
// safe for concurrent use.
type repository struct {
	client   *github.Client
	path     string // /repos/<owner>/<name>
	branch   string
	settings map[string]any

	tree     []string
	treeErr  error
	treeRead bool

	flows     []workflow
	flowsErr  error
	flowsRead bool
}

// workflow is a GitHub Actions workflow file, decoded.
type workflow struct {
	name    string
	content map[string]any
}

// branchRule is one rule a ruleset puts on a branch. Which parameters are set
// depends on its type.
type branchRule struct {
	Type       string `json:"type"`
	Parameters struct {
		Approvals    int      `json:"required_approving_review_count"`
		MergeMethods []string `json:"allowed_merge_methods"`
		StatusChecks []struct {
			Context string `json:"context"`
		} `json:"required_status_checks"`
	} `json:"parameters"`
}

// openRepository reads the repository's settings, which also shows whether it
// exists and the token can see it. The rest is read when a check needs it.
func openRepository(ctx context.Context, client *github.Client, owner, name, branch string) (*repository, error) {
	r := &repository{client: client, path: "/repos/" + owner + "/" + name, branch: branch}
	if err := client.Get(ctx, r.path, &r.settings); err != nil {
		if isNotFound(err) {
			return nil, errors.New("no such repository, or the token can't read it")
		}
		return nil, err
	}
	return r, nil
}

// branchRules returns the active rules on a branch, from every ruleset.
func (r *repository) branchRules(ctx context.Context, branch string) ([]branchRule, error) {
	const perPage = 100
	var out []branchRule
	for page := 1; ; page++ {
		var rules []branchRule
		if err := r.client.Get(ctx, fmt.Sprintf("%s/rules/branches/%s?per_page=%d&page=%d", r.path, url.PathEscape(branch), perPage, page), &rules); err != nil {
			return nil, err
		}
		out = append(out, rules...)
		if len(rules) < perPage {
			return out, nil
		}
	}
}

// files lists every file on the branch. A missing branch is an error, so
// it isn't mistaken for a missing file.
func (r *repository) files(ctx context.Context) ([]string, error) {
	if !r.treeRead {
		r.tree, r.treeErr = r.readTree(ctx)
		r.treeRead = true
	}
	return r.tree, r.treeErr
}

// readTree does the reading for [repository.files], in one request for the whole
// tree. A list GitHub cut short is an error, since a file could be missing from
// it.
func (r *repository) readTree(ctx context.Context) ([]string, error) {
	var tree struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := r.client.Get(ctx, r.path+"/git/trees/"+url.PathEscape(r.branch)+"?recursive=1", &tree); err != nil {
		if isNotFound(err) {
			return nil, fmt.Errorf("no %s branch, or the token can't read its files", r.branch)
		}
		return nil, err
	}
	if tree.Truncated {
		return nil, errors.New("too many files for GitHub to list")
	}
	var files []string
	for _, f := range tree.Tree {
		if f.Type == "blob" {
			files = append(files, f.Path)
		}
	}
	return files, nil
}

// read returns a file's content on the branch.
func (r *repository) read(ctx context.Context, file string) ([]byte, error) {
	var out struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	p := (&url.URL{Path: file}).EscapedPath()
	if err := r.client.Get(ctx, r.path+"/contents/"+p+"?ref="+url.QueryEscape(r.branch), &out); err != nil {
		return nil, err
	}
	if out.Encoding != "base64" {
		return nil, fmt.Errorf("%s: GitHub returned it as %q, not base64", file, out.Encoding)
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return data, nil
}

// workflows returns the branch's GitHub Actions workflows.
func (r *repository) workflows(ctx context.Context) ([]workflow, error) {
	if !r.flowsRead {
		r.flows, r.flowsErr = r.readWorkflows(ctx)
		r.flowsRead = true
	}
	return r.flows, r.flowsErr
}

// readWorkflows does the reading for [repository.workflows]: every YAML file
// directly in .github/workflows. One that isn't valid YAML is an error.
func (r *repository) readWorkflows(ctx context.Context) ([]workflow, error) {
	files, err := r.files(ctx)
	if err != nil {
		return nil, err
	}
	var out []workflow
	for _, f := range files {
		ext := path.Ext(f)
		if path.Dir(f) != ".github/workflows" || (ext != ".yml" && ext != ".yaml") {
			continue
		}
		data, err := r.read(ctx, f)
		if err != nil {
			return nil, err
		}
		w := workflow{name: path.Base(f)}
		if err := yaml.Unmarshal(data, &w.content); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, w)
	}
	return out, nil
}

// isNotFound reports whether GitHub answered 404, which it also does for what
// the token isn't allowed to see.
func isNotFound(err error) bool {
	var e *github.APIError
	return errors.As(err, &e) && e.StatusCode == http.StatusNotFound
}

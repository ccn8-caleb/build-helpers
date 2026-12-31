package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// commentCmd is `bh github comment`. The defaults of --pr, --repo and --api
// come from the Actions environment when the command is built. The token is
// only ever read from the environment, so it can't end up in a logged command
// line.
func commentCmd() *cobra.Command {
	var (
		pr       int
		bodyFile string
		marker   string
		repo     string
		api      string
	)
	cmd := &cobra.Command{
		Use:   "comment",
		Short: "Post a PR comment, or update it in place with --marker",
		Long: `Post a comment on a pull request.

With --marker, the comment is tagged with a hidden marker and later runs edit
that comment instead of posting a new one, so the PR keeps a single, current
comment (e.g. the latest Terraform plan).

Requires GITHUB_TOKEN (or GH_TOKEN). In a pull_request workflow, --pr and
--repo default to the event's PR number and repository.`,
		Example: "  bh github comment --marker tf-plan --body-file plan.md\n  echo 'Deployed :rocket:' | bh github comment --pr 42 --repo acme/app",
		Args:    cli.Args(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if pr <= 0 {
				return cli.Usagef("--pr is required (not running on a pull_request event?)")
			}
			if repo == "" {
				return cli.Usagef("--repo is required")
			}
			token := envOr("GITHUB_TOKEN", os.Getenv("GH_TOKEN"))
			if token == "" {
				return cli.Usagef("GITHUB_TOKEN or GH_TOKEN must be set")
			}

			body, err := readBody(cmd.InOrStdin(), bodyFile)
			if err != nil {
				return err
			}
			c := &Client{API: strings.TrimRight(api, "/"), Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
			url, err := c.UpsertComment(cmd.Context(), repo, pr, body, marker)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), url)
			return nil
		},
	}
	f := cmd.Flags()
	f.IntVar(&pr, "pr", prFromRef(os.Getenv("GITHUB_REF")), "pull request number (default: from GITHUB_REF)")
	f.StringVarP(&bodyFile, "body-file", "F", "-", "file with the comment body, - for stdin")
	f.StringVar(&marker, "marker", "", "sticky key: update the previous comment with this marker instead of posting a new one")
	f.StringVar(&repo, "repo", os.Getenv("GITHUB_REPOSITORY"), "owner/repo (default: GITHUB_REPOSITORY)")
	f.StringVar(&api, "api", envOr("GITHUB_API_URL", "https://api.github.com"), "GitHub API base URL")
	_ = cmd.MarkFlagFilename("body-file", "md", "txt")
	for _, name := range []string{"pr", "marker", "repo", "api"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	return cmd
}

// Client is a minimal GitHub REST client.
type Client struct {
	API   string
	Token string
	HTTP  *http.Client
}

// APIError is an answer from GitHub's API with an error status.
type APIError struct {
	Method, Path string
	StatusCode   int
	Status       string // such as "404 Not Found"
	Message      string // the start of the response body
}

// Error describes the request and GitHub's answer.
func (e *APIError) Error() string {
	return fmt.Sprintf("%s %s: %s: %s", e.Method, e.Path, e.Status, e.Message)
}

// Get requests path (such as /repos/acme/app) and decodes the JSON answer
// into out. An error status is an [*APIError].
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// issueComment is the part of a GitHub issue comment bh uses. A pull
// request's conversation comments are issue comments in GitHub's API.
type issueComment struct {
	ID      int64  `json:"id"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
}

// UpsertComment posts body on the PR. With a non-empty marker it first
// looks for a previous comment carrying that marker and edits it instead,
// so repeated pipeline runs keep a single, current comment.
func (c *Client) UpsertComment(ctx context.Context, repo string, pr int, body, marker string) (string, error) {
	var existing *issueComment
	if marker != "" {
		tag := fmt.Sprintf("<!-- bh-comment:%s -->", marker)
		body = tag + "\n" + body
		var err error
		if existing, err = c.findComment(ctx, repo, pr, tag); err != nil {
			return "", err
		}
	}

	method, path := http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, pr)
	if existing != nil {
		method, path = http.MethodPatch, fmt.Sprintf("/repos/%s/issues/comments/%d", repo, existing.ID)
	}
	var out issueComment
	if err := c.do(ctx, method, path, map[string]string{"body": body}, &out); err != nil {
		return "", err
	}
	return out.HTMLURL, nil
}

// findComment returns the first comment on the PR that contains tag, reading
// page by page until one does, or nil when none does.
func (c *Client) findComment(ctx context.Context, repo string, pr int, tag string) (*issueComment, error) {
	const perPage = 100
	for page := 1; ; page++ {
		var comments []issueComment
		path := fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=%d&page=%d", repo, pr, perPage, page)
		if err := c.do(ctx, http.MethodGet, path, nil, &comments); err != nil {
			return nil, err
		}
		for i := range comments {
			if strings.Contains(comments[i].Body, tag) {
				return &comments[i], nil
			}
		}
		if len(comments) < perPage {
			return nil, nil
		}
	}
}

// do makes one API request, sending in as JSON (when not nil) and decoding
// the response into out (when not nil). A status of 300 or more is an error
// with the start of GitHub's answer.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var reqBody io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return &APIError{Method: method, Path: path, StatusCode: resp.StatusCode, Status: resp.Status, Message: string(bytes.TrimSpace(msg))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// prFromRef extracts N from "refs/pull/N/merge"; 0 if not a PR ref.
func prFromRef(ref string) int {
	rest, ok := strings.CutPrefix(ref, "refs/pull/")
	if !ok {
		return 0
	}
	num, _, _ := strings.Cut(rest, "/")
	n, _ := strconv.Atoi(num)
	return n
}

// readBody reads the comment from path, or stdin for "-". An empty body is a
// usage error, since GitHub would reject it.
func readBody(stdin io.Reader, path string) (string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", cli.Usagef("comment body is empty")
	}
	return string(data), nil
}

// envOr is the environment variable key, or fallback when it's empty or not
// set.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

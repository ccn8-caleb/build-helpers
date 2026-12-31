package align

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ccn8-caleb/build-helpers/tasks/github"
)

// parallel is how many projects are read at once: enough to be quick,
// without tripping GitHub's limits on concurrent requests.
const parallel = 4

// Run checks the named projects against the policy, reading from GitHub and
// changing nothing. A project that can't be read is reported, not an error,
// so it doesn't hide the others. With all, it also looks for repositories of
// the owner's that the policy doesn't mention.
func Run(ctx context.Context, client *github.Client, p *Policy, projects []string, all bool) *Report {
	r := &Report{Schema: 1, Generated: time.Now().UTC().Truncate(time.Second), Owner: p.Owner, Projects: make([]ProjectReport, len(projects))}
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, repo := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			r.Projects[i] = checkProject(ctx, client, p, repo)
		}()
	}
	wg.Wait()
	if all {
		r.Undeclared, r.UndeclaredError = undeclared(ctx, client, p)
	}
	return r
}

// checkProject checks one project against the rules for its profile. When the
// repository can't be read, its rules are unchecked, except those the policy
// turns off.
func checkProject(ctx context.Context, client *github.Client, p *Policy, repo string) ProjectReport {
	project := p.Projects[repo]
	out := ProjectReport{
		Repository: repo, Name: project.Name, Suite: project.Suite, SuiteName: p.Suites[project.Suite].Name,
		Profile: project.Profile, Results: []Result{},
	}
	rules := p.rulesFor(project)
	if len(rules) == 0 {
		return out
	}
	r, openErr := openRepository(ctx, client, p.Owner, repo, p.Branch)
	if openErr == nil {
		out.Private, _ = r.settings["private"].(bool)
	}
	for _, rule := range rules {
		res := Result{Rule: rule.ID, Source: rule.Source, Fix: rule.Fix}
		reason, excepted := project.Except[rule.ID]
		switch {
		case excepted:
			res.Status, res.Details = Excepted, []string{reason}
		case openErr != nil:
			res.Status, res.Details = Unchecked, []string{openErr.Error()}
		default:
			res.Status, res.Details = checkRule(ctx, r, rule, project)
		}
		out.Results = append(out.Results, res)
	}
	return out
}

// checkRule runs a rule's checks. Drift that was found is reported even
// when another of the checks couldn't run.
func checkRule(ctx context.Context, r *repository, rule Rule, project Project) (string, []string) {
	var problems, failures []string
	for _, c := range rule.Checks {
		found, err := c.run(ctx, r, project)
		if err != nil {
			failures = append(failures, "couldn't check: "+err.Error())
		}
		problems = append(problems, found...)
	}
	details := append(problems, failures...)
	switch {
	case len(problems) > 0:
		return Drifted, details
	case len(failures) > 0:
		return Unchecked, details
	}
	return Aligned, nil
}

// undeclared returns the owner's repositories that the policy neither
// covers nor excludes, and why it couldn't tell, if it couldn't.
func undeclared(ctx context.Context, client *github.Client, p *Policy) ([]string, string) {
	repos, err := listRepositories(ctx, client, p.Owner)
	if err != nil {
		return nil, err.Error()
	}
	var out []string
	for _, r := range repos {
		_, covered := p.Projects[r.Name]
		_, excluded := p.Excluded[r.Name]
		if !covered && !excluded {
			out = append(out, r.Name)
		}
	}
	slices.Sort(out)
	return out, ""
}

// listedRepository is the part of a repository in GitHub's lists that bh uses.
type listedRepository struct {
	Name  string `json:"name"`
	Owner struct {
		Login string `json:"login"`
	} `json:"owner"`
	DefaultBranch string `json:"default_branch"`
	Archived      bool   `json:"archived"`
	Fork          bool   `json:"fork"`
}

// listRepositories lists the repositories of a user or an organization that
// the token can see. GitHub lists a user's private repositories only to
// that user, so for a user the token has to be theirs. Seeing none is an
// error: it means the token can't look, not that there's nothing there.
func listRepositories(ctx context.Context, client *github.Client, owner string) ([]listedRepository, error) {
	var account struct {
		Type string `json:"type"`
	}
	if err := client.Get(ctx, "/users/"+url.PathEscape(owner), &account); err != nil {
		return nil, err
	}
	path := "/user/repos?affiliation=owner"
	if account.Type == "Organization" {
		path = "/orgs/" + url.PathEscape(owner) + "/repos?type=all"
	}

	const perPage = 100
	var out []listedRepository
	for page := 1; ; page++ {
		var repos []listedRepository
		if err := client.Get(ctx, fmt.Sprintf("%s&per_page=%d&page=%d", path, perPage, page), &repos); err != nil {
			return nil, err
		}
		for _, r := range repos {
			if strings.EqualFold(r.Owner.Login, owner) {
				out = append(out, r)
			}
		}
		if len(repos) < perPage {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the token lists no repositories of %s", owner)
	}
	return out, nil
}

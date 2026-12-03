package aca

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/workload"
)

// Client runs the Azure CLI for Container Apps. Like ecs.Client, tests
// replace Run with canned responses and Poll with a short interval.
type Client struct {
	// Run executes `az <args>` and returns stdout. Defaults to execx.Output.
	Run func(ctx context.Context, args ...string) ([]byte, error)
	// Log receives progress and diagnostics.
	Log io.Writer
	// Poll is how often Wait checks the revision. Defaults to 10s.
	Poll time.Duration
}

// NewClient returns a Client that runs the real az CLI.
func NewClient(log io.Writer) *Client {
	return &Client{
		Run: func(ctx context.Context, args ...string) ([]byte, error) {
			return execx.Output(ctx, "", "az", args...)
		},
		Log:  log,
		Poll: 10 * time.Second,
	}
}

// az runs a containerapp subcommand with JSON output and decodes it into
// out (when not nil).
func (c *Client) az(ctx context.Context, out any, args ...string) error {
	args = append(append([]string{"containerapp"}, args...), "--output", "json")
	data, err := c.Run(ctx, args...)
	if err != nil {
		return fmt.Errorf("az containerapp %s: %w", args[1], err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("az containerapp %s: reading its output: %w", args[1], err)
	}
	return nil
}

// App is the part of a container app (az containerapp show) bh uses. Field
// names follow the Container Apps REST API.
type App struct {
	Name       string `json:"name"`
	Properties struct {
		ProvisioningState       string `json:"provisioningState"` // InProgress, Succeeded, Failed, Canceled, Deleting
		LatestRevisionName      string `json:"latestRevisionName"`
		LatestReadyRevisionName string `json:"latestReadyRevisionName"`
		Configuration           struct {
			ActiveRevisionsMode string `json:"activeRevisionsMode"` // Single (default) or Multiple
		} `json:"configuration"`
		Template struct {
			Containers []Container `json:"containers"`
			Scale      struct {
				MinReplicas *int `json:"minReplicas"`
				MaxReplicas *int `json:"maxReplicas"`
			} `json:"scale"`
		} `json:"template"`
	} `json:"properties"`
}

// Container is one container in an app's template.
type Container struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// Revision is the part of a revision (az containerapp revision show) bh
// uses.
type Revision struct {
	Name       string `json:"name"`
	Properties struct {
		ProvisioningState string `json:"provisioningState"` // Provisioning, Provisioned, Failed, Deprovisioning, Deprovisioned
		HealthState       string `json:"healthState"`       // Healthy, Unhealthy, None
		RunningState      string `json:"runningState"`      // Running, Processing, Stopped, Degraded, Failed, Unknown
		Replicas          int    `json:"replicas"`
		Active            bool   `json:"active"`
		ProvisioningError string `json:"provisioningError"`
	} `json:"properties"`
}

// GetApp returns the container app.
func (c *Client) GetApp(ctx context.Context, group, app string) (App, error) {
	var a App
	err := c.az(ctx, &a, "show", "--name", app, "--resource-group", group)
	return a, err
}

// GetRevision returns one revision of the app.
func (c *Client) GetRevision(ctx context.Context, group, app, revision string) (Revision, error) {
	var r Revision
	err := c.az(ctx, &r, "revision", "show", "--name", app, "--resource-group", group, "--revision", revision)
	return r, err
}

// Update describes an az containerapp update. Empty fields are left as
// they are.
type Update struct {
	Image       string
	Container   string // the container whose image changes; required with Image
	MinReplicas *int
}

// Args returns the az arguments for the update.
func (u Update) Args(group, app string) []string {
	args := []string{"update", "--name", app, "--resource-group", group}
	if u.Image != "" {
		args = append(args, "--container-name", u.Container, "--image", u.Image)
	}
	if u.MinReplicas != nil {
		args = append(args, "--min-replicas", strconv.Itoa(*u.MinReplicas))
	}
	return args
}

// UpdateApp applies u and returns the app as az reports it afterwards. az
// waits for the update to be accepted; the new revision may still be
// starting.
func (c *Client) UpdateApp(ctx context.Context, group, app string, u Update) (App, error) {
	var a App
	err := c.az(ctx, &a, u.Args(group, app)...)
	return a, err
}

// SelectContainer picks the container to update with
// workload.PickContainer (container, else the only one, else the one named
// like the app) and returns its name and current image. bh always names
// the container for az, since which one az picks by itself isn't
// documented.
func SelectContainer(containers []Container, container, app string) (name, image string, err error) {
	names := make([]string, len(containers))
	for i, ct := range containers {
		names[i] = ct.Name
	}
	i, err := workload.PickContainer(names, container, app)
	if err != nil {
		return "", "", fmt.Errorf("the app: %w", err)
	}
	return containers[i].Name, containers[i].Image, nil
}

// State is where a rollout stands.
type State int

// Rollout states reported by Progress.
const (
	InProgress State = iota
	Completed
	Failed
)

// Goal is what Wait waits for.
type Goal int

// What a wait can wait for, from most to least demanding.
const (
	// Healthy: provisioned, the app's latest ready revision, and neither
	// Degraded nor Unhealthy. A deploy waits for this.
	Healthy Goal = iota
	// Ready: provisioned and the app's latest ready revision, whatever its
	// health. A replica-count change to 1 or more waits for this.
	Ready
	// Provisioned: the revision is provisioned, ready or not. Scaling to
	// zero waits for this: the revision may carry an image that never
	// starts (the one a failed canary left behind), and at zero it doesn't
	// need to.
	Provisioned
)

// Progress reports how revision is doing against goal, and a one-line
// summary.
//
// The docs don't define "rollout finished" as one field, so this combines
// the documented ones. A revision has failed when it or the app failed to
// provision, or (unless only provisioning is wanted) its running state is
// Failed or ActivationFailed. ActivationFailed isn't in the API reference,
// but it's what Container Apps reports once it gives up starting a revision
// whose image can't be pulled or whose containers keep exiting (about 10
// minutes in the first real-cloud runs). Anything else that isn't the goal
// yet, including other undocumented states, is in progress.
func Progress(app App, rev Revision, goal Goal) (State, string) {
	p := rev.Properties
	summary := fmt.Sprintf("revision %s: %s, %s, health %s, %d replicas",
		rev.Name, orUnknown(p.ProvisioningState), orUnknown(p.RunningState), orUnknown(p.HealthState), p.Replicas)
	switch {
	case app.Properties.ProvisioningState == "Failed" || app.Properties.ProvisioningState == "Canceled":
		return Failed, "the app's provisioning " + strings.ToLower(app.Properties.ProvisioningState) + " (" + summary + ")"
	case p.ProvisioningState == "Failed":
		reason := p.ProvisioningError
		if reason == "" {
			reason = "provisioning failed"
		}
		return Failed, reason + " (" + summary + ")"
	case goal == Provisioned && p.ProvisioningState == "Provisioned":
		return Completed, summary
	case goal == Provisioned:
		return InProgress, summary
	case p.RunningState == "ActivationFailed":
		return Failed, "Container Apps gave up starting the revision (" + summary + ")"
	case p.RunningState == "Failed":
		return Failed, summary
	case p.ProvisioningState != "Provisioned" || app.Properties.LatestReadyRevisionName != rev.Name:
		return InProgress, summary
	case goal == Healthy && (p.RunningState == "Degraded" || p.HealthState == "Unhealthy"):
		return InProgress, summary
	}
	return Completed, summary
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// Wait polls the app and revision until Progress reports goal reached or
// failed, or ctx ends. It logs the summary whenever it changes, and on
// failure the app's recent system logs.
func (c *Client) Wait(ctx context.Context, group, app, revision string, goal Goal) error {
	poll := c.Poll
	if poll <= 0 {
		poll = 10 * time.Second
	}
	last := ""
	fail := func(msg string) error {
		c.logSystemLogs(group, app, revision)
		return fmt.Errorf("%s: %s", app, msg)
	}
	for {
		a, err := c.GetApp(ctx, group, app)
		var rev Revision
		if err == nil {
			rev, err = c.GetRevision(ctx, group, app, revision)
		}
		if err != nil {
			if ctx.Err() != nil {
				return fail("gave up waiting (" + last + ")")
			}
			return err
		}
		state, summary := Progress(a, rev, goal)
		if summary != last {
			fmt.Fprintf(c.Log, "%s: %s\n", app, summary)
			last = summary
		}
		switch state {
		case Completed:
			return nil
		case Failed:
			return fail(summary)
		}
		select {
		case <-ctx.Done():
			return fail("gave up waiting (" + summary + ")")
		case <-time.After(poll):
		}
	}
}

// logSystemLogs prints recent system logs for the revision, which is where
// Container Apps reports image pull, probe and start-up failures. az only
// returns them for the whole app (it rejects --revision, --container and
// --replica with --type system) and only as JSON, one entry per line, so
// this asks for more than it shows, keeps the revision's entries and
// formats them with FormatSystemLog. Problems getting them are only logged.
func (c *Client) logSystemLogs(group, app, revision string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := c.Run(ctx, "containerapp", "logs", "show", "--name", app, "--resource-group", group,
		"--type", "system", "--tail", "100", "--format", "json")
	if err != nil {
		fmt.Fprintf(c.Log, "(couldn't read system logs: %v)\n", err)
		return
	}
	var lines []string
	for _, raw := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line, ok := FormatSystemLog(raw, revision); ok {
			lines = append(lines, line)
		}
	}
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(c.Log, "Recent system logs for %s:\n", revision)
	for _, line := range lines {
		fmt.Fprintln(c.Log, "  "+line)
	}
}

// SystemLog is one system log entry as az containerapp logs show --type
// system --format json prints it.
type SystemLog struct {
	TimeStamp    string
	Type         string // Normal or Warning
	RevisionName string
	ReplicaName  string
	Msg          string
	Reason       string
}

// FormatSystemLog turns one line of az's system log output into a readable
// line, and reports whether to show it: not when it's blank, or when it
// names a revision other than revision. A line that isn't a JSON entry, or
// has no message, is shown as it is, so nothing is hidden if az's format
// changes.
func FormatSystemLog(raw, revision string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	var e SystemLog
	if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Msg == "" {
		return raw, true
	}
	if revision != "" && e.RevisionName != "" && e.RevisionName != revision {
		return "", false
	}
	var parts []string
	for _, p := range []string{e.TimeStamp, e.Type, e.Reason, e.ReplicaName} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(append(parts, e.Msg), "  "), true
}

// DeployResult describes a finished deploy.
type DeployResult struct {
	Revision      string // the revision now serving the image
	PreviousImage string
}

// Deploy updates one container of the app to image, optionally setting
// the minimum replica count in the same update (so a canary starts with
// replicas running), and with wait, waits until the new revision is
// provisioned, ready and healthy.
//
// If the image is already the app's image and nothing else changes, Azure
// may create no new revision; Deploy then follows the existing latest
// revision.
func (c *Client) Deploy(ctx context.Context, group, app, container, image string, minReplicas *int, wait bool) (DeployResult, error) {
	before, err := c.GetApp(ctx, group, app)
	if err != nil {
		return DeployResult{}, err
	}
	name, prev, err := SelectContainer(before.Properties.Template.Containers, container, app)
	if err != nil {
		return DeployResult{}, err
	}
	fmt.Fprintf(c.Log, "%s: %s -> %s\n", app, prev, image)
	after, err := c.UpdateApp(ctx, group, app, Update{Image: image, Container: name, MinReplicas: minReplicas})
	if err != nil {
		return DeployResult{PreviousImage: prev}, err
	}
	rev := after.Properties.LatestRevisionName
	if rev == "" {
		return DeployResult{PreviousImage: prev}, fmt.Errorf("%s: az reported no latest revision after the update", app)
	}
	if rev == before.Properties.LatestRevisionName {
		fmt.Fprintf(c.Log, "%s: no new revision (nothing changed); following %s\n", app, rev)
	} else {
		fmt.Fprintf(c.Log, "%s: new revision %s\n", app, rev)
	}
	res := DeployResult{Revision: rev, PreviousImage: prev}
	if !wait {
		return res, nil
	}
	return res, c.Wait(ctx, group, app, rev, Healthy)
}

// SetMinReplicas sets the app's minimum replica count. At 0 the app scales
// to zero when idle and isn't billed for usage, but incoming requests can
// still start it: Container Apps has no way to fully stop an app. If the
// count is already n, it changes nothing (an update would still create a
// revision).
//
// With wait, it waits for the resulting revision: at 0 until it's
// provisioned, since it may carry an image that never starts and doesn't
// need to; above 0 until it's ready. Neither waits for replicas to stop,
// which takes a 300-second cool-down.
func (c *Client) SetMinReplicas(ctx context.Context, group, app string, n int, wait bool) error {
	before, err := c.GetApp(ctx, group, app)
	if err != nil {
		return err
	}
	latest := before.Properties.LatestRevisionName
	if m := before.Properties.Template.Scale.MinReplicas; m != nil && *m == n {
		fmt.Fprintf(c.Log, "%s: min replicas already %d\n", app, n)
	} else {
		from := "unset"
		if m != nil {
			from = strconv.Itoa(*m)
		}
		fmt.Fprintf(c.Log, "%s: min replicas %s -> %d\n", app, from, n)
		after, err := c.UpdateApp(ctx, group, app, Update{MinReplicas: &n})
		if err != nil {
			return err
		}
		latest = after.Properties.LatestRevisionName
	}
	if !wait || latest == "" {
		return nil
	}
	goal := Ready
	if n == 0 {
		goal = Provisioned
	}
	return c.Wait(ctx, group, app, latest, goal)
}

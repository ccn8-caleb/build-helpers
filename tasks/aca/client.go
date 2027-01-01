package aca

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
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
	// FailFast ends a wait as soon as a replica of the revision reports a
	// container that can't start and won't recover (see FatalReasons),
	// instead of when Container Apps gives up about 10 minutes later.
	FailFast bool
	// AllowNoTraffic lets Deploy create a revision that gets no requests,
	// because the app's traffic is pinned to others.
	AllowNoTraffic bool
}

// NewClient returns a Client that runs the real az CLI.
func NewClient(log io.Writer) *Client {
	return &Client{
		Run: func(ctx context.Context, args ...string) ([]byte, error) {
			return execx.Output(ctx, "", "az", args...)
		},
		Log:      log,
		Poll:     10 * time.Second,
		FailFast: true,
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
			ActiveRevisionsMode string   `json:"activeRevisionsMode"` // Single (default) or Multiple
			Ingress             *Ingress `json:"ingress"`             // nil when the app takes no requests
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

// Ingress is how requests reach an app.
type Ingress struct {
	Traffic []TrafficWeight `json:"traffic"`
}

// TrafficWeight sends a share of an app's requests to one revision: a fixed
// one, by name, or whichever is the latest.
type TrafficWeight struct {
	LatestRevision bool   `json:"latestRevision"`
	RevisionName   string `json:"revisionName"` // empty with LatestRevision
	Weight         int    `json:"weight"`       // percent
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
		TrafficWeight     int    `json:"trafficWeight"` // percent
		Template          struct {
			Scale struct {
				MinReplicas *int `json:"minReplicas"` // nil means 0
			} `json:"scale"`
		} `json:"template"`
	} `json:"properties"`
}

// Replica is the part of a revision's replica (az containerapp replica
// list) bh uses. Field names follow the Container Apps REST API.
type Replica struct {
	Name       string `json:"name"`
	Properties struct {
		RunningState        string             `json:"runningState"` // Running, NotRunning, Unknown
		RunningStateDetails string             `json:"runningStateDetails"`
		Containers          []ReplicaContainer `json:"containers"`
	} `json:"properties"`
}

// ReplicaContainer is one container of a replica. The API documents
// RunningState and RestartCount; why a container is waiting is only in
// the free text of RunningStateDetails, as "Container is waiting with
// reason: ImagePullBackOff on <node>.".
type ReplicaContainer struct {
	Name                string `json:"name"`
	RunningState        string `json:"runningState"` // Running, Terminated, Waiting
	RunningStateDetails string `json:"runningStateDetails"`
	RestartCount        int    `json:"restartCount"`
	Ready               bool   `json:"ready"`
}

// GetApp returns the container app.
func (c *Client) GetApp(ctx context.Context, group, app string) (App, error) {
	var a App
	err := c.az(ctx, &a, "show", "--name", app, "--resource-group", group)
	return a, err
}

// settled returns the app once Azure isn't updating it. While Azure is, show
// gives the values from before the update, so a decision made from them is
// lost when it finishes: a minimum that's "already 0" becomes 1. An update
// can outlive the az that started it (one stopped at a time limit, or
// --no-wait), or be somebody else's.
//
// The first read must succeed: that's where a mistyped name shows.
func (c *Client) settled(ctx context.Context, group, app string) (App, error) {
	a, err := c.GetApp(ctx, group, app)
	if err != nil || a.Properties.ProvisioningState != updating {
		return a, err
	}
	return c.waitSettled(ctx, group, app)
}

// updating is an app's provisioning state while Azure works on an update.
const updating = "InProgress"

// waitSettled waits until Azure isn't updating the app, and returns it. Unlike
// settled, it also tries again when the first read fails.
func (c *Client) waitSettled(ctx context.Context, group, app string) (App, error) {
	var a App
	err := workload.Waiter{
		Name: app, Log: c.Log, Poll: cmp.Or(c.Poll, 10*time.Second),
		Check: func(ctx context.Context) (State, string, error) {
			var err error
			if a, err = c.GetApp(ctx, group, app); err != nil {
				return Failed, "", err
			}
			if a.Properties.ProvisioningState == updating {
				return InProgress, "waiting for Azure to finish an update that's still running", nil
			}
			return Completed, "", nil
		},
	}.Wait(ctx)
	return a, err
}

// GetRevision returns one revision of the app.
func (c *Client) GetRevision(ctx context.Context, group, app, revision string) (Revision, error) {
	var r Revision
	err := c.az(ctx, &r, "revision", "show", "--name", app, "--resource-group", group, "--revision", revision)
	return r, err
}

// ListRevisions returns the app's active revisions.
func (c *Client) ListRevisions(ctx context.Context, group, app string) ([]Revision, error) {
	var rs []Revision
	err := c.az(ctx, &rs, "revision", "list", "--name", app, "--resource-group", group)
	return rs, err
}

// ListReplicas returns the revision's replicas. It's empty when the
// revision has none, for example once it's scaled to zero.
func (c *Client) ListReplicas(ctx context.Context, group, app, revision string) ([]Replica, error) {
	var rs []Replica
	err := c.az(ctx, &rs, "replica", "list", "--name", app, "--resource-group", group, "--revision", revision)
	return rs, err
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

// multipleRevisions reports whether the app keeps old revisions active next to
// a new one, instead of stopping them.
func (a App) multipleRevisions() bool {
	return strings.EqualFold(a.Properties.Configuration.ActiveRevisionsMode, "Multiple")
}

// NewRevisionTraffic returns the percentage of the app's requests that a new
// revision would get, and which revisions get the rest, for messages.
//
// That's 100 in single-revision mode, where Azure moves all traffic to a new
// revision once it's ready, and for an app without ingress, which has no
// traffic to share out. In multiple-revision mode it's what the traffic rules
// give the latest revision: nothing, if they only name fixed revisions.
func NewRevisionTraffic(a App) (percent int, rest string) {
	cfg := a.Properties.Configuration
	if !a.multipleRevisions() || cfg.Ingress == nil || len(cfg.Ingress.Traffic) == 0 {
		return 100, ""
	}
	var others []string
	for _, t := range cfg.Ingress.Traffic {
		switch {
		case t.LatestRevision:
			percent += t.Weight
		case t.Weight > 0:
			others = append(others, fmt.Sprintf("%s (%d%%)", t.RevisionName, t.Weight))
		}
	}
	return percent, strings.Join(others, ", ")
}

// State is where a rollout stands.
type State = workload.State

// Rollout states reported by Progress.
const (
	InProgress = workload.InProgress
	Completed  = workload.Completed
	Failed     = workload.Failed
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

// orUnknown is s, or "unknown" for a state Azure left empty.
func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// Wait polls the app and revision until Progress reports goal reached or
// failed, or ctx ends. It logs the summary whenever it changes, and on
// failure the app's recent system logs.
//
// Unless only provisioning is wanted, it also reads the revision's
// replicas while it waits and logs each container problem once as it
// appears; with FailFast, a fatal one ends the wait. Azure's own verdict
// (ActivationFailed) takes about 10 minutes, while replica state shows a
// missing image or a crash loop as soon as the replica retries. A replica
// list that fails or is empty is no signal either way.
func (c *Client) Wait(ctx context.Context, group, app, revision string, goal Goal) error {
	w := workload.Waiter{
		Name: app, Log: c.Log, Poll: cmp.Or(c.Poll, 10*time.Second),
		Check: func(ctx context.Context) (State, string, error) {
			a, err := c.GetApp(ctx, group, app)
			if err != nil {
				return Failed, "", err
			}
			rev, err := c.GetRevision(ctx, group, app, revision)
			if err != nil {
				return Failed, "", err
			}
			state, summary := Progress(a, rev, goal)
			return state, summary, nil
		},
		Explain: func() { c.logSystemLogs(group, app, revision) },
	}
	if goal != Provisioned {
		once := workload.Once{Log: c.Log}
		w.Watch = func(ctx context.Context) string {
			replicas, err := c.ListReplicas(ctx, group, app, revision)
			if err != nil {
				return ""
			}
			for _, p := range ReplicaProblems(replicas) {
				once.Print(p.Replica+"/"+p.Container+"/"+p.Reason, p)
				if c.FailFast && p.Fatal {
					return "a replica is in " + p.Reason
				}
			}
			return ""
		}
	}
	return w.Wait(ctx)
}

// WaitLatest waits until the app's latest revision is [Healthy]. During an
// update the latest revision is still the one before it, so it waits for the
// update first.
func (c *Client) WaitLatest(ctx context.Context, group, app string) error {
	a, err := c.settled(ctx, group, app)
	if err != nil {
		return err
	}
	return c.Wait(ctx, group, app, a.Properties.LatestRevisionName, Healthy)
}

// FatalReasons are container waiting reasons that don't fix themselves; see
// [workload.FatalReasons]. With FailFast, a replica in one of them ends the
// wait.
var FatalReasons = workload.FatalReasons

// Problem is a container of a replica that is waiting to start for a
// reason other than being created.
type Problem struct {
	Replica, Container, Reason string
	Restarts                   int
	Fatal                      bool // Reason is one of FatalReasons
}

// String formats the problem as Wait prints it.
func (p Problem) String() string {
	s := fmt.Sprintf("replica %s, container %s: %s", p.Replica, p.Container, p.Reason)
	if p.Restarts > 0 {
		s += fmt.Sprintf(" (%d restarts)", p.Restarts)
	}
	return s
}

// ReplicaProblems finds the replicas' waiting containers, other than
// those still starting (startingReasons). A waiting container whose
// reason can't be read from its details is left out: no signal, rather
// than a guess.
func ReplicaProblems(replicas []Replica) []Problem {
	var out []Problem
	for _, r := range replicas {
		for _, ct := range r.Properties.Containers {
			if ct.RunningState != "Waiting" {
				continue
			}
			reason := WaitingReason(ct.RunningStateDetails)
			if reason == "" || slices.Contains(startingReasons, reason) {
				continue
			}
			out = append(out, Problem{Replica: r.Name, Container: ct.Name, Reason: reason,
				Restarts: ct.RestartCount, Fatal: slices.Contains(FatalReasons, reason)})
		}
	}
	return out
}

// startingReasons are waiting reasons of a container that is still
// starting, which ReplicaProblems doesn't report. On real Container Apps
// a new replica's container waits with PullingImage, and between pull
// attempts with Unknown, before ImagePullBackOff or a crash.
var startingReasons = []string{"ContainerCreating", "PodInitializing", "PullingImage", "Unknown"}

// waitingReason captures the reason in a waiting container's details; see
// [WaitingReason].
var waitingReason = regexp.MustCompile(`with reason:\s*([A-Za-z]+)`)

// WaitingReason reads the reason from a waiting container's details
// ("Container is waiting with reason: CrashLoopBackOff on <node>."), or
// returns "" if the text doesn't have that shape.
func WaitingReason(details string) string {
	if m := waitingReason.FindStringSubmatch(details); m != nil {
		return m[1]
	}
	return ""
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
// line (a message's line breaks become spaces), and reports whether to
// show it: not when it's blank, and with revision given, only when the
// entry names that revision or, without a revision name, mentions it in
// its message. That drops other revisions' entries and az's own ones
// ("Connecting to the events collector..."), but keeps Azure's
// "provisioning timed out" entries, which name the revision only in their
// text. A line that isn't a JSON entry, or has no message, is shown as it
// is, so nothing is hidden if az's format changes.
func FormatSystemLog(raw, revision string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	var e SystemLog
	if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Msg == "" {
		return raw, true
	}
	if revision != "" && e.RevisionName != revision &&
		(e.RevisionName != "" || !strings.Contains(e.Msg, revision)) {
		return "", false
	}
	var parts []string
	for _, p := range []string{e.TimeStamp, e.Type, e.Reason, e.ReplicaName} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(append(parts, oneLine(e.Msg)), "  "), true
}

// oneLine joins a message's lines with spaces, except before a line that
// starts with punctuation (Azure ends some messages with "\n."), so each
// entry prints as one line.
func oneLine(msg string) string {
	var b strings.Builder
	for _, l := range strings.Split(msg, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || (l == "." && strings.HasSuffix(b.String(), ".")) {
			continue
		}
		if b.Len() > 0 && !strings.ContainsAny(l[:1], ".,;:!?)]}") {
			b.WriteByte(' ')
		}
		b.WriteString(l)
	}
	return b.String()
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
//
// It changes nothing, and returns an error, when the app's traffic is pinned
// to other revisions ([NewRevisionTraffic]): the new one would be healthy, but
// nobody would reach it. AllowNoTraffic deploys it all the same. Moving
// traffic is left to whoever pinned it.
//
// It waits for an update that's still running first. If its own update fails
// because Azure rejects it, Deploy puts the app back as it was (putBack)
// before it returns the error.
func (c *Client) Deploy(ctx context.Context, group, app, container, image string, minReplicas *int, wait bool) (DeployResult, error) {
	before, err := c.settled(ctx, group, app)
	if err != nil {
		return DeployResult{}, err
	}
	name, prev, err := SelectContainer(before.Properties.Template.Containers, container, app)
	if err != nil {
		return DeployResult{}, err
	}
	switch percent, rest := NewRevisionTraffic(before); {
	case percent == 0 && rest != "" && !c.AllowNoTraffic:
		return DeployResult{PreviousImage: prev}, fmt.Errorf("%s: not deployed: the app's traffic is pinned to %s, so a new revision would get none. "+
			"To deploy without traffic on purpose, use bh aca deploy --allow-no-traffic. "+
			"To send all traffic to the latest revision, now and after every deploy, run: "+
			"az containerapp ingress traffic set --name %s --resource-group %s --revision-weight latest=100", app, rest, app, group)
	case rest != "":
		fmt.Fprintf(c.Log, "%s: the new revision will get %d%% of the traffic; the rest stays on %s\n", app, percent, rest)
	}
	fmt.Fprintf(c.Log, "%s: %s -> %s\n", app, prev, image)
	after, err := c.UpdateApp(ctx, group, app, Update{Image: image, Container: name, MinReplicas: minReplicas})
	if err != nil {
		minBefore := before.Properties.Template.Scale.MinReplicas
		if minBefore == nil && minReplicas != nil {
			minBefore = new(int) // unset means 0
		}
		c.putBack(ctx, group, app, Update{Image: prev, Container: name, MinReplicas: minBefore})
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

// putBackTimeout is how long undoing a rejected update may take, with the
// wait for Azure to finish it.
const putBackTimeout = 5 * time.Minute

// putBack undoes an update Azure rejected, by applying prev: the image and
// minimum replica count from before it.
//
// Azure checks some images while it updates an app, such as one in a
// registry the app can't pull from. When it rejects one, the running
// revision carries on, but the app is Failed and Azure keeps the rejected
// values: it adds them to every later update, and rejects that too, until
// one names a good image. Reading the app shows none of this except the
// Failed state: the image and minimum are still the old ones. So the state
// is what putBack goes by, and prev names both values, since a minimum left
// out would be the rejected one.
//
// An app that isn't Failed is left alone: the update never got that far
// (az couldn't reach Azure, say), or Azure accepted it and only az was
// stopped. In that last case Azure may still be at it, so putBack waits for
// that first. What it does, and any failure, is only
// logged, as the caller returns the rejection. It has its own time limit,
// so it still runs when ctx has ended.
func (c *Client) putBack(ctx context.Context, group, app string, prev Update) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), putBackTimeout)
	defer cancel()
	now, err := c.waitSettled(ctx, group, app)
	if err != nil {
		fmt.Fprintf(c.Log, "couldn't check the app after the failed update: %v\n", err)
		return
	}
	if now.Properties.ProvisioningState != "Failed" {
		return
	}
	with := ""
	if prev.MinReplicas != nil {
		with = fmt.Sprintf(", with min replicas %d", *prev.MinReplicas)
	}
	fmt.Fprintf(c.Log, "%s: Azure rejected the update; putting %s back%s\n", app, prev.Image, with)
	if _, err := c.UpdateApp(ctx, group, app, prev); err != nil {
		fmt.Fprintf(c.Log, "%s: putting %s back failed too: %v\n", app, prev.Image, err)
		fmt.Fprintf(c.Log, "%s: Azure may reject every update to the app until you deploy an image it accepts\n", app)
		return
	}
	fmt.Fprintf(c.Log, "%s: back on %s\n", app, prev.Image)
}

// SetMinReplicas sets the app's minimum replica count. At 0 the app scales
// to zero when idle and isn't billed for usage, but incoming requests can
// still start it: Container Apps has no way to fully stop an app. If the
// count is already n, it changes nothing. It waits for an update that's
// still running before it looks.
//
// With wait, it waits for the resulting revision: at 0 until it's
// provisioned, since it may carry an image that never starts and doesn't
// need to; above 0 until it's ready. Neither waits for replicas to stop,
// which takes a 300-second cool-down.
//
// The count belongs to a revision, and an existing one can't be changed. So in
// multiple-revision mode the others keep theirs: at 0, SetMinReplicas returns
// an error when one of them keeps the app running (othersRunning).
func (c *Client) SetMinReplicas(ctx context.Context, group, app string, n int, wait bool) error {
	before, err := c.settled(ctx, group, app)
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
	if percent, rest := NewRevisionTraffic(before); n > 0 && percent == 0 && rest != "" {
		fmt.Fprintf(c.Log, "%s: this only affects the latest revision, which gets no traffic; the traffic is on %s, which keeps its own minimum\n", app, rest)
	}
	if wait && latest != "" {
		goal := Ready
		if n == 0 {
			goal = Provisioned
		}
		if err := c.Wait(ctx, group, app, latest, goal); err != nil {
			return err
		}
	}
	if n == 0 && before.multipleRevisions() {
		return c.othersRunning(ctx, group, app, latest)
	}
	return nil
}

// othersRunning returns an error when active revisions other than latest have
// a minimum of 1 or more: they keep running, and billed, although the app was
// scaled to 0. It names them and gives the commands that stop them. bh doesn't
// run those itself, since without the revision that has the traffic the app
// answers 404, and the latest may not be fit to take over.
func (c *Client) othersRunning(ctx context.Context, group, app, latest string) error {
	// One read, through a Waiter because it may fail for a moment.
	var revisions []Revision
	err := workload.Waiter{
		Name: app, Log: c.Log, Poll: cmp.Or(c.Poll, 10*time.Second),
		Check: func(ctx context.Context) (State, string, error) {
			var err error
			revisions, err = c.ListRevisions(ctx, group, app)
			return Completed, "", err
		},
	}.Wait(ctx)
	if err != nil {
		return fmt.Errorf("couldn't check whether other revisions keep running: %w", err)
	}
	var names, stop strings.Builder
	traffic := false
	on := fmt.Sprintf("--name %s --resource-group %s", app, group)
	for _, r := range revisions {
		p := r.Properties
		if r.Name == latest || !p.Active || p.Template.Scale.MinReplicas == nil || *p.Template.Scale.MinReplicas == 0 {
			continue
		}
		fmt.Fprintf(&names, "\n  %s: minimum %d, %d%% of the traffic", r.Name, *p.Template.Scale.MinReplicas, p.TrafficWeight)
		fmt.Fprintf(&stop, "\n  az containerapp revision deactivate %s --revision %s", on, r.Name)
		traffic = traffic || p.TrafficWeight > 0
	}
	if names.Len() == 0 {
		return nil
	}
	move := ""
	if traffic {
		move = "\n  az containerapp ingress traffic set " + on + " --revision-weight latest=100"
	}
	return fmt.Errorf("%s: the latest revision is at 0, but the app keeps running: other revisions have a minimum of their own%s\nTo stop them, run:%s%s",
		app, names.String(), move, stop.String())
}

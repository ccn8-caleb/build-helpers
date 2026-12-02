package ecs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Client runs the aws CLI for ECS. Its fields make it testable: tests
// replace Run with canned responses and Poll with a short interval.
type Client struct {
	// Run executes `aws <args>` and returns stdout. Defaults to execx.Output.
	Run func(ctx context.Context, args ...string) ([]byte, error)
	// Region is passed as --region when set. Otherwise the CLI's own
	// configuration applies (AWS_REGION, the profile, ...).
	Region string
	// Log receives progress: service events, rollout state, diagnostics.
	Log io.Writer
	// Poll is how often Wait checks the service. Defaults to 10s.
	Poll time.Duration
}

// NewClient returns a Client that runs the real aws CLI.
func NewClient(region string, log io.Writer) *Client {
	return &Client{
		Run: func(ctx context.Context, args ...string) ([]byte, error) {
			return execx.Output(ctx, "", "aws", args...)
		},
		Region: region,
		Log:    log,
		Poll:   10 * time.Second,
	}
}

// aws runs an ECS subcommand with JSON output and decodes it into out
// (when not nil).
func (c *Client) aws(ctx context.Context, out any, args ...string) error {
	args = append([]string{"ecs"}, args...)
	if c.Region != "" {
		args = append(args, "--region", c.Region)
	}
	args = append(args, "--output", "json")
	data, err := c.Run(ctx, args...)
	if err != nil {
		return fmt.Errorf("aws %s %s: %w", args[0], args[1], err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("aws %s %s: reading its output: %w", args[0], args[1], err)
	}
	return nil
}

// Service is the part of an ECS service description bh uses.
type Service struct {
	ServiceName    string       `json:"serviceName"`
	Status         string       `json:"status"` // ACTIVE, DRAINING or INACTIVE
	DesiredCount   int          `json:"desiredCount"`
	RunningCount   int          `json:"runningCount"`
	PendingCount   int          `json:"pendingCount"`
	TaskDefinition string       `json:"taskDefinition"` // ARN of the primary deployment's task definition
	Deployments    []Deployment `json:"deployments"`
	Events         []Event      `json:"events"` // newest first
}

// Deployment is one of a service's deployments: the PRIMARY (newest) one,
// and ACTIVE ones still being replaced.
type Deployment struct {
	ID                 string `json:"id"`
	Status             string `json:"status"` // PRIMARY, ACTIVE or INACTIVE
	TaskDefinition     string `json:"taskDefinition"`
	DesiredCount       int    `json:"desiredCount"`
	RunningCount       int    `json:"runningCount"`
	PendingCount       int    `json:"pendingCount"`
	FailedTasks        int    `json:"failedTasks"`
	RolloutState       string `json:"rolloutState"` // IN_PROGRESS, COMPLETED or FAILED; empty for some deployment types
	RolloutStateReason string `json:"rolloutStateReason"`
}

// Event is a service event message, such as "has reached a steady state"
// or "unable to place a task".
type Event struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

// DescribeService returns the service, or an error naming why ECS couldn't
// find it.
func (c *Client) DescribeService(ctx context.Context, cluster, service string) (Service, error) {
	var out struct {
		Services []Service `json:"services"`
		Failures []struct {
			Arn    string `json:"arn"`
			Reason string `json:"reason"`
		} `json:"failures"`
	}
	if err := c.aws(ctx, &out, "describe-services", "--cluster", cluster, "--services", service); err != nil {
		return Service{}, err
	}
	if len(out.Failures) > 0 {
		return Service{}, fmt.Errorf("service %s in cluster %s: %s", service, cluster, strings.ToLower(out.Failures[0].Reason))
	}
	if len(out.Services) == 0 {
		return Service{}, fmt.Errorf("service %s not found in cluster %s", service, cluster)
	}
	return out.Services[0], nil
}

// TaskDefinition returns a task definition as raw JSON fields, so fields
// bh doesn't know about survive a re-registration unchanged.
func (c *Client) TaskDefinition(ctx context.Context, arn string) (map[string]any, error) {
	var out struct {
		TaskDefinition map[string]any `json:"taskDefinition"`
		Tags           []any          `json:"tags"`
	}
	if err := c.aws(ctx, &out, "describe-task-definition", "--task-definition", arn, "--include", "TAGS"); err != nil {
		return nil, err
	}
	if out.TaskDefinition == nil {
		return nil, fmt.Errorf("task definition %s: empty response", arn)
	}
	if len(out.Tags) > 0 {
		out.TaskDefinition["tags"] = out.Tags
	}
	return out.TaskDefinition, nil
}

// Register registers a task definition (the output of RegisterInput) and
// returns the new revision's ARN. The JSON goes through a temporary file:
// it can be larger than an argument may be, and it would flood the log.
func (c *Client) Register(ctx context.Context, td map[string]any) (string, error) {
	data, err := json.Marshal(td)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "bh-ecs-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "task-definition.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return "", err
	}
	var out struct {
		TaskDefinition struct {
			Arn string `json:"taskDefinitionArn"`
		} `json:"taskDefinition"`
	}
	if err := c.aws(ctx, &out, "register-task-definition", "--cli-input-json", "file://"+file); err != nil {
		return "", err
	}
	if out.TaskDefinition.Arn == "" {
		return "", fmt.Errorf("register-task-definition returned no ARN")
	}
	return out.TaskDefinition.Arn, nil
}

// UpdateService points the service at a task definition (when not empty)
// and/or sets its desired count (when not nil). A new task definition
// always starts a new deployment.
func (c *Client) UpdateService(ctx context.Context, cluster, service, taskDef string, desired *int) error {
	args := []string{"update-service", "--cluster", cluster, "--service", service}
	if taskDef != "" {
		args = append(args, "--task-definition", taskDef, "--force-new-deployment")
	}
	if desired != nil {
		args = append(args, "--desired-count", fmt.Sprint(*desired))
	}
	return c.aws(ctx, nil, args...)
}

// readOnlyFields are returned by describe-task-definition but rejected by
// register-task-definition.
var readOnlyFields = []string{
	"taskDefinitionArn", "revision", "status", "requiresAttributes", "compatibilities",
	"registeredAt", "registeredBy", "deregisteredAt",
}

// RegisterInput turns a described task definition into the input for
// registering a new revision: a copy without the read-only fields.
func RegisterInput(td map[string]any) map[string]any {
	out := make(map[string]any, len(td))
	for k, v := range td {
		if !slices.Contains(readOnlyFields, k) {
			out[k] = v
		}
	}
	return out
}

// SetImage sets the image of one container in a task definition (in
// place) and returns the image it replaced. container picks the container
// by name; when empty, the task definition must have exactly one
// container, or one named like service.
func SetImage(td map[string]any, container, service, image string) (string, error) {
	defs, _ := td["containerDefinitions"].([]any)
	var names []string
	var match map[string]any
	for _, d := range defs {
		def, ok := d.(map[string]any)
		if !ok {
			continue
		}
		name, _ := def["name"].(string)
		names = append(names, name)
		if container != "" && name == container {
			match = def
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("the task definition has no containers")
	}
	if container == "" {
		switch {
		case len(names) == 1:
			match = defs[0].(map[string]any)
			container = names[0]
		case slices.Contains(names, service):
			match = defs[slices.Index(names, service)].(map[string]any)
			container = service
		default:
			return "", fmt.Errorf("the task definition has %d containers (%s); choose one with --container",
				len(names), strings.Join(names, ", "))
		}
	}
	if match == nil {
		return "", fmt.Errorf("no container named %q in the task definition (it has %s)", container, strings.Join(names, ", "))
	}
	prev, _ := match["image"].(string)
	match["image"] = image
	return prev, nil
}

// State is where a rollout stands.
type State int

// Rollout states reported by Progress.
const (
	InProgress State = iota
	Completed
	Failed
	// Missing: the service has no deployment of the task definition. Right
	// after update-service that can mean ECS hasn't shown it yet; after it
	// has been seen, that it was rolled back. Deploy tells the two apart.
	Missing
)

// AppearTimeout is how long Deploy waits for ECS to show the deployment it
// started before giving up.
var AppearTimeout = 2 * time.Minute

// Progress reports how the deployment of taskDef is going, and a one-line
// summary. With taskDef empty it follows the primary deployment. When the
// service has no such deployment it reports Missing.
//
// A deployment has completed when ECS says so (rolloutState COMPLETED), or,
// for deployment types without a rollout state, when it is the only one
// left and all its tasks are running. It has failed when ECS marks it
// FAILED (the deployment circuit breaker), when a newer deployment took
// over (a rollback), or when the service is being deleted.
func Progress(svc Service, taskDef string) (State, string) {
	if svc.Status != "" && svc.Status != "ACTIVE" {
		return Failed, "the service is " + strings.ToLower(svc.Status)
	}
	var d *Deployment
	for i := range svc.Deployments {
		dep := &svc.Deployments[i]
		if (taskDef == "" && dep.Status == "PRIMARY") || (taskDef != "" && dep.TaskDefinition == taskDef) {
			d = dep
			break
		}
	}
	if d == nil {
		return Missing, "no deployment of " + taskDef[strings.LastIndex(taskDef, "/")+1:] + " yet"
	}
	summary := fmt.Sprintf("%d/%d running, %d pending", d.RunningCount, d.DesiredCount, d.PendingCount)
	if d.FailedTasks > 0 {
		summary += fmt.Sprintf(", %d failed", d.FailedTasks)
	}
	switch {
	case d.RolloutState == "FAILED":
		reason := d.RolloutStateReason
		if reason == "" {
			reason = "rollout failed"
		}
		return Failed, reason + " (" + summary + ")"
	case d.Status != "PRIMARY":
		return Failed, "a newer deployment replaced it; it was probably rolled back (" + summary + ")"
	case d.RolloutState == "COMPLETED":
		return Completed, summary
	case d.RolloutState == "" && len(svc.Deployments) == 1 && d.RunningCount == d.DesiredCount && d.PendingCount == 0:
		return Completed, summary
	}
	return InProgress, summary
}

// ScaleProgress reports whether the service has reached count running
// tasks. Scaling doesn't start a deployment, so rollout states don't apply.
func ScaleProgress(svc Service, count int) (State, string) {
	if svc.Status != "" && svc.Status != "ACTIVE" {
		return Failed, "the service is " + strings.ToLower(svc.Status)
	}
	summary := fmt.Sprintf("%d/%d running, %d pending", svc.RunningCount, count, svc.PendingCount)
	if svc.DesiredCount != count {
		return Failed, fmt.Sprintf("desired count changed to %d by something else (%s)", svc.DesiredCount, summary)
	}
	if svc.RunningCount == count && svc.PendingCount == 0 {
		return Completed, summary
	}
	return InProgress, summary
}

// Wait polls the service until check reports it completed or failed, or
// ctx ends. It logs service events that aren't in seen as they appear, and
// the summary whenever it changes. On failure it logs why recent tasks of
// taskDef (all tasks, when empty) stopped.
func (c *Client) Wait(ctx context.Context, cluster, service, taskDef string, check func(Service) (State, string), seen map[string]bool) error {
	if seen == nil {
		seen = map[string]bool{}
	}
	poll := c.Poll
	if poll <= 0 {
		poll = 10 * time.Second
	}
	last := ""
	for {
		svc, err := c.DescribeService(ctx, cluster, service)
		if err != nil {
			if ctx.Err() != nil {
				c.logStoppedTasks(context.Background(), cluster, service, taskDef)
				return fmt.Errorf("%s: gave up waiting (%s)", service, last)
			}
			return err
		}
		c.logEvents(svc.Events, seen)
		state, summary := check(svc)
		if summary != last {
			fmt.Fprintf(c.Log, "%s: %s\n", service, summary)
			last = summary
		}
		switch state {
		case Completed:
			return nil
		case Failed, Missing:
			c.logStoppedTasks(ctx, cluster, service, taskDef)
			return fmt.Errorf("%s: %s", service, summary)
		}
		select {
		case <-ctx.Done():
			c.logStoppedTasks(context.Background(), cluster, service, taskDef)
			return fmt.Errorf("%s: gave up waiting (%s)", service, summary)
		case <-time.After(poll):
		}
	}
}

// EventIDs returns the IDs of a service's current events, so Wait only
// logs the ones that appear after this point.
func EventIDs(svc Service) map[string]bool {
	seen := map[string]bool{}
	for _, e := range svc.Events {
		seen[e.ID] = true
	}
	return seen
}

func (c *Client) logEvents(events []Event, seen map[string]bool) {
	for i := len(events) - 1; i >= 0; i-- { // oldest first
		if e := events[i]; !seen[e.ID] {
			seen[e.ID] = true
			fmt.Fprintf(c.Log, "  event: %s\n", e.Message)
		}
	}
}

// StoppedTask is a task that stopped, with the reasons ECS gives.
type StoppedTask struct {
	Arn            string `json:"taskArn"`
	TaskDefinition string `json:"taskDefinitionArn"`
	StoppedReason  string `json:"stoppedReason"`
	Containers     []struct {
		Name     string `json:"name"`
		ExitCode *int   `json:"exitCode"`
		Reason   string `json:"reason"`
	} `json:"containers"`
}

// StoppedTasks returns up to max recently stopped tasks of the service,
// only those of taskDef when it isn't empty.
func (c *Client) StoppedTasks(ctx context.Context, cluster, service, taskDef string, max int) ([]StoppedTask, error) {
	var list struct {
		TaskArns []string `json:"taskArns"`
	}
	if err := c.aws(ctx, &list, "list-tasks", "--cluster", cluster, "--service-name", service, "--desired-status", "STOPPED"); err != nil {
		return nil, err
	}
	if len(list.TaskArns) == 0 {
		return nil, nil
	}
	if len(list.TaskArns) > 100 { // describe-tasks takes at most 100
		list.TaskArns = list.TaskArns[:100]
	}
	var out struct {
		Tasks []StoppedTask `json:"tasks"`
	}
	args := append([]string{"describe-tasks", "--cluster", cluster, "--tasks"}, list.TaskArns...)
	if err := c.aws(ctx, &out, args...); err != nil {
		return nil, err
	}
	var tasks []StoppedTask
	for _, t := range out.Tasks {
		if taskDef == "" || t.TaskDefinition == taskDef {
			tasks = append(tasks, t)
		}
		if len(tasks) == max {
			break
		}
	}
	return tasks, nil
}

// logStoppedTasks explains a failed rollout: why its tasks stopped. This
// is usually the actual error (a crash, a failed health check, an image
// that can't be pulled). Problems getting it are only logged.
func (c *Client) logStoppedTasks(ctx context.Context, cluster, service, taskDef string) {
	tasks, err := c.StoppedTasks(ctx, cluster, service, taskDef, 5)
	if err != nil {
		fmt.Fprintf(c.Log, "(couldn't list stopped tasks: %v)\n", err)
		return
	}
	if len(tasks) == 0 {
		return
	}
	fmt.Fprintf(c.Log, "Recently stopped tasks:\n")
	for _, t := range tasks {
		fmt.Fprintf(c.Log, "  %s: %s\n", t.Arn[strings.LastIndex(t.Arn, "/")+1:], t.StoppedReason)
		for _, ct := range t.Containers {
			line := "    container " + ct.Name
			if ct.ExitCode != nil {
				line += fmt.Sprintf(": exit code %d", *ct.ExitCode)
			}
			if ct.Reason != "" {
				line += ": " + ct.Reason
			}
			fmt.Fprintln(c.Log, line)
		}
	}
}

// DeployResult describes a finished deploy.
type DeployResult struct {
	TaskDefinition string // ARN of the newly registered revision
	PreviousImage  string
}

// Deploy rolls service out with image: it copies the service's current
// task definition with the container's image replaced, registers that as
// a new revision, and points the service at it. With wait, it then waits
// for the rollout like Wait.
func (c *Client) Deploy(ctx context.Context, cluster, service, container, image string, wait bool) (DeployResult, error) {
	svc, err := c.DescribeService(ctx, cluster, service)
	if err != nil {
		return DeployResult{}, err
	}
	td, err := c.TaskDefinition(ctx, svc.TaskDefinition)
	if err != nil {
		return DeployResult{}, err
	}
	in := RegisterInput(td)
	prev, err := SetImage(in, container, service, image)
	if err != nil {
		return DeployResult{}, fmt.Errorf("%s (task definition %s)", err, svc.TaskDefinition)
	}
	fmt.Fprintf(c.Log, "%s: %s -> %s\n", service, prev, image)
	arn, err := c.Register(ctx, in)
	if err != nil {
		return DeployResult{}, err
	}
	fmt.Fprintf(c.Log, "%s: registered %s\n", service, arn[strings.LastIndex(arn, "/")+1:])
	if err := c.UpdateService(ctx, cluster, service, arn, nil); err != nil {
		return DeployResult{TaskDefinition: arn, PreviousImage: prev}, err
	}
	res := DeployResult{TaskDefinition: arn, PreviousImage: prev}
	if !wait {
		return res, nil
	}
	return res, c.Wait(ctx, cluster, service, arn, deployCheck(arn, time.Now()), EventIDs(svc))
}

// deployCheck follows the deployment of taskDef, which Deploy started at
// start. Until the deployment shows up it counts as starting, for at most
// AppearTimeout; once it has shown up, its disappearance is a rollback.
func deployCheck(taskDef string, start time.Time) func(Service) (State, string) {
	appeared := false
	return func(s Service) (State, string) {
		state, summary := Progress(s, taskDef)
		switch {
		case state != Missing:
			appeared = true
			return state, summary
		case appeared:
			return Failed, "the deployment is gone; it was probably rolled back"
		case time.Since(start) > AppearTimeout:
			return Failed, fmt.Sprintf("ECS didn't start a deployment of %s within %s", taskDef, AppearTimeout)
		}
		return InProgress, "waiting for ECS to start the deployment"
	}
}

// Scale sets the service's desired count and, with wait, waits until that
// many tasks of the primary deployment are running.
func (c *Client) Scale(ctx context.Context, cluster, service string, count int, wait bool) error {
	svc, err := c.DescribeService(ctx, cluster, service)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Log, "%s: desired count %d -> %d\n", service, svc.DesiredCount, count)
	if err := c.UpdateService(ctx, cluster, service, "", &count); err != nil {
		return err
	}
	if !wait {
		return nil
	}
	check := func(s Service) (State, string) { return ScaleProgress(s, count) }
	return c.Wait(ctx, cluster, service, "", check, EventIDs(svc))
}

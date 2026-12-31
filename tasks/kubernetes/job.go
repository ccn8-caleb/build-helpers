package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// jobRunCmd is `bh kubernetes job-run`: [Client.RunJob] within --timeout,
// with the Job's logs on stdout. RunJob's errors already carry their exit
// code, so they're returned as they are.
func jobRunCmd() *cobra.Command {
	var (
		scope    Scope
		timeout  time.Duration
		failFast bool
	)
	cmd := &cobra.Command{
		Use:   "job-run FILE",
		Short: "Run a Job from a manifest and wait until it completes or fails, showing its logs",
		Long: "Create the Job in FILE and wait until Kubernetes marks it complete or failed: for smoke\n" +
			"tests, migrations and other one-off tasks in a pipeline. FILE must hold exactly one Job.\n\n" +
			"A Job with a fixed metadata.name replaces the previous run: a Job of that name is deleted\n" +
			"first (its spec can't be changed in place). With metadata.generateName, every run is a\n" +
			"new Job and nothing is deleted.\n\n" +
			"It fails when the Job fails (its backoffLimit or activeDeadlineSeconds ran out), and at\n" +
			"--timeout. While waiting, each pod that fails or gets stuck is printed. With --fail-fast\n" +
			"(the default), a pod that can't pull its image or has a bad container config fails the\n" +
			"run at once instead of at --timeout; the Job is left in the cluster to inspect.\n\n" +
			"On success, the logs of the pod that succeeded go to stdout. On failure, the last log\n" +
			"lines of the failed pods go to stderr.",
		Example: "  bh k8s job-run tests/smoke.yaml\n" +
			"  bh k8s job-run -n prod --timeout 15m migrate.yaml",
		Args: cli.Args(cobra.ExactArgs(1)),
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return []string{"yaml", "yml", "json"}, cobra.ShellCompDirectiveFilterFileExt
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			file := args[0]
			if st, err := os.Stat(file); err != nil || st.IsDir() {
				return cli.Usagef("%s: not a manifest file", file)
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			c := NewClient("", scope.Context, scope.Namespace, cmd.ErrOrStderr())
			c.FailFast = failFast
			res, err := c.RunJob(ctx, file)
			if err != nil {
				return err
			}
			fmt.Fprint(cmd.OutOrStdout(), res.Logs)
			return nil
		},
	}
	AddScopeFlags(cmd, &scope, true)
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long to wait for the Job, e.g. 5m")
	_ = cmd.RegisterFlagCompletionFunc("timeout", cli.FixedCompletions("2m", "5m", "10m", "30m"))
	cmd.Flags().BoolVar(&failFast, "fail-fast", true, "fail as soon as a pod can't pull its image or has a bad container config")
	return cmd
}

// Job is the part of a Kubernetes Job bh uses.
type Job struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name         string `json:"name"`
		GenerateName string `json:"generateName"`
		Namespace    string `json:"namespace"`
		UID          string `json:"uid"`
	} `json:"metadata"`
	Spec struct {
		Completions *int `json:"completions"`
	} `json:"spec"`
	Status struct {
		Active     int `json:"active"`
		Succeeded  int `json:"succeeded"`
		Failed     int `json:"failed"`
		Conditions []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
	} `json:"status"`
}

// JobProgress reports whether a Job has finished, from its conditions:
// Complete (or SuccessCriteriaMet) means it succeeded, Failed (or
// FailureTarget, which Kubernetes sets while the last pods stop) means it
// failed, with Kubernetes' reason and message.
func JobProgress(j Job) (State, string) {
	completions := 1
	if j.Spec.Completions != nil {
		completions = *j.Spec.Completions
	}
	st := j.Status
	summary := fmt.Sprintf("%d active, %d/%d succeeded, %d failed", st.Active, st.Succeeded, completions, st.Failed)
	for _, cond := range st.Conditions {
		if cond.Status != "True" {
			continue
		}
		switch cond.Type {
		case "Failed", "FailureTarget":
			msg := cond.Reason
			if cond.Message != "" {
				msg += ": " + cond.Message
			}
			return Failed, msg + " (" + summary + ")"
		case "Complete", "SuccessCriteriaMet":
			return Completed, summary
		}
	}
	return InProgress, summary
}

// JobResult describes a Job that completed.
type JobResult struct {
	Name string
	Logs string // of the pod that succeeded
}

// RunJob creates the single Job in file and waits for it, as `bh k8s
// job-run` describes. A fixed name replaces a previous Job of that name. A
// file that doesn't hold exactly one Job is a usage error (exit 2); a Job
// that fails, or doesn't finish before ctx ends, is a failure (exit 1).
func (c *Client) RunJob(ctx context.Context, file string) (JobResult, error) {
	// kubectl reads the manifest (YAML or JSON, one or several documents).
	// Its errors are failures, not usage errors: it may need the cluster to
	// map kinds, and the cluster may be down.
	var parsed json.RawMessage
	if err := c.kubectl(ctx, &parsed, "create", "--dry-run=client", "-f", file); err != nil {
		return JobResult{}, cli.Failf("%s: %v", file, err)
	}
	manifest, err := SingleJob(parsed)
	if err != nil {
		return JobResult{}, cli.Usagef("%s: %v", file, err)
	}
	if c.Namespace == "" {
		c.Namespace = manifest.Metadata.Namespace
	}
	if name := manifest.Metadata.Name; name != "" {
		if err := c.kubectl(ctx, nil, "delete", "job", name, "--ignore-not-found", "--wait"); err != nil {
			return JobResult{}, cli.Failf("%v", err)
		}
	}
	var job Job
	if err := c.kubectl(ctx, &job, "create", "-f", file); err != nil {
		return JobResult{}, cli.Failf("%v", err)
	}
	name := job.Metadata.Name
	fmt.Fprintf(c.Log, "job/%s: created\n", name)
	if err := c.waitJob(ctx, job); err != nil {
		return JobResult{Name: name}, cli.Failf("job/%s: %v", name, err)
	}
	return JobResult{Name: name, Logs: c.succeededLogs(job.Metadata.UID)}, nil
}

// SingleJob returns the one Job in kubectl's JSON for a manifest: an
// object, or a List when the file holds several documents.
func SingleJob(data []byte) (Job, error) {
	var head struct {
		Kind  string            `json:"kind"`
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return Job{}, err
	}
	if head.Kind == "List" {
		if len(head.Items) != 1 {
			return Job{}, fmt.Errorf("holds %d objects, want exactly one Job", len(head.Items))
		}
		data = head.Items[0]
	}
	var j Job
	if err := json.Unmarshal(data, &j); err != nil {
		return Job{}, err
	}
	if j.Kind != "Job" {
		return Job{}, fmt.Errorf("holds a %s, want a Job", j.Kind)
	}
	if j.Metadata.Name == "" && j.Metadata.GenerateName == "" {
		return Job{}, fmt.Errorf("the Job has neither metadata.name nor metadata.generateName")
	}
	return j, nil
}

// waitJob polls the Job until JobProgress reports it finished, or ctx ends.
// Its pods are found by the Job's UID, so pods of an earlier Job with the
// same name don't count. Pods that fail or get stuck are logged once each;
// with FailFast, a stuck one (FatalReasons) ends the wait.
func (c *Client) waitJob(ctx context.Context, job Job) error {
	poll := c.Poll
	if poll <= 0 {
		poll = 5 * time.Second
	}
	name, uid := job.Metadata.Name, job.Metadata.UID
	last := ""
	seen := map[string]bool{}
	fail := func(msg string) error {
		c.failedLogs(uid)
		return fmt.Errorf("%s", msg)
	}
	for {
		var j Job
		if err := c.kubectl(ctx, &j, "get", "job", name); err != nil {
			if ctx.Err() != nil {
				return fail("gave up waiting (" + last + ")")
			}
			return err
		}
		state, summary := JobProgress(j)
		if summary != last {
			fmt.Fprintf(c.Log, "job/%s: %s\n", name, summary)
			last = summary
		}
		switch state {
		case Completed:
			return nil
		case Failed:
			return fail(summary)
		}
		if pods, err := c.jobPods(ctx, uid); err == nil {
			for _, p := range pods {
				if p.Status.Phase == "Failed" {
					if key := p.Metadata.Name + "/failed"; !seen[key] {
						seen[key] = true
						fmt.Fprintf(c.Log, "  pod %s failed%s\n", p.Metadata.Name, exitSummary(p))
					}
				}
				for _, pr := range podProblems(p) {
					if key := pr.Pod + "/" + pr.Container + "/" + pr.Reason; !seen[key] {
						seen[key] = true
						fmt.Fprintf(c.Log, "  %s\n", pr)
					}
					if c.FailFast && pr.Fatal {
						return fail(fmt.Sprintf("a pod is in %s (%s)", pr.Reason, summary))
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return fail("gave up waiting (" + summary + ")")
		case <-time.After(poll):
		}
	}
}

// jobPods lists the pods of the Job with this UID.
func (c *Client) jobPods(ctx context.Context, uid string) ([]Pod, error) {
	var list struct {
		Items []Pod `json:"items"`
	}
	err := c.kubectl(ctx, &list, "get", "pods", "-l", "batch.kubernetes.io/controller-uid="+uid)
	return list.Items, err
}

// exitSummary describes how a failed pod's containers ended, e.g.
// " (container check: exit code 1, Error)".
func exitSummary(p Pod) string {
	var parts []string
	for _, cs := range p.Status.ContainerStatuses {
		if t := cs.State.Terminated; t != nil && t.ExitCode != 0 {
			parts = append(parts, fmt.Sprintf("container %s: exit code %d, %s", cs.Name, t.ExitCode, t.Reason))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

// succeededLogs returns the logs of the Job's pod that succeeded. Problems
// reading them are only logged: the Job itself succeeded.
func (c *Client) succeededLogs(uid string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pods, err := c.jobPods(ctx, uid)
	if err != nil {
		fmt.Fprintf(c.Log, "(couldn't list the Job's pods: %v)\n", err)
		return ""
	}
	for _, p := range pods {
		if p.Status.Phase != "Succeeded" {
			continue
		}
		out, err := c.Run(ctx, c.scoped("logs", p.Metadata.Name, "--all-containers")...)
		if err != nil {
			fmt.Fprintf(c.Log, "(couldn't read logs of %s: %v)\n", p.Metadata.Name, err)
			return ""
		}
		return string(out)
	}
	return ""
}

// failedLogs logs the last lines of up to three of the Job's failed or
// stuck pods. Problems reading them are only logged.
func (c *Client) failedLogs(uid string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pods, err := c.jobPods(ctx, uid)
	if err != nil {
		return
	}
	shown := 0
	for _, p := range pods {
		if p.Status.Phase == "Succeeded" || !started(p) || shown == 3 {
			continue
		}
		out, err := c.Run(ctx, c.scoped("logs", p.Metadata.Name, "--all-containers", "--tail", "30")...)
		if err != nil {
			continue
		}
		if text := strings.TrimSpace(string(out)); text != "" {
			shown++
			fmt.Fprintf(c.Log, "Last logs of %s:\n", p.Metadata.Name)
			for _, line := range strings.Split(text, "\n") {
				fmt.Fprintln(c.Log, "  "+line)
			}
		}
	}
}

// started reports whether any container of the pod has run, so it may have
// logs. kubectl logs fails noisily on a pod whose containers never started
// (an image that can't be pulled).
func started(p Pod) bool {
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Waiting == nil || cs.LastState.Terminated != nil {
			return true
		}
	}
	return false
}

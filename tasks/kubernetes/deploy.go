package kubernetes

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/workload"
)

// Client runs kubectl against one cluster and namespace. As with ecs.Client
// and aca.Client, tests replace Run with canned responses.
type Client struct {
	// Run executes `kubectl <args>` and returns stdout. Defaults to execx.Output.
	Run func(ctx context.Context, args ...string) ([]byte, error)
	// Kubeconfig, Context and Namespace scope every call; empty means
	// kubectl's defaults.
	Kubeconfig, Context, Namespace string
	// Log receives progress and diagnostics.
	Log io.Writer
	// Poll is how often Wait checks the rollout. Defaults to 5s.
	Poll time.Duration
	// FailFast ends a wait as soon as a new pod hits an error that won't
	// fix itself (see FatalReasons), instead of at the timeout.
	FailFast bool
}

// NewClient returns a Client that runs the real kubectl.
func NewClient(kubeconfig, kubeContext, namespace string, log io.Writer) *Client {
	return &Client{
		Run: func(ctx context.Context, args ...string) ([]byte, error) {
			return execx.Output(ctx, "", "kubectl", args...)
		},
		Kubeconfig: kubeconfig, Context: kubeContext, Namespace: namespace,
		Log: log, Poll: 5 * time.Second, FailFast: true,
	}
}

// kubectl runs a command in the client's scope, decoding JSON output into
// out when it isn't nil.
func (c *Client) kubectl(ctx context.Context, out any, args ...string) error {
	if c.Kubeconfig != "" {
		args = append(args, "--kubeconfig", c.Kubeconfig)
	}
	args = append(args, kubectlScope(c.Namespace, c.Context)...)
	if out != nil {
		args = append(args, "-o", "json")
	}
	data, err := c.Run(ctx, args...)
	if err != nil {
		return fmt.Errorf("kubectl %s: %w", args[0], err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("kubectl %s: reading its output: %w", args[0], err)
	}
	return nil
}

// Deployment is the part of a Kubernetes Deployment bh uses.
type Deployment struct {
	Metadata struct {
		Name       string `json:"name"`
		Generation int64  `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		Replicas *int `json:"replicas"`
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		Template struct {
			Spec struct {
				Containers []struct {
					Name  string `json:"name"`
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		Replicas           int   `json:"replicas"`
		UpdatedReplicas    int   `json:"updatedReplicas"`
		ReadyReplicas      int   `json:"readyReplicas"`
		AvailableReplicas  int   `json:"availableReplicas"`
		Conditions         []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
	} `json:"status"`
}

// Desired is the deployment's replica count (1 when unset, as in Kubernetes).
func (d Deployment) Desired() int {
	if d.Spec.Replicas == nil {
		return 1
	}
	return *d.Spec.Replicas
}

// Image returns the image of the named container in the pod template.
func (d Deployment) Image(container string) string {
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Name == container {
			return c.Image
		}
	}
	return ""
}

// GetDeployment returns a deployment.
func (c *Client) GetDeployment(ctx context.Context, name string) (Deployment, error) {
	var d Deployment
	err := c.kubectl(ctx, &d, "get", "deployment", name)
	return d, err
}

// State is where a rollout stands.
type State = workload.State

// Rollout states reported by Progress.
const (
	InProgress = workload.InProgress
	Completed  = workload.Completed
	Failed     = workload.Failed
)

// Progress reports how the rollout of image to container is going, for a
// rollout that started at generation gen. It follows the same rules as
// `kubectl rollout status`: done once the controller has seen the change
// and every replica is updated and available with no old ones left. It has
// failed when the deployment passes its progress deadline
// (ProgressDeadlineExceeded), or when the container's image is no longer
// ours (rolled back, or replaced by another deploy).
func Progress(d Deployment, gen int64, container, image string) (State, string) {
	desired := d.Desired()
	st := d.Status
	summary := fmt.Sprintf("%d/%d updated, %d available", st.UpdatedReplicas, desired, st.AvailableReplicas)
	if old := st.Replicas - st.UpdatedReplicas; old > 0 {
		summary += fmt.Sprintf(", %d old", old)
	}
	if got := d.Image(container); got != image {
		return Failed, fmt.Sprintf("the image was changed to %s by something else; rolled back? (%s)", got, summary)
	}
	for _, cond := range st.Conditions {
		if cond.Type == "Progressing" && cond.Status == "False" && cond.Reason == "ProgressDeadlineExceeded" {
			return Failed, cond.Message + " (" + summary + ")"
		}
	}
	switch {
	case st.ObservedGeneration < gen:
		return InProgress, "waiting for the deployment controller"
	case st.UpdatedReplicas < desired, st.Replicas > st.UpdatedReplicas, st.AvailableReplicas < st.UpdatedReplicas:
		return InProgress, summary
	}
	return Completed, summary
}

// ScaleProgress reports whether the deployment has settled at count
// replicas.
func ScaleProgress(d Deployment, count int) (State, string) {
	st := d.Status
	summary := fmt.Sprintf("%d/%d available, %d total", st.AvailableReplicas, count, st.Replicas)
	if d.Desired() != count {
		return Failed, fmt.Sprintf("replicas changed to %d by something else (%s)", d.Desired(), summary)
	}
	if st.Replicas == count && st.AvailableReplicas == count {
		return Completed, summary
	}
	return InProgress, summary
}

// Pod is the part of a pod bh uses for diagnostics.
type Pod struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Containers []struct {
			Name  string `json:"name"`
			Image string `json:"image"`
		} `json:"containers"`
	} `json:"spec"`
	Status struct {
		Phase             string            `json:"phase"`
		ContainerStatuses []ContainerStatus `json:"containerStatuses"`
	} `json:"status"`
}

// ContainerStatus is one container's state in a pod.
type ContainerStatus struct {
	Name         string `json:"name"`
	RestartCount int    `json:"restartCount"`
	State        struct {
		Waiting *struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"waiting"`
		Terminated *struct {
			ExitCode int    `json:"exitCode"`
			Reason   string `json:"reason"`
		} `json:"terminated"`
	} `json:"state"`
	LastState struct {
		Terminated *struct {
			ExitCode int    `json:"exitCode"`
			Reason   string `json:"reason"`
		} `json:"terminated"`
	} `json:"lastState"`
}

// FatalReasons are container waiting reasons that don't fix themselves; see
// [workload.FatalReasons]. With FailFast, a new pod in one of them fails the
// deploy at once.
var FatalReasons = workload.FatalReasons

// Problem is a container of a new pod that is stuck or crashing.
type Problem struct {
	Pod, Container, Reason, Message string
	Restarts                        int
	ExitCode                        *int // of the last crash
	Fatal                           bool // Reason is one of FatalReasons
}

// String formats the problem as deploy prints it: pod, container, reason,
// the last exit code if it crashed, and Kubernetes' message.
func (p Problem) String() string {
	s := fmt.Sprintf("pod %s, container %s: %s", p.Pod, p.Container, p.Reason)
	if p.ExitCode != nil {
		s += fmt.Sprintf(" (last exit code %d, %d restarts)", *p.ExitCode, p.Restarts)
	}
	if p.Message != "" {
		s += ": " + p.Message
	}
	return s
}

// PodProblems finds the waiting containers of pods running image in
// container (the new pods of a rollout).
func PodProblems(pods []Pod, container, image string) []Problem {
	var out []Problem
	for _, p := range pods {
		ours := false
		for _, c := range p.Spec.Containers {
			if c.Name == container && c.Image == image {
				ours = true
			}
		}
		if ours {
			out = append(out, podProblems(p)...)
		}
	}
	return out
}

// podProblems finds a pod's waiting containers, other than those still
// being created.
func podProblems(p Pod) []Problem {
	var out []Problem
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Waiting == nil || cs.State.Waiting.Reason == "" || cs.State.Waiting.Reason == "ContainerCreating" {
			continue
		}
		pr := Problem{Pod: p.Metadata.Name, Container: cs.Name, Reason: cs.State.Waiting.Reason,
			Message: cs.State.Waiting.Message, Restarts: cs.RestartCount,
			Fatal: slices.Contains(FatalReasons, cs.State.Waiting.Reason)}
		if t := cs.LastState.Terminated; t != nil {
			code := t.ExitCode
			pr.ExitCode = &code
		}
		out = append(out, pr)
	}
	return out
}

// pods lists the deployment's pods (by its selector).
func (c *Client) pods(ctx context.Context, d Deployment) ([]Pod, error) {
	keys := make([]string, 0, len(d.Spec.Selector.MatchLabels))
	for k := range d.Spec.Selector.MatchLabels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sel := make([]string, len(keys))
	for i, k := range keys {
		sel[i] = k + "=" + d.Spec.Selector.MatchLabels[k]
	}
	var list struct {
		Items []Pod `json:"items"`
	}
	err := c.kubectl(ctx, &list, "get", "pods", "-l", strings.Join(sel, ","))
	return list.Items, err
}

// Wait polls the deployment until check reports it completed or failed,
// or ctx ends. While waiting it logs problems of new pods (those running
// image in container) as they appear; with FailFast, a fatal one ends the
// wait. On failure it logs the problems again with the last lines of a
// crashed container's logs.
func (c *Client) Wait(ctx context.Context, name, container, image string, check func(Deployment) (State, string)) error {
	var (
		latest   Deployment // from the last check, for its pod selector
		problems []Problem
	)
	w := workload.Waiter{
		Name: name, Log: c.Log, Poll: cmp.Or(c.Poll, 5*time.Second),
		Check: func(ctx context.Context) (State, string, error) {
			d, err := c.GetDeployment(ctx, name)
			if err != nil {
				return Failed, "", err
			}
			latest = d
			state, summary := check(d)
			return state, summary, nil
		},
		Explain: func() { c.explain(problems) },
	}
	if image != "" {
		once := workload.Once{Log: c.Log}
		w.Watch = func(ctx context.Context) string {
			pods, err := c.pods(ctx, latest)
			if err != nil {
				return ""
			}
			problems = PodProblems(pods, container, image)
			return c.stuck(&once, problems, "a new pod")
		}
	}
	return w.Wait(ctx)
}

// stuck logs the problems it hasn't logged before. With FailFast, it
// returns that who, such as "a new pod", is in the first fatal one's state;
// otherwise "".
func (c *Client) stuck(once *workload.Once, problems []Problem, who string) string {
	for _, p := range problems {
		once.Print(p.Pod+"/"+p.Container+"/"+p.Reason, p)
		if c.FailFast && p.Fatal {
			return who + " is in " + p.Reason
		}
	}
	return ""
}

// explain logs the problems of a failed rollout, with the last log lines
// of the first container that crashed. Problems getting logs are only
// logged.
func (c *Client) explain(problems []Problem) {
	if len(problems) == 0 {
		return
	}
	fmt.Fprintln(c.Log, "New pods with problems:")
	for _, p := range problems {
		fmt.Fprintf(c.Log, "  %s\n", p)
	}
	for _, p := range problems {
		if p.ExitCode == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		out, err := c.Run(ctx, c.scoped("logs", p.Pod, "-c", p.Container, "--previous", "--tail", "20")...)
		cancel()
		if err != nil {
			fmt.Fprintf(c.Log, "(couldn't read logs of %s: %v)\n", p.Pod, err)
		} else if text := strings.TrimSpace(string(out)); text != "" {
			fmt.Fprintf(c.Log, "Last logs of %s before it exited:\n", p.Pod)
			for _, line := range strings.Split(text, "\n") {
				fmt.Fprintln(c.Log, "  "+line)
			}
		}
		return
	}
}

// scoped is a kubectl command line in the client's scope, without -o json.
func (c *Client) scoped(args ...string) []string {
	if c.Kubeconfig != "" {
		args = append(args, "--kubeconfig", c.Kubeconfig)
	}
	return append(args, kubectlScope(c.Namespace, c.Context)...)
}

// DeployResult describes a finished deploy.
type DeployResult struct {
	Container     string
	PreviousImage string
}

// Deploy sets the image of one container of a deployment and, with wait,
// waits for the rollout. The container is chosen by
// workload.PickContainer. With replicas set, the deployment is scaled
// first (a canary pre-environment kept at 0).
func (c *Client) Deploy(ctx context.Context, name, container, image string, replicas *int, wait bool) (DeployResult, error) {
	d, err := c.GetDeployment(ctx, name)
	if err != nil {
		return DeployResult{}, err
	}
	names := make([]string, len(d.Spec.Template.Spec.Containers))
	for i, ct := range d.Spec.Template.Spec.Containers {
		names[i] = ct.Name
	}
	i, err := workload.PickContainer(names, container, name)
	if err != nil {
		return DeployResult{}, fmt.Errorf("deployment %s: %w", name, err)
	}
	res := DeployResult{Container: names[i], PreviousImage: d.Spec.Template.Spec.Containers[i].Image}
	if replicas != nil && d.Desired() != *replicas {
		fmt.Fprintf(c.Log, "%s: replicas %d -> %d\n", name, d.Desired(), *replicas)
		if err := c.kubectl(ctx, nil, "scale", "deployment", name, "--replicas", strconv.Itoa(*replicas)); err != nil {
			return res, err
		}
	}
	fmt.Fprintf(c.Log, "%s: %s -> %s\n", name, res.PreviousImage, image)
	if err := c.kubectl(ctx, nil, "set", "image", "deployment/"+name, res.Container+"="+image); err != nil {
		return res, err
	}
	if !wait {
		return res, nil
	}
	// One read, through a Waiter because it may fail for a moment, and the
	// image has already changed.
	var gen int64
	err = workload.Waiter{
		Name: name, Log: c.Log, Poll: cmp.Or(c.Poll, 5*time.Second),
		Check: func(ctx context.Context) (State, string, error) {
			after, err := c.GetDeployment(ctx, name)
			gen = after.Metadata.Generation
			return Completed, "", err
		},
	}.Wait(ctx)
	if err != nil {
		return res, err
	}
	return res, c.Wait(ctx, name, res.Container, image, func(d Deployment) (State, string) {
		return Progress(d, gen, res.Container, image)
	})
}

// Scale sets the deployment's replica count and, with wait, waits until
// it has settled there.
func (c *Client) Scale(ctx context.Context, name string, count int, wait bool) error {
	d, err := c.GetDeployment(ctx, name)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Log, "%s: replicas %d -> %d\n", name, d.Desired(), count)
	if err := c.kubectl(ctx, nil, "scale", "deployment", name, "--replicas", strconv.Itoa(count)); err != nil {
		return err
	}
	if !wait {
		return nil
	}
	return c.Wait(ctx, name, "", "", func(d Deployment) (State, string) { return ScaleProgress(d, count) })
}

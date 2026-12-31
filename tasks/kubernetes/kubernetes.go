// Package kubernetes holds Kubernetes helpers: deploying an image to a
// deployment and waiting for it, scaling, fetching AKS and EKS
// credentials, rollout gating, running Jobs and manifest checks.
//
// Deploys go through [Client], which runs kubectl; as in tasks/ecs and
// tasks/aca, its Run field lets tests drive the flows with canned
// responses. The decisions are plain functions: [Progress] and
// [ScaleProgress] judge a deployment's status the way `kubectl rollout
// status` does, [JobProgress] judges a Job by its conditions,
// [PodProblems] finds new pods that are stuck, and
// [CredentialsCommand] builds the cloud CLI call for a cluster's
// credentials.
package kubernetes

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Command returns the `bh kubernetes` command group.
func Command() *cobra.Command {
	return cli.Group("kubernetes", "Kubernetes deploys, scaling, cluster credentials, rollout gating, Jobs and manifest checks", []string{"k8s"},
		deployCmd(),
		scaleCmd(),
		kubeconfigCmd(),
		rolloutWaitCmd(),
		jobRunCmd(),
		imageLintCmd(),
		validateCmd(),
	)
}

// rolloutWaitCmd is `bh kubernetes rollout-wait`: one `kubectl rollout
// status` per resource, all at once. Each one's output is captured with
// [execx.Combined] and printed as a block under a lock, so parallel rollouts
// don't mix.
func rolloutWaitCmd() *cobra.Command {
	var (
		namespace, kubeContext string
		timeout                time.Duration
	)
	cmd := &cobra.Command{
		Use:   "rollout-wait KIND/NAME...",
		Short: "Wait for several deployments/statefulsets/daemonsets to roll out, in parallel",
		Long: "Run `kubectl rollout status` for every resource at once and report each result.\n" +
			"Fails if any rollout does not complete within --timeout.",
		Example: "  bh k8s rollout-wait -n prod deploy/api deploy/worker sts/db\n" +
			"  bh k8s rollout-wait deploy/api --context staging --timeout 10m",
		Args: cli.Args(cobra.MinimumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, res := range args {
				if !strings.Contains(res, "/") {
					return cli.Usagef("resource %q must be KIND/NAME, e.g. deploy/%s", res, res)
				}
			}
			base := append([]string{"rollout", "status", "--timeout=" + timeout.String()},
				kubectlScope(namespace, kubeContext)...)

			var (
				mu     sync.Mutex
				wg     sync.WaitGroup
				failed []string
			)
			stderr := cmd.ErrOrStderr()
			for _, res := range args {
				wg.Add(1)
				go func(res string) {
					defer wg.Done()
					out, err := execx.Combined(cmd.Context(), "", "kubectl", append(slices.Clone(base), res)...)
					mu.Lock()
					defer mu.Unlock()
					status := "ok"
					if err != nil {
						status = "FAILED"
						failed = append(failed, res)
					}
					fmt.Fprintf(stderr, "==> %s: %s\n%s", res, status, indent(string(out)))
				}(res)
			}
			wg.Wait()

			if len(failed) > 0 {
				return cli.Failf("%d of %d rollouts did not complete: %s",
					len(failed), len(args), strings.Join(failed, ", "))
			}
			return nil
		},
		ValidArgsFunction: func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			workloads := kubectlNames(append([]string{"get", "deployments,statefulsets,daemonsets", "-o", "name"},
				kubectlScope(namespace, kubeContext)...)...)
			given := make([]string, len(args))
			for i, a := range args {
				given[i] = normalizeWorkload(a)
			}
			var out []string
			for _, w := range workloads {
				w = normalizeWorkload(w)
				if !slices.Contains(given, w) {
					out = append(out, w)
				}
			}
			return filterPrefix(out, toComplete), cobra.ShellCompDirectiveNoFileComp
		},
	}
	f := cmd.Flags()
	f.StringVarP(&namespace, "namespace", "n", "", "namespace (default: kubectl's current namespace)")
	f.StringVar(&kubeContext, "context", "", "kubeconfig context (default: current context)")
	f.DurationVar(&timeout, "timeout", 5*time.Minute, "per-resource timeout")
	_ = cmd.RegisterFlagCompletionFunc("namespace", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		names := kubectlNames(append([]string{"get", "namespaces", "-o", "name"}, kubectlScope("", kubeContext)...)...)
		for i, n := range names {
			names[i] = strings.TrimPrefix(n, "namespace/")
		}
		return filterPrefix(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("context", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return filterPrefix(kubectlNames("config", "get-contexts", "-o", "name"), toComplete), cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("timeout", cli.FixedCompletions("1m", "5m", "10m", "30m"))
	return cmd
}

// kubectlScope is the kubectl flags for a namespace and context, leaving out
// the empty ones.
func kubectlScope(namespace, kubeContext string) []string {
	var args []string
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	if kubeContext != "" {
		args = append(args, "--context", kubeContext)
	}
	return args
}

// normalizeWorkload turns kubectl's "deployment.apps/api" and the short
// form "deploy/api" into the same "deployment/api".
func normalizeWorkload(ref string) string {
	kind, name, ok := strings.Cut(ref, "/")
	if !ok {
		return ref
	}
	kind, _, _ = strings.Cut(kind, ".")
	switch strings.ToLower(kind) {
	case "deploy", "deployments":
		kind = "deployment"
	case "sts", "statefulsets":
		kind = "statefulset"
	case "ds", "daemonsets":
		kind = "daemonset"
	}
	return kind + "/" + name
}

// indent prefixes every line of s with four spaces, ending with a newline
// when s isn't empty.
func indent(s string) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	return "    " + strings.ReplaceAll(s, "\n", "\n    ") + "\n"
}

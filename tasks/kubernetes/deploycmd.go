package kubernetes

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Scope is where kubectl commands go: a namespace and a kubeconfig
// context, each empty for kubectl's default.
type Scope struct {
	Namespace, Context string
}

// AddScopeFlags adds --namespace (-n when short is true) and --context,
// backed by KUBE_NAMESPACE and KUBE_CONTEXT. bh release uses it without
// the short form, since -n is its --name.
func AddScopeFlags(cmd *cobra.Command, s *Scope, short bool) {
	n := ""
	if short {
		n = "n"
	}
	cmd.Flags().StringVarP(&s.Namespace, "namespace", n, "", "Kubernetes namespace (default: the kubeconfig context's)")
	cli.FlagEnv(cmd, "namespace", "KUBE_NAMESPACE")
	cmd.Flags().StringVar(&s.Context, "context", "", "kubeconfig context (default: the current one)")
	cli.FlagEnv(cmd, "context", "KUBE_CONTEXT")
	_ = cmd.RegisterFlagCompletionFunc("namespace", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		names := kubectlNames(append([]string{"get", "namespaces", "-o", "name"}, kubectlScope("", s.Context)...)...)
		for i, name := range names {
			names[i] = name[len("namespace/"):]
		}
		return filterPrefix(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("context", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return filterPrefix(kubectlNames("config", "get-contexts", "-o", "name"), toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}

// deployTarget is a deployment, where it is, and how long to wait for it: the
// flags deploy and scale share.
type deployTarget struct {
	scope      Scope
	deployment string
	timeout    time.Duration
}

// register adds the flags, each with its pipeline variable and completion.
func (t *deployTarget) register(cmd *cobra.Command) {
	AddScopeFlags(cmd, &t.scope, true)
	cmd.Flags().StringVarP(&t.deployment, "deployment", "d", "", "deployment name")
	cli.FlagEnv(cmd, "deployment", "CONTAINER_SERVICE")
	_ = cmd.MarkFlagRequired("deployment")
	_ = cmd.RegisterFlagCompletionFunc("deployment", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		names := kubectlNames(append([]string{"get", "deployments", "-o", "name"}, kubectlScope(t.scope.Namespace, t.scope.Context)...)...)
		for i, name := range names {
			names[i] = normalizeWorkload(name)[len("deployment/"):]
		}
		return filterPrefix(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
	cmd.Flags().DurationVar(&t.timeout, "timeout", 10*time.Minute, "how long to wait for the rollout, e.g. 10m")
	_ = cmd.RegisterFlagCompletionFunc("timeout", cli.FixedCompletions("5m", "10m", "15m", "30m"))
}

// deployCmd is `bh kubernetes deploy`: [Client.Deploy] within --timeout. It
// prints container=image once the rollout is done.
func deployCmd() *cobra.Command {
	var (
		t                deployTarget
		image, container string
		wait, failFast   bool
	)
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Set a deployment's image and wait until the rollout is complete",
		Long: "Set the image of one container of a deployment (kubectl set image) and wait until every\n" +
			"replica is updated and available, with no old ones left, as 'kubectl rollout status'\n" +
			"judges it. Fails if the deployment passes its progress deadline, or if its image is\n" +
			"changed by something else (a rollback).\n\n" +
			"While waiting, problems of the new pods are printed as they appear. With --fail-fast\n" +
			"(the default) a new pod that can't pull its image, has a bad container config, or is\n" +
			"crash-looping fails the deploy at once instead of at --timeout. On failure, the last\n" +
			"log lines of a crashed container are printed.\n\n" +
			"With one container in the pod template, --container isn't needed. With several, it\n" +
			"defaults to the container named like the deployment.",
		Example: "  bh k8s deploy -n prod -d api -i ghcr.io/acme/api:main__1a2b3c4d-42\n" +
			"  bh k8s deploy -n prod -d worker --container app -i ghcr.io/acme/worker:v2 --timeout 15m",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
			defer cancel()
			c := NewClient("", t.scope.Context, t.scope.Namespace, cmd.ErrOrStderr())
			c.FailFast = failFast
			res, err := c.Deploy(ctx, t.deployment, container, image, nil, wait)
			if err != nil {
				return cli.Failf("%v", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), res.Container+"="+image)
			return nil
		},
	}
	t.register(cmd)
	cmd.Flags().StringVarP(&image, "image", "i", "", "image to deploy, with its tag or digest")
	_ = cmd.MarkFlagRequired("image")
	_ = cmd.RegisterFlagCompletionFunc("image", cobra.NoFileCompletions)
	AddContainerFlag(cmd, &container)
	cmd.Flags().BoolVar(&wait, "wait", true, "wait for the rollout; --wait=false returns once the image is set")
	cmd.Flags().BoolVar(&failFast, "fail-fast", true, "fail as soon as a new pod can't pull its image or keeps crashing")
	return cmd
}

// AddContainerFlag adds --container, backed by CONTAINER_NAME.
func AddContainerFlag(cmd *cobra.Command, container *string) {
	cmd.Flags().StringVar(container, "container", "", "container to update, for pod templates with several")
	cli.FlagEnv(cmd, "container", "CONTAINER_NAME")
	_ = cmd.RegisterFlagCompletionFunc("container", cobra.NoFileCompletions)
}

// scaleCmd is `bh kubernetes scale`: [Client.Scale] within --timeout.
func scaleCmd() *cobra.Command {
	var (
		t        deployTarget
		replicas int
		wait     bool
	)
	cmd := &cobra.Command{
		Use:   "scale",
		Short: "Set a deployment's replica count and wait for it",
		Long: "Set the deployment's replicas and wait until exactly that many are available. Scaling\n" +
			"to 0 stops a pre-environment's pods so it uses no resources while idle.",
		Example:           "  bh k8s scale -n staging -d api-prestaging --replicas 0",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if replicas < 0 {
				return cli.Usagef("--replicas must be 0 or more")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
			defer cancel()
			c := NewClient("", t.scope.Context, t.scope.Namespace, cmd.ErrOrStderr())
			if err := c.Scale(ctx, t.deployment, replicas, wait); err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	t.register(cmd)
	cmd.Flags().IntVar(&replicas, "replicas", 0, "desired number of replicas")
	_ = cmd.MarkFlagRequired("replicas")
	_ = cmd.RegisterFlagCompletionFunc("replicas", cli.FixedCompletions("0", "1", "2"))
	cmd.Flags().BoolVar(&wait, "wait", true, "wait until the replicas are available (or gone)")
	return cmd
}

// kubeconfigCmd is `bh kubernetes kubeconfig`. It calls [CredentialsCommand]
// once with a dummy path first, so missing settings are a usage error before
// a directory is made. The file is the command's result, so it isn't cleaned
// up.
func kubeconfigCmd() *cobra.Command {
	var (
		cl  Cluster
		dir string
	)
	cmd := &cobra.Command{
		Use:   "kubeconfig",
		Short: "Write a managed cluster's credentials (AKS or EKS) to a new kubeconfig file",
		Long: "Fetch credentials for an AKS or EKS cluster into a new kubeconfig file and print its path,\n" +
			"leaving your own kubeconfig untouched. Point kubectl at it with KUBECONFIG or --kubeconfig.\n\n" +
			"  azure  az aks get-credentials --resource-group <group> --name <cluster> --file <file>\n" +
			"         then kubelogin convert-kubeconfig -l azurecli, for clusters with Entra ID sign-in\n" +
			"  aws    aws eks update-kubeconfig --name <cluster> --kubeconfig <file>\n\n" +
			"The provider's CLI must already be signed in.",
		Example: "  export KUBECONFIG=$(bh k8s kubeconfig -p azure -g myapp-rg --cluster myapp-aks)\n" +
			"  export KUBECONFIG=$(bh k8s kubeconfig -p aws --cluster myapp-eks --region eu-west-1)",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := CredentialsCommand(cl, "x"); err != nil {
				return cli.Usagef("%v", err)
			}
			if dir == "" {
				var err error
				if dir, err = os.MkdirTemp("", "bh-kubeconfig-"); err != nil {
					return err
				}
			}
			file, err := FetchCredentials(cmd.Context(), cl, dir, cmd.ErrOrStderr())
			if err != nil {
				return cli.Failf("%v", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), file)
			return nil
		},
	}
	cmd.Flags().StringVarP(&cl.Provider, "provider", "p", "", "aws (EKS) or azure (AKS)")
	cli.FlagEnv(cmd, "provider", "HOST_PROVIDER")
	_ = cmd.MarkFlagRequired("provider")
	_ = cmd.RegisterFlagCompletionFunc("provider", cli.FixedCompletions("aws", "azure"))
	cmd.Flags().StringVar(&cl.Name, "cluster", "", "cluster name")
	cli.FlagEnv(cmd, "cluster", "CONTAINER_CLUSTER")
	_ = cmd.MarkFlagRequired("cluster")
	cmd.Flags().StringVarP(&cl.Group, "group", "g", "", "resource group, for AKS")
	cli.FlagEnv(cmd, "group", "CONTAINER_GROUP")
	cmd.Flags().StringVar(&cl.Region, "region", "", "region, for EKS (default: the aws CLI's configuration)")
	cmd.Flags().StringVar(&dir, "dir", "", "directory for the kubeconfig file (default: a new temporary directory)")
	_ = cmd.MarkFlagDirname("dir")
	for _, f := range []string{"cluster", "group", "region"} {
		_ = cmd.RegisterFlagCompletionFunc(f, cobra.NoFileCompletions)
	}
	return cmd
}

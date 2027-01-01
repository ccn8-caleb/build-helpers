// Package release holds bh release: shipping a container image from a
// pipeline in three steps (push, deploy, cleanup), configured once through
// pipeline variables. It's a thin layer over the building-block groups:
// [docker.NewPushCmd] and [docker.ImageFlags] for the image, [ecs.Client]
// for Amazon ECS, [aca.Client] for Azure Container Apps, and
// [kubernetes.Client] with [kubernetes.FetchCredentials] for Kubernetes
// (AKS, EKS, or any cluster in a kubeconfig context).
//
// [ResolveTarget] decides where an image is deployed from the settings a
// pipeline already has, so most pipelines never set DEPLOY_TARGET. Each
// target has a file of its own, and the commands treat them all alike.
package release

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/aca"
	"github.com/ccn8-caleb/build-helpers/tasks/docker"
	"github.com/ccn8-caleb/build-helpers/tasks/ecs"
	"github.com/ccn8-caleb/build-helpers/tasks/kubernetes"
)

// Command returns the `bh release` command group.
func Command() *cobra.Command {
	return cli.Group("release", "Push, deploy and clean up a container release from pipeline variables", nil,
		pushCmd(),
		deployCmd(),
		cleanupCmd(),
	)
}

// Targets lists the values DEPLOY_TARGET accepts.
var Targets = targetNames()

// ResolveTarget decides where to deploy. An explicit target wins. A
// kubeconfig context means Kubernetes. Otherwise AWS means ECS (EKS needs
// DEPLOY_TARGET=k8s or a context, since both have a cluster and a
// service), and Azure means AKS when a cluster is set and Container Apps
// when not.
func ResolveTarget(target, provider, cluster, kubeContext string) (string, error) {
	if target != "" {
		if !slices.Contains(Targets, target) {
			return "", fmt.Errorf("unknown deploy target %q (want one of %s)", target, strings.Join(Targets, ", "))
		}
		return target, nil
	}
	if kubeContext != "" {
		return TargetK8s, nil
	}
	switch provider {
	case docker.ProviderAWS:
		return TargetECS, nil
	case docker.ProviderAzure:
		if cluster != "" {
			return TargetK8s, nil
		}
		return TargetACA, nil
	}
	return "", fmt.Errorf("can't tell where to deploy from a %s registry: set --target (DEPLOY_TARGET) to %s",
		provider, strings.Join(Targets, ", "))
}

// Deployment modes.
const (
	ModeStable = "stable" // deploy to the service as it is
	ModeCanary = "canary" // a pre-environment: scale up first, back to 0 on failure
)

// targetFlags are the settings shared by deploy and cleanup.
type targetFlags struct {
	ecs       ecs.Target // cluster, service (the app, on Container Apps), region, timeout
	group     string     // Azure resource group
	kube      kubernetes.Scope
	container string
	target    string
}

// register adds the flags of every target. They come from the target groups'
// own functions, so a flag means the same there and here; the help of the
// ones several targets share is rewritten to cover them all.
func (f *targetFlags) register(cmd *cobra.Command) {
	ecs.AddTargetFlags(cmd, &f.ecs)
	cmd.Flags().Lookup("service").Usage = "ECS service, container app or Kubernetes deployment name (env CONTAINER_SERVICE)"
	cmd.Flags().Lookup("cluster").Usage = "ECS, AKS or EKS cluster; with an Azure registry, setting it means AKS (env CONTAINER_CLUSTER)"
	cmd.Flags().Lookup("region").Usage = "AWS region, for ECS and EKS (default: the aws CLI's configuration; for EKS, the private ECR registry's)"
	aca.AddGroupFlag(cmd, &f.group)
	kubernetes.AddScopeFlags(cmd, &f.kube, false)
	ecs.AddContainerFlag(cmd, &f.container)
	cmd.Flags().StringVar(&f.target, "target", "", "where to deploy: ecs, aca or k8s (default: worked out from the registry and cluster)")
	cli.FlagEnv(cmd, "target", "DEPLOY_TARGET")
	_ = cmd.RegisterFlagCompletionFunc("target", cli.FixedCompletions(Targets...))
}

// resolve picks the target and checks it has what it needs.
func (f *targetFlags) resolve(provider string) (target, error) {
	name, err := ResolveTarget(f.target, provider, f.ecs.Cluster, f.kube.Context)
	if err != nil {
		return target{}, cli.Usagef("%v", err)
	}
	t := targets[slices.Index(Targets, name)]
	return t, t.check(f, provider)
}

// pushCmd is `bh release push`: `bh docker push` with login on by default and
// its own help.
func pushCmd() *cobra.Command {
	cmd := docker.NewPushCmd(true)
	cmd.Short = "Log in and push the built image (bh docker push with --login on)"
	cmd.Long = "The first release step: log in to the registry and push the image built earlier in the\n" +
		"job, under the generated tag and any fixed tags. It's 'bh docker push' with --login on by\n" +
		"default; see that command for how names and tags are worked out.\n\n" +
		"Pipeline variables: DOCKER_REGISTRY_URI, SOURCE_IMAGE, DEST_IMAGE, TAG, HOST_PROVIDER.\n" +
		"Cloud credentials come from the provider CLI's own configuration."
	cmd.Example = "  bh release push\n" +
		"  bh release push -s myapp-api -t auto -t stable"
	return cmd
}

// deployCmd is `bh release deploy`: work out the image, then the target, then
// ship the image to that target's service, all within --timeout.
func deployCmd() *cobra.Command {
	var (
		img         docker.ImageFlags
		tf          targetFlags
		mode        string
		canaryCount int
		wait        bool
	)
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Deploy the pushed image to its service and wait until it's running",
		Long: "The second release step: deploy <registry>/<name>:<tag> to the service. The image\n" +
			"reference is built the same way 'bh release push' built it, so with TAG=auto a deploy job\n" +
			"computes the same generated tag the build job pushed, without passing it along. With\n" +
			"several tags, the first is deployed.\n\n" +
			"The target comes from --target (DEPLOY_TARGET) or, when unset: Kubernetes if --context\n" +
			"(KUBE_CONTEXT) is set, else from the registry. AWS deploys to ECS; Azure to AKS when\n" +
			"--cluster is set, Container Apps when not. For AKS and EKS without a context, bh fetches\n" +
			"the cluster's credentials into a temporary kubeconfig.\n\n" +
			"With --mode canary (DEPLOYMENT_MODE=canary), the service is treated as a pre-environment\n" +
			"that sits at 0 tasks: it's scaled to --canary-count first, and back to 0 if the deploy\n" +
			"fails. 'bh release cleanup' scales it to 0 when you're done with it. On Container Apps\n" +
			"this is the minimum replica count, set in the same update as the image.\n\n" +
			"Prints the deployed image reference.",
		Example: "  bh release deploy\n" +
			"  bh release deploy -c myapp-staging -s myapp-api -n myapp-api --mode canary\n" +
			"  bh release deploy -t stable --timeout 20m",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if mode != ModeStable && mode != ModeCanary {
				return cli.Usagef("unknown --mode %q (want stable or canary)", mode)
			}
			ctx := cmd.Context()
			image, err := img.Resolve(ctx)
			if err != nil {
				return err
			}
			target, err := tf.resolve(image.Registry.Provider)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, tf.ecs.Timeout)
			defer cancel()
			svc, err := target.open(ctx, &tf, image.Registry.Provider, image.Registry.Region, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			defer svc.close()
			var canary *int
			if mode == ModeCanary {
				canary = &canaryCount
			}
			if err := svc.ship(ctx, image.Ref(), canary, wait); err != nil {
				return cli.Failf("%v", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), image.Ref())
			return nil
		},
	}
	img.Register(cmd, false)
	tf.register(cmd)
	cmd.Flags().StringVar(&mode, "mode", ModeStable, "stable, or canary for a pre-environment kept at 0 tasks when idle")
	cli.FlagEnv(cmd, "mode", "DEPLOYMENT_MODE")
	_ = cmd.RegisterFlagCompletionFunc("mode", cli.FixedCompletions(ModeStable, ModeCanary))
	cmd.Flags().IntVar(&canaryCount, "canary-count", 1, "tasks to run in canary mode")
	cmd.Flags().BoolVar(&wait, "wait", true, "wait for the rollout to finish; --wait=false returns once the service is updated")
	return cmd
}

// cleanupCmd is `bh release cleanup`: work out the target as deploy does,
// from the registry's provider when --provider isn't set, and scale its
// service to 0. For EKS, the registry also gives the default region.
func cleanupCmd() *cobra.Command {
	var (
		tf       targetFlags
		provider string
	)
	cmd := &cobra.Command{
		Use:   "cleanup",
		Short: "Scale a pre-environment back to 0 tasks",
		Long: "The last release step for pre-environments (pre-staging, pre-production): scale the\n" +
			"service to 0 so it costs nothing until the next canary deploy. On ECS and Kubernetes,\n" +
			"waits until its tasks or pods have stopped.\n\n" +
			"On Container Apps, sets the minimum replicas to 0: the app scales to zero when idle and\n" +
			"isn't billed for usage, but requests can still start it, since Container Apps can't fully\n" +
			"stop an app. It fails if the app has other revisions that keep running\n" +
			"(multiple-revision mode), and shows how to stop them.\n\n" +
			"The target is chosen as for deploy. No registry is needed, so set --target\n" +
			"(DEPLOY_TARGET) or --provider (HOST_PROVIDER) when DOCKER_REGISTRY_URI isn't set. Without a\n" +
			"private ECR registry, an EKS cluster's region comes from --region or the aws CLI's\n" +
			"configuration.",
		Example: "  bh release cleanup\n" +
			"  bh release cleanup -c myapp-staging -s myapp-api-prestaging",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The registry is optional here, so one that can't be read is
			// the same as none.
			registryRegion := ""
			if uri, ok := cli.LookupEnv("DOCKER_REGISTRY_URI"); ok && uri != "" {
				if reg, err := docker.ParseRegistry(uri, ""); err == nil {
					registryRegion = reg.Region
					if provider == "" {
						provider = reg.Provider
					}
				}
			}
			target, err := tf.resolve(provider)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), tf.ecs.Timeout)
			defer cancel()
			svc, err := target.open(ctx, &tf, provider, registryRegion, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			defer svc.close()
			if err := svc.toZero(ctx, true); err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	tf.register(cmd)
	cmd.Flags().StringVarP(&provider, "provider", "p", "", "cloud provider: aws or azure (default: from DOCKER_REGISTRY_URI)")
	cli.FlagEnv(cmd, "provider", "HOST_PROVIDER")
	_ = cmd.RegisterFlagCompletionFunc("provider", cli.FixedCompletions(docker.ProviderAWS, docker.ProviderAzure))
	return cmd
}

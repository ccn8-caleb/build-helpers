// Package release holds bh release: shipping a container image from a
// pipeline in three steps (push, deploy, cleanup), configured once through
// pipeline variables. It's a thin layer over the building-block groups:
// [docker.NewPushCmd] and [docker.ImageFlags] for the image, [ecs.Client]
// for Amazon ECS, [aca.Client] for Azure Container Apps.
//
// [ResolveTarget] decides where an image is deployed from the settings a
// pipeline already has, so most pipelines never set DEPLOY_TARGET.
package release

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/aca"
	"github.com/ccn8-caleb/build-helpers/tasks/docker"
	"github.com/ccn8-caleb/build-helpers/tasks/ecs"
)

// Command returns the `bh release` command group.
func Command() *cobra.Command {
	return cli.Group("release", "Push, deploy and clean up a container release from pipeline variables", nil,
		pushCmd(),
		deployCmd(),
		cleanupCmd(),
	)
}

// Deploy targets.
const (
	TargetECS = "ecs" // Amazon ECS service
	TargetACA = "aca" // Azure Container App
	TargetK8s = "k8s" // Kubernetes deployment (AKS, EKS)
)

// Targets lists the values DEPLOY_TARGET accepts.
var Targets = []string{TargetECS, TargetACA, TargetK8s}

// supported are the targets this release can deploy to.
var supported = []string{TargetECS, TargetACA}

// ResolveTarget decides where to deploy. An explicit target wins.
// Otherwise AWS means ECS (EKS needs DEPLOY_TARGET=k8s, since both have a
// cluster and a service), and Azure means AKS when a cluster is set and
// Container Apps when not.
func ResolveTarget(target, provider, cluster string) (string, error) {
	if target != "" {
		if !slices.Contains(Targets, target) {
			return "", fmt.Errorf("unknown deploy target %q (want one of %s)", target, strings.Join(Targets, ", "))
		}
		return target, nil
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
	container string
	target    string
}

func (f *targetFlags) register(cmd *cobra.Command) {
	ecs.AddTargetFlags(cmd, &f.ecs)
	cmd.Flags().Lookup("service").Usage = "ECS service, or container app name (env CONTAINER_SERVICE)"
	cmd.Flags().Lookup("cluster").Usage = "ECS cluster; with an Azure registry, setting it means AKS (env CONTAINER_CLUSTER)"
	cmd.Flags().Lookup("region").Usage = "AWS region, for ECS (default: the aws CLI's configuration)"
	aca.AddGroupFlag(cmd, &f.group)
	ecs.AddContainerFlag(cmd, &f.container)
	cmd.Flags().StringVar(&f.target, "target", "", "where to deploy: ecs, aca or k8s (default: worked out from the registry and cluster)")
	cli.FlagEnv(cmd, "target", "DEPLOY_TARGET")
	_ = cmd.RegisterFlagCompletionFunc("target", cli.FixedCompletions(Targets...))
}

// resolve picks the target and checks it has what it needs.
func (f *targetFlags) resolve(provider string) (string, error) {
	target, err := ResolveTarget(f.target, provider, f.ecs.Cluster)
	if err != nil {
		return "", cli.Usagef("%v", err)
	}
	if !slices.Contains(supported, target) {
		return "", cli.Usagef("deploy target %s isn't supported yet (this release supports %s)", target, strings.Join(supported, ", "))
	}
	switch target {
	case TargetECS:
		if f.ecs.Cluster == "" || f.ecs.Service == "" {
			return "", cli.Usagef("an ECS deploy needs --cluster (CONTAINER_CLUSTER) and --service (CONTAINER_SERVICE)")
		}
	case TargetACA:
		if f.group == "" || f.ecs.Service == "" {
			return "", cli.Usagef("a Container Apps deploy needs --group (CONTAINER_GROUP) and --service (CONTAINER_SERVICE), the app name")
		}
	}
	return target, nil
}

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
			"The target comes from --target (DEPLOY_TARGET) or, when unset, from the registry: AWS\n" +
			"deploys to ECS, Azure to Container Apps (or to AKS when a cluster is set, which is\n" +
			"planned, as are other Kubernetes targets).\n\n" +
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
			if target == TargetACA {
				return deployACA(ctx, cmd.OutOrStdout(), aca.NewClient(cmd.ErrOrStderr()), tf, image.Ref(), mode, canaryCount, wait)
			}
			return deployECS(ctx, cmd.OutOrStdout(), ecs.NewClient(tf.ecs.Region, cmd.ErrOrStderr()), tf, image.Ref(), mode, canaryCount, wait)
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

// deployECS deploys ref to the ECS service, handling canary mode.
func deployECS(ctx context.Context, out io.Writer, c *ecs.Client, tf targetFlags, ref, mode string, canaryCount int, wait bool) error {
	cluster, service := tf.ecs.Cluster, tf.ecs.Service
	if mode == ModeCanary {
		svc, err := c.DescribeService(ctx, cluster, service)
		if err != nil {
			return cli.Failf("%v", err)
		}
		if svc.DesiredCount != canaryCount {
			fmt.Fprintf(c.Log, "%s: canary: scaling %d -> %d\n", service, svc.DesiredCount, canaryCount)
			if err := c.UpdateService(ctx, cluster, service, "", &canaryCount); err != nil {
				return cli.Failf("%v", err)
			}
		}
	}
	_, err := c.Deploy(ctx, cluster, service, tf.container, ref, wait)
	if err != nil {
		if mode == ModeCanary {
			// The deploy's context may have run out; give the scale-down its own.
			down, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			zero := 0
			fmt.Fprintf(c.Log, "%s: canary failed, scaling back to 0\n", service)
			if serr := c.UpdateService(down, cluster, service, "", &zero); serr != nil {
				fmt.Fprintf(c.Log, "%s: scaling back to 0 failed too: %v\n", service, serr)
			}
		}
		return cli.Failf("%v", err)
	}
	fmt.Fprintln(out, ref)
	return nil
}

// deployACA deploys ref to the container app, handling canary mode: the
// minimum replica count is set in the same update as the image, so the new
// revision starts with replicas to check, and goes back to 0 on failure.
func deployACA(ctx context.Context, out io.Writer, c *aca.Client, tf targetFlags, ref, mode string, canaryCount int, wait bool) error {
	group, app := tf.group, tf.ecs.Service
	var minReplicas *int
	if mode == ModeCanary {
		minReplicas = &canaryCount
		fmt.Fprintf(c.Log, "%s: canary: min replicas %d\n", app, canaryCount)
	}
	if _, err := c.Deploy(ctx, group, app, tf.container, ref, minReplicas, wait); err != nil {
		if mode == ModeCanary {
			down, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			fmt.Fprintf(c.Log, "%s: canary failed, setting min replicas back to 0\n", app)
			if serr := c.SetMinReplicas(down, group, app, 0, false); serr != nil {
				fmt.Fprintf(c.Log, "%s: setting min replicas to 0 failed too: %v\n", app, serr)
			}
		}
		return cli.Failf("%v", err)
	}
	fmt.Fprintln(out, ref)
	return nil
}

func cleanupCmd() *cobra.Command {
	var (
		tf       targetFlags
		provider string
	)
	cmd := &cobra.Command{
		Use:   "cleanup",
		Short: "Scale a pre-environment back to 0 tasks",
		Long: "The last release step for pre-environments (pre-staging, pre-production): scale the\n" +
			"service to 0 so it costs nothing until the next canary deploy. On ECS, waits until its\n" +
			"tasks have stopped. On Container Apps, sets the minimum replicas to 0: the app scales to\n" +
			"zero when idle and isn't billed for usage, but requests can still start it, since\n" +
			"Container Apps can't fully stop an app.\n\n" +
			"The target is chosen as for deploy. No registry is needed, so set --target\n" +
			"(DEPLOY_TARGET) or --provider (HOST_PROVIDER) when DOCKER_REGISTRY_URI isn't set.",
		Example: "  bh release cleanup\n" +
			"  bh release cleanup -c myapp-staging -s myapp-api-prestaging",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if provider == "" {
				if uri, ok := cli.LookupEnv("DOCKER_REGISTRY_URI"); ok && uri != "" {
					if reg, err := docker.ParseRegistry(uri, ""); err == nil {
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
			if target == TargetACA {
				if err := aca.NewClient(cmd.ErrOrStderr()).SetMinReplicas(ctx, tf.group, tf.ecs.Service, 0, true); err != nil {
					return cli.Failf("%v", err)
				}
				return nil
			}
			c := ecs.NewClient(tf.ecs.Region, cmd.ErrOrStderr())
			if err := c.Scale(ctx, tf.ecs.Cluster, tf.ecs.Service, 0, true); err != nil {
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

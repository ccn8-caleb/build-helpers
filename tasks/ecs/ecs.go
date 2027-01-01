// Package ecs holds Amazon ECS helpers: deploying a new image to a
// service, scaling it, and waiting for rollouts, with the reasons when one
// fails.
//
// All AWS access goes through [Client], which runs the aws CLI. Its Run
// field is the seam tests use: the deploy, wait and scale flows are tested
// end to end with canned responses. The decisions are plain functions:
// [SetImage] and [RegisterInput] prepare the new task definition revision,
// and [Progress] and [ScaleProgress] judge a rollout from a service
// description.
package ecs

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Command returns the `bh ecs` command group.
func Command() *cobra.Command {
	return cli.Group("ecs", "Amazon ECS deploys, scaling and rollout waits", nil,
		deployCmd(),
		scaleCmd(),
		waitCmd(),
	)
}

// Target is an ECS service and how to reach it. Commands fill it from
// flags (or their environment variables) with AddTargetFlags.
type Target struct {
	Cluster, Service, Region string
	Timeout                  time.Duration
}

// AddTargetFlags adds --cluster, --service, --region and --timeout to cmd,
// backed by CONTAINER_CLUSTER and CONTAINER_SERVICE. bh release uses it too.
func AddTargetFlags(cmd *cobra.Command, t *Target) {
	cmd.Flags().StringVarP(&t.Cluster, "cluster", "c", "", "ECS cluster name or ARN")
	cli.FlagEnv(cmd, "cluster", "CONTAINER_CLUSTER")
	cmd.Flags().StringVarP(&t.Service, "service", "s", "", "ECS service name or ARN")
	cli.FlagEnv(cmd, "service", "CONTAINER_SERVICE")
	cmd.Flags().StringVar(&t.Region, "region", "", "AWS region (default: the aws CLI's configuration, e.g. AWS_REGION)")
	cmd.Flags().DurationVar(&t.Timeout, "timeout", 15*time.Minute, "how long to wait for the rollout, e.g. 10m")
	_ = cmd.RegisterFlagCompletionFunc("cluster", completeClusters)
	_ = cmd.RegisterFlagCompletionFunc("service", completeServices)
	_ = cmd.RegisterFlagCompletionFunc("region", cobra.NoFileCompletions)
	_ = cmd.RegisterFlagCompletionFunc("timeout", cli.FixedCompletions("5m", "10m", "15m", "30m"))
}

// RequireTarget marks --cluster and --service required. bh release checks
// them itself, since only some deploy targets need a cluster.
func RequireTarget(cmd *cobra.Command) {
	_ = cmd.MarkFlagRequired("cluster")
	_ = cmd.MarkFlagRequired("service")
}

// deployCmd is `bh ecs deploy`: [Client.Deploy] within --timeout. It prints
// the new task definition's ARN even when the wait fails, since the revision
// is registered by then.
func deployCmd() *cobra.Command {
	var (
		t                Target
		image, container string
		wait             bool
	)
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Roll an ECS service out with a new image and wait until it's running",
		Long: "Copy the service's current task definition with one container's image replaced, register\n" +
			"it as a new revision, and update the service to it. Then wait until ECS reports the\n" +
			"rollout complete, logging service events as they happen.\n\n" +
			"The rollout fails if ECS marks it failed (the deployment circuit breaker), if another\n" +
			"deployment replaces it (a rollback), or if --timeout passes. On failure, the reasons the\n" +
			"new tasks stopped are printed: usually the actual error.\n\n" +
			"With one container in the task definition, --container isn't needed. With several, it\n" +
			"defaults to the container named like the service. Prints the new task definition ARN.",
		Example: "  bh ecs deploy -c prod -s api -i 123456789012.dkr.ecr.us-east-1.amazonaws.com/api:main__1a2b3c4d-42\n" +
			"  bh ecs deploy -c prod -s worker --container app -i ghcr.io/acme/worker:v2 --timeout 20m\n" +
			"  # with CONTAINER_CLUSTER and CONTAINER_SERVICE set as CI variables:\n" +
			"  bh ecs deploy -i \"$IMAGE\"",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), t.Timeout)
			defer cancel()
			c := NewClient(t.Region, cmd.ErrOrStderr())
			res, err := c.Deploy(ctx, t.Cluster, t.Service, container, image, wait)
			if res.TaskDefinition != "" {
				fmt.Fprintln(cmd.OutOrStdout(), res.TaskDefinition)
			}
			if err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	AddTargetFlags(cmd, &t)
	RequireTarget(cmd)
	cmd.Flags().StringVarP(&image, "image", "i", "", "image to deploy, with its tag or digest")
	_ = cmd.MarkFlagRequired("image")
	_ = cmd.RegisterFlagCompletionFunc("image", cobra.NoFileCompletions)
	AddContainerFlag(cmd, &container)
	cmd.Flags().BoolVar(&wait, "wait", true, "wait for the rollout to finish; --wait=false returns once the service is updated")
	return cmd
}

// AddContainerFlag adds --container, backed by CONTAINER_NAME.
func AddContainerFlag(cmd *cobra.Command, container *string) {
	cmd.Flags().StringVar(container, "container", "", "container to update, for task definitions with several")
	cli.FlagEnv(cmd, "container", "CONTAINER_NAME")
	_ = cmd.RegisterFlagCompletionFunc("container", cobra.NoFileCompletions)
}

// scaleCmd is `bh ecs scale`: [Client.Scale] within --timeout.
func scaleCmd() *cobra.Command {
	var (
		t     Target
		count int
		wait  bool
	)
	cmd := &cobra.Command{
		Use:   "scale",
		Short: "Set an ECS service's desired task count and wait for it",
		Long: "Set the service's desired count and wait until that many tasks are running.\n" +
			"Scaling to 0 stops a pre-production environment's tasks so it costs nothing while idle.",
		Example: "  bh ecs scale -c staging -s api-prestaging --count 0\n" +
			"  bh ecs scale -c staging -s api-prestaging --count 1 --wait=false",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if count < 0 {
				return cli.Usagef("--count must be 0 or more")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), t.Timeout)
			defer cancel()
			if err := NewClient(t.Region, cmd.ErrOrStderr()).Scale(ctx, t.Cluster, t.Service, count, wait); err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	AddTargetFlags(cmd, &t)
	RequireTarget(cmd)
	cmd.Flags().IntVar(&count, "count", 0, "desired number of tasks")
	_ = cmd.MarkFlagRequired("count")
	_ = cmd.RegisterFlagCompletionFunc("count", cli.FixedCompletions("0", "1", "2"))
	cmd.Flags().BoolVar(&wait, "wait", true, "wait until the tasks are running (or stopped)")
	return cmd
}

// waitCmd is `bh ecs wait`: it finds the primary deployment's task definition
// first, then follows that one, so a newer deployment taking over counts as a
// failure rather than being followed instead.
func waitCmd() *cobra.Command {
	var t Target
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Wait for an ECS service's current rollout to finish",
		Long: "Wait until the service's primary deployment completes, failing if it fails, is rolled\n" +
			"back, or --timeout passes. For deploys started by something else, such as Terraform.",
		Example:           "  bh ecs wait -c prod -s api --timeout 10m",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), t.Timeout)
			defer cancel()
			c := NewClient(t.Region, cmd.ErrOrStderr())
			svc, err := c.DescribeService(ctx, t.Cluster, t.Service)
			if err != nil {
				return cli.Failf("%v", err)
			}
			primary := ""
			for _, d := range svc.Deployments {
				if d.Status == "PRIMARY" {
					primary = d.TaskDefinition
				}
			}
			check := func(s Service) (State, string) { return Progress(s, primary) }
			if err := c.Wait(ctx, t.Cluster, t.Service, primary, check, nil); err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	AddTargetFlags(cmd, &t)
	RequireTarget(cmd)
	return cmd
}

// awsNames runs a quick aws query for shell completion and returns the
// last path segment of each ARN it prints. Any failure (no CLI, no
// credentials, slow network) yields no suggestions.
func awsNames(args ...string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "aws", append(args, "--output", "json")...).Output()
	if err != nil {
		return nil
	}
	var resp map[string][]string
	if json.Unmarshal(out, &resp) != nil {
		return nil
	}
	var names []string
	for _, arns := range resp {
		for _, arn := range arns {
			names = append(names, arn[strings.LastIndex(arn, "/")+1:])
		}
	}
	return names
}

// completeClusters completes --cluster with the account's clusters, in the
// aws CLI's own region (not --region).
func completeClusters(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return awsNames("ecs", "list-clusters"), cobra.ShellCompDirectiveNoFileComp
}

// completeServices completes --service with the services of the --cluster
// already typed; nothing without one.
func completeServices(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	cluster, _ := cmd.Flags().GetString("cluster")
	if cluster == "" {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return awsNames("ecs", "list-services", "--cluster", cluster), cobra.ShellCompDirectiveNoFileComp
}

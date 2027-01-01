// Package aca holds Azure Container Apps helpers: deploying a new image,
// waiting until its revision is ready and healthy, and setting the minimum
// replica count.
//
// All Azure access goes through [Client], which runs the az CLI. As in
// tasks/ecs, its Run field lets tests drive the deploy and wait flows with
// canned responses, and the decisions are plain functions:
// [SelectContainer] picks the container to update and [Progress] judges a
// revision.
package aca

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Command returns the `bh aca` command group.
func Command() *cobra.Command {
	return cli.Group("aca", "Azure Container Apps deploys, scaling and revision waits", nil,
		deployCmd(),
		scaleCmd(),
		waitCmd(),
	)
}

// AddGroupFlag adds --group, the resource group, backed by CONTAINER_GROUP.
// bh release uses it too.
func AddGroupFlag(cmd *cobra.Command, group *string) {
	cmd.Flags().StringVarP(group, "group", "g", "", "Azure resource group of the app")
	cli.FlagEnv(cmd, "group", "CONTAINER_GROUP")
	_ = cmd.RegisterFlagCompletionFunc("group", cobra.NoFileCompletions)
}

// target is an app and how to wait for it.
type target struct {
	group, app string
	timeout    time.Duration
	failFast   bool
}

// client returns a Client for the command, with the wait settings.
func (t *target) client(cmd *cobra.Command) *Client {
	c := NewClient(cmd.ErrOrStderr())
	c.FailFast = t.failFast
	return c
}

// register adds the flags every command in the group has, each with its
// pipeline variable and completion.
func (t *target) register(cmd *cobra.Command) {
	AddGroupFlag(cmd, &t.group)
	_ = cmd.MarkFlagRequired("group")
	cmd.Flags().StringVarP(&t.app, "app", "a", "", "container app name")
	cli.FlagEnv(cmd, "app", "CONTAINER_SERVICE")
	_ = cmd.MarkFlagRequired("app")
	_ = cmd.RegisterFlagCompletionFunc("app", cobra.NoFileCompletions)
	cmd.Flags().DurationVar(&t.timeout, "timeout", 15*time.Minute, "how long to wait for the revision, e.g. 10m")
	_ = cmd.RegisterFlagCompletionFunc("timeout", cli.FixedCompletions("5m", "10m", "15m", "30m"))
	cmd.Flags().BoolVar(&t.failFast, "fail-fast", true, "fail as soon as a replica can't pull its image or keeps crashing")
}

// deployCmd is `bh aca deploy`: [Client.Deploy] within --timeout. It prints
// the revision even when the wait fails, since the revision exists by then.
func deployCmd() *cobra.Command {
	var (
		t                target
		image, container string
		wait             bool
	)
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Deploy a new image to a container app and wait until its revision is healthy",
		Long: "Update one container of the app to the image, which creates a new revision, then wait\n" +
			"until that revision is provisioned, is the app's latest ready revision, and isn't\n" +
			"degraded or unhealthy. On failure, the revision's recent system logs are printed:\n" +
			"usually the actual error (an image that can't be pulled, a failing probe).\n\n" +
			"While waiting, it reads the revision's replicas and prints container problems as they\n" +
			"appear. With --fail-fast (the default), a replica that can't pull its image or keeps\n" +
			"crashing fails the deploy at once, instead of when Container Apps gives up on the\n" +
			"revision about 10 minutes later.\n\n" +
			"If Azure rejects the image outright, such as one in a registry the app can't pull from,\n" +
			"the previous image is put back, because Azure would otherwise reject every later update\n" +
			"to the app, even one that only scales it.\n\n" +
			"With one container in the app, --container isn't needed. With several, it defaults to\n" +
			"the container named like the app. Prints the revision name.",
		Example: "  bh aca deploy -g myapp-rg -a myapp-api -i myregistry.azurecr.io/myapp-api:main__1a2b3c4d-42\n" +
			"  # with CONTAINER_GROUP and CONTAINER_SERVICE set as CI variables:\n" +
			"  bh aca deploy -i \"$IMAGE\" --timeout 20m",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
			defer cancel()
			res, err := t.client(cmd).Deploy(ctx, t.group, t.app, container, image, nil, wait)
			if res.Revision != "" {
				fmt.Fprintln(cmd.OutOrStdout(), res.Revision)
			}
			if err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	t.register(cmd)
	cmd.Flags().StringVarP(&image, "image", "i", "", "image to deploy, with its tag or digest")
	_ = cmd.MarkFlagRequired("image")
	_ = cmd.RegisterFlagCompletionFunc("image", cobra.NoFileCompletions)
	cmd.Flags().StringVar(&container, "container", "", "container to update, for apps with several")
	cli.FlagEnv(cmd, "container", "CONTAINER_NAME")
	_ = cmd.RegisterFlagCompletionFunc("container", cobra.NoFileCompletions)
	cmd.Flags().BoolVar(&wait, "wait", true, "wait for the revision; --wait=false returns once the app is updated")
	return cmd
}

// scaleCmd is `bh aca scale`: [Client.SetMinReplicas] within --timeout.
func scaleCmd() *cobra.Command {
	var (
		t           target
		minReplicas int
		wait        bool
	)
	cmd := &cobra.Command{
		Use:   "scale",
		Short: "Set a container app's minimum replica count",
		Long: "Set the app's minimum number of replicas, and wait for the resulting revision: until it's\n" +
			"ready, or at 0 until it's provisioned (it may carry an image that never starts, such as a\n" +
			"failed canary's, and at 0 doesn't need to). If the count is already set, nothing changes.\n" +
			"Above 0, --fail-fast (the default) fails as soon as a replica can't pull its image or\n" +
			"keeps crashing.\n\n" +
			"At 0 the app scales to zero when idle and isn't billed for usage, which is how a\n" +
			"pre-environment is switched off. Container Apps can't fully stop an app: incoming\n" +
			"requests (or other scale rules) still start replicas. Scaling in to zero happens after\n" +
			"a 300-second cool-down, which this doesn't wait for.",
		Example: "  bh aca scale -g myapp-rg -a myapp-api-prestaging --min-replicas 0\n" +
			"  bh aca scale -g myapp-rg -a myapp-api-prestaging --min-replicas 1",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if minReplicas < 0 {
				return cli.Usagef("--min-replicas must be 0 or more")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
			defer cancel()
			if err := t.client(cmd).SetMinReplicas(ctx, t.group, t.app, minReplicas, wait); err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	t.register(cmd)
	cmd.Flags().IntVar(&minReplicas, "min-replicas", 0, "minimum number of replicas")
	_ = cmd.MarkFlagRequired("min-replicas")
	_ = cmd.RegisterFlagCompletionFunc("min-replicas", cli.FixedCompletions("0", "1", "2"))
	cmd.Flags().BoolVar(&wait, "wait", true, "wait for the resulting revision (ready, or provisioned at 0)")
	return cmd
}

// waitCmd is `bh aca wait`: it looks up the app's latest revision and waits
// for that one to be [Healthy].
func waitCmd() *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Wait for a container app's latest revision to be ready and healthy",
		Long: "Wait until the app's latest revision is provisioned, ready and healthy, failing if it\n" +
			"fails or --timeout passes. For deploys started by something else, such as Terraform.\n" +
			"As with deploy, --fail-fast (the default) fails as soon as a replica can't pull its\n" +
			"image or keeps crashing.",
		Example:           "  bh aca wait -g myapp-rg -a myapp-api --timeout 10m",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
			defer cancel()
			c := t.client(cmd)
			a, err := c.GetApp(ctx, t.group, t.app)
			if err != nil {
				return cli.Failf("%v", err)
			}
			if err := c.Wait(ctx, t.group, t.app, a.Properties.LatestRevisionName, Healthy); err != nil {
				return cli.Failf("%v", err)
			}
			return nil
		},
	}
	t.register(cmd)
	return cmd
}

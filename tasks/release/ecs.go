package release

import (
	"context"
	"fmt"
	"io"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/ecs"
)

// TargetECS is an Amazon ECS service.
const TargetECS = "ecs"

// ecsTarget deploys to Amazon ECS. The registry's region isn't used: ECS
// keeps the aws CLI's, since the two may differ on purpose.
var ecsTarget = target{
	name: TargetECS,
	check: func(f *targetFlags, _ string) error {
		if f.ecs.Cluster == "" || f.ecs.Service == "" {
			return cli.Usagef("an ECS deploy needs --cluster (CONTAINER_CLUSTER) and --service (CONTAINER_SERVICE)")
		}
		return nil
	},
	open: func(_ context.Context, f *targetFlags, _, _ string, log io.Writer) (*service, error) {
		return ecsService(ecs.NewClient(f.ecs.Region, log), f), nil
	},
}

// ecsService is the ECS service the flags name. A canary is scaled up by a
// call of its own before the deploy, since a deploy keeps the task count.
func ecsService(c *ecs.Client, f *targetFlags) *service {
	cluster, name := f.ecs.Cluster, f.ecs.Service
	return &service{
		name: name, log: c.Log,
		deploy: func(ctx context.Context, image string, canary *int, wait bool) error {
			if canary != nil {
				svc, err := c.DescribeService(ctx, cluster, name)
				if err != nil {
					return err
				}
				if svc.DesiredCount != *canary {
					fmt.Fprintf(c.Log, "%s: canary: scaling %d -> %d\n", name, svc.DesiredCount, *canary)
					if err := c.UpdateService(ctx, cluster, name, "", canary); err != nil {
						return err
					}
				}
			}
			_, err := c.Deploy(ctx, cluster, name, f.container, image, wait)
			return err
		},
		toZero: func(ctx context.Context, wait bool) error {
			return c.Scale(ctx, cluster, name, 0, wait)
		},
		zeroing: "scaling back to 0",
		close:   func() {},
	}
}

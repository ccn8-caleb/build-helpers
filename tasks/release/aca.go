package release

import (
	"context"
	"fmt"
	"io"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/aca"
)

// TargetACA is an Azure Container App.
const TargetACA = "aca"

// acaTarget deploys to Azure Container Apps.
var acaTarget = target{
	name: TargetACA,
	check: func(f *targetFlags, _ string) error {
		if f.group == "" || f.ecs.Service == "" {
			return cli.Usagef("a Container Apps deploy needs --group (CONTAINER_GROUP) and --service (CONTAINER_SERVICE), the app name")
		}
		return nil
	},
	open: func(_ context.Context, f *targetFlags, _, _ string, log io.Writer) (*service, error) {
		return acaService(aca.NewClient(log), f), nil
	},
}

// acaService is the container app the flags name. Its task count is the
// minimum replica count, which a canary sets in the same update as the
// image, so the new revision starts with replicas to check.
func acaService(c *aca.Client, f *targetFlags) *service {
	group, app := f.group, f.ecs.Service
	return &service{
		name: app, log: c.Log,
		deploy: func(ctx context.Context, image string, canary *int, wait bool) error {
			if canary != nil {
				fmt.Fprintf(c.Log, "%s: canary: min replicas %d\n", app, *canary)
			}
			_, err := c.Deploy(ctx, group, app, f.container, image, canary, wait)
			return err
		},
		toZero: func(ctx context.Context, wait bool) error {
			return c.SetMinReplicas(ctx, group, app, 0, wait)
		},
		zeroing: "setting min replicas back to 0",
		close:   func() {},
	}
}

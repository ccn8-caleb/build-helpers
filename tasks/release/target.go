package release

import (
	"context"
	"fmt"
	"io"
	"time"
)

// target is a place an image can be deployed to. The commands know targets
// only through this, so a new one is a file with its target, an entry in
// [targets], and its rule in [ResolveTarget].
type target struct {
	// name is its DEPLOY_TARGET value.
	name string
	// check returns a usage error when a setting the target needs is
	// missing. It runs before anything else does.
	check func(f *targetFlags, provider string) error
	// open connects to the service the flags name. registryRegion is the
	// image registry's region, or "" when it isn't known.
	open func(ctx context.Context, f *targetFlags, provider, registryRegion string, log io.Writer) (*service, error)
}

// targets are the targets bh release can deploy to.
var targets = []target{ecsTarget, acaTarget, k8sTarget}

// targetNames are the names of [targets], in the same order.
func targetNames() []string {
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.name
	}
	return names
}

// service is the running service a release changes, whatever it runs on.
type service struct {
	name string
	log  io.Writer
	// deploy sets the image and, with wait, waits until it's running. With
	// canary, the service runs that many tasks from here on.
	deploy func(ctx context.Context, image string, canary *int, wait bool) error
	// toZero scales the service to 0 tasks.
	toZero func(ctx context.Context, wait bool) error
	// zeroing says what toZero does, in the log of a failed canary.
	zeroing string
	// close removes what open left on disk.
	close func()
}

// zeroTimeout is how long scaling a failed canary back may take.
const zeroTimeout = 5 * time.Minute

// ship deploys image. With canary, the service is a pre-environment that
// sits at 0 tasks: it runs that many for the deploy, and goes back to 0 if
// the deploy fails. The error returned is always the deploy's own.
func (s *service) ship(ctx context.Context, image string, canary *int, wait bool) error {
	err := s.deploy(ctx, image, canary, wait)
	if err == nil || canary == nil {
		return err
	}
	// The deploy's context may have run out; give the scale-down its own.
	down, cancel := context.WithTimeout(context.Background(), zeroTimeout)
	defer cancel()
	fmt.Fprintf(s.log, "%s: canary failed, %s\n", s.name, s.zeroing)
	if zerr := s.toZero(down, false); zerr != nil {
		fmt.Fprintf(s.log, "%s: %s failed too: %v\n", s.name, s.zeroing, zerr)
	}
	return err
}

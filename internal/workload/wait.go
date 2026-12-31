package workload

import (
	"context"
	"fmt"
	"io"
	"time"
)

// State is where a rollout, a scaling or a Job stands.
type State int

// The states a [Waiter]'s Check reports.
const (
	InProgress State = iota
	Completed
	Failed
)

// FatalReasons are the reasons a container waits to start that don't fix
// themselves: the image can't be pulled (after the platform's own retries),
// the image name or container config is wrong, or the container keeps
// exiting. They're Kubernetes' names, which Container Apps reports too.
var FatalReasons = []string{
	"ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull",
	"CreateContainerConfigError", "CreateContainerError", "CrashLoopBackOff",
}

// Waiter polls something until it's done. Every deploy target waits with
// it, so they all log, give up and explain a failure the same way, and
// differ only in what they look at.
type Waiter struct {
	// Name is what's waited for. It starts each log line and the error.
	Name string
	Log  io.Writer
	// Poll is the time between checks.
	Poll time.Duration
	// Check reads the current state, with a one-line summary for the log.
	Check func(ctx context.Context) (State, string, error)
	// Watch, when set, runs after a check that's still in progress. It can
	// end the wait early by returning why it can't succeed; "" goes on.
	Watch func(ctx context.Context) string
	// Explain, when set, logs what's behind a failure. It isn't given the
	// wait's context, which may have ended: it needs a timeout of its own.
	Explain func()
}

// Wait checks until the state is Completed (nil) or Failed, Watch gives up,
// or ctx ends, logging the summary whenever it changes. A Check that fails
// ends the wait with its error, unexplained, unless ctx has ended: then
// that's why it failed.
func (w Waiter) Wait(ctx context.Context) error {
	fail := func(msg string) error {
		if w.Explain != nil {
			w.Explain()
		}
		return fmt.Errorf("%s: %s", w.Name, msg)
	}
	last := ""
	for {
		state, summary, err := w.Check(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return fail("gave up waiting (" + last + ")")
			}
			return err
		}
		if summary != last {
			fmt.Fprintf(w.Log, "%s: %s\n", w.Name, summary)
			last = summary
		}
		switch state {
		case Completed:
			return nil
		case Failed:
			return fail(summary)
		}
		if w.Watch != nil {
			if reason := w.Watch(ctx); reason != "" {
				return fail(reason + " (" + summary + ")")
			}
		}
		select {
		case <-ctx.Done():
			return fail("gave up waiting (" + summary + ")")
		case <-time.After(w.Poll):
		}
	}
}

// Once logs lines that a wait finds again on every check, each only the
// first time.
type Once struct {
	Log  io.Writer
	seen map[string]bool
}

// Print logs line, indented, unless it already logged one with this key.
func (o *Once) Print(key string, line any) {
	if o.seen[key] {
		return
	}
	if o.seen == nil {
		o.seen = map[string]bool{}
	}
	o.seen[key] = true
	fmt.Fprintf(o.Log, "  %v\n", line)
}

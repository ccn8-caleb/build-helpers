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
	// Check reads the current state, with a one-line summary for the log
	// ("" logs nothing). An error means it couldn't be read, not that the
	// rollout failed.
	Check func(ctx context.Context) (State, string, error)
	// Watch, when set, runs after a check that's still in progress. It can
	// end the wait early by returning why it can't succeed; "" goes on.
	Watch func(ctx context.Context) string
	// Explain, when set, logs what's behind a failure. It isn't given the
	// wait's context, which may have ended: it needs a timeout of its own.
	Explain func()
}

// Wait checks until the state is Completed (nil) or Failed, Watch gives up,
// or ctx ends, logging the summary whenever it changes.
//
// A Check that fails says nothing about the rollout: a cloud's API can be
// unavailable for a moment while a deploy goes well. So it's logged and tried
// again, and only maxFailedReads in a row end the wait, with the last error,
// unexplained. Something that doesn't exist or can't be read at all takes that
// long too, so callers read it once before they wait.
func (w Waiter) Wait(ctx context.Context) error {
	fail := func(msg string) error {
		if w.Explain != nil {
			w.Explain()
		}
		return fmt.Errorf("%s: %s", w.Name, msg)
	}
	last := "its status was never read"
	failed := 0 // reads in a row
	for {
		state, summary, err := w.Check(ctx)
		switch {
		case err != nil && ctx.Err() != nil:
			// That's why it failed.
			return fail("gave up waiting (" + last + ")")
		case err != nil:
			if failed++; failed == maxFailedReads {
				return fmt.Errorf("%s: couldn't read its status %d times in a row: %w", w.Name, failed, err)
			}
			fmt.Fprintf(w.Log, "%s: couldn't read its status, trying again (%d of %d): %v\n", w.Name, failed, maxFailedReads, err)
		default:
			failed = 0
			if summary != last && summary != "" {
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
		}
		select {
		case <-ctx.Done():
			return fail("gave up waiting (" + last + ")")
		case <-time.After(w.Poll):
		}
	}
}

// maxFailedReads is how many checks in a row may fail before [Waiter.Wait]
// gives up. With the 5 or 10 seconds between checks, that rides out 20 to 40
// seconds without an answer.
const maxFailedReads = 5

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

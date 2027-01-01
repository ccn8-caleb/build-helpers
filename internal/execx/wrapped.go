package execx

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Signalled is the cause of a context that a signal ended (see
// [WithSignals]).
type Signalled struct{ os.Signal }

// Error says which signal it was.
func (s Signalled) Error() string {
	switch s.Signal {
	case os.Interrupt:
		return "got SIGINT"
	case syscall.SIGTERM:
		return "got SIGTERM"
	}
	return "got signal " + s.Signal.String()
}

// WithSignals returns a context that Ctrl-C (SIGINT) or SIGTERM ends, with a
// [Signalled] as its cause. Signals after the first change nothing. stop ends
// the context and gives the signals their normal effect again.
func WithSignals(parent context.Context) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(parent)
	got := make(chan os.Signal, 1)
	signal.Notify(got, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case s := <-got:
			cancel(Signalled{s})
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(got)
		cancel(nil)
	}
}

// ShellGone is the cause of a context that ended because the process that
// started bh is gone (see [WatchParent]).
type ShellGone struct{}

// Error says what happened.
func (ShellGone) Error() string { return "the shell that started bh is gone" }

// What WatchParent goes by; tests replace them.
var (
	// parentID is the process that started bh, or once that one is gone, the
	// system's or the container's first process.
	parentID = os.Getppid
	// inBackground reports whether a shell started bh with &.
	inBackground = func() bool { return signal.Ignored(os.Interrupt) }
)

// WatchParent returns a context that ends, with [ShellGone] as its cause, when
// the process that started bh is gone. It's for a CI system that signals only
// the shell of a job's step when the job is cancelled: bh then hears nothing,
// but the shell doesn't outlive it.
//
// A shell that puts a program in the background on purpose, with &, has it
// ignore SIGINT. Such a program may well outlive its shell, so then the context
// is ctx itself. So call this before [WithSignals], which changes what SIGINT
// does.
func WatchParent(ctx context.Context) (context.Context, context.CancelFunc) {
	parent := parentID()
	if parent <= 1 || inBackground() {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if parentID() != parent {
					cancel(ShellGone{})
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// Stopping is how a command from [StartWrapped] is stopped.
type Stopping struct {
	// Grace is how long the command may write nothing, once it's told to stop,
	// before it's ended. Every byte it writes gives it that long again.
	Grace time.Duration
	// Wait is how long to hold back a SIGTERM, for when whoever stopped bh
	// signals the command as well. 0 passes it on at once.
	Wait time.Duration
	// Told is called when ctx ends, before the command is told, and Ended just
	// before it's ended for its silence.
	Told, Ended func()
}

// wrapped is a command that [StartWrapped] started.
type wrapped struct {
	cmd   *exec.Cmd
	stop  Stopping
	group bool // it has a process group of its own (ownGroup)
	pipes []*os.File
	wrote atomic.Int64 // when it last wrote something, in Unix nanoseconds
}

// endWait is how long to wait for the output of a command that was ended.
const endWait = 2 * time.Second

// restWait is how long what the command leaves running gets to end by
// itself. The command may have told it to, and a second signal at the same
// moment can make a shell forget the first.
const restWait = time.Second

// StartWrapped starts c, a command of the user's own choice, with its output
// going to c.Stdout and c.Stderr (nil throws it away). wait waits for it to
// end and for all of its output, and returns its error.
//
// It's for commands that may be halfway through something, such as a
// terraform apply that has yet to save its state. So when ctx ends, the
// command is told to stop and then left to it, for as long as it keeps
// writing. Only after stop.Grace without a sign of life is it ended.
// [Run] and the rest are for bh's own calls, which have a fixed time to stop.
//
// How it's told depends on the signal that ended ctx:
//
//   - Ctrl-C in a terminal has already reached it, so nothing is sent. A
//     second signal would make terraform quit without saving.
//   - SIGINT elsewhere goes to its whole process group, as in a terminal.
//   - SIGTERM, or an end without a signal, goes to the command alone: its
//     helpers, such as terraform's providers, have to outlive it. If it was a
//     script and leaves programs running, those get SIGINT, unless they end
//     within a second of it. With stop.Wait, all of this comes later, if it's
//     still needed by then.
func StartWrapped(ctx context.Context, c *exec.Cmd, stop Stopping) (wait func() error, err error) {
	w := &wrapped{cmd: c, stop: stop, group: ownGroup(c)}
	var copies []func() error
	var ends []*os.File
	pipe := func(dst io.Writer) (*os.File, error) {
		r, in, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		if dst == nil {
			dst = io.Discard
		}
		w.pipes, ends = append(w.pipes, r), append(ends, in)
		copies = append(copies, func() error { return w.copy(dst, r) })
		return in, nil
	}
	stdout, stderr := c.Stdout, c.Stderr
	in, err := pipe(stdout)
	if err == nil {
		c.Stdout, c.Stderr = in, in
		if stdout != stderr {
			if in, err = pipe(stderr); err == nil {
				c.Stderr = in
			}
		}
	}
	if err == nil {
		err = c.Start()
	}
	for _, f := range ends {
		f.Close() // the command has its own
	}
	if err != nil {
		w.close()
		return nil, err
	}
	return func() error { return w.wait(ctx, copies) }, nil
}

// copy copies one stream to dst until the command and everything it started
// have closed it. If dst fails, the stream is closed, so the command notices.
func (w *wrapped) copy(dst io.Writer, r *os.File) error {
	defer r.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			w.wrote.Store(time.Now().UnixNano())
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, os.ErrClosed):
			return nil
		case err != nil:
			return err
		}
	}
}

// close stops reading the output.
func (w *wrapped) close() {
	for _, r := range w.pipes {
		r.Close()
	}
}

// wait waits for the command to end and its output to be copied, and sees to
// its stopping when ctx ends.
func (w *wrapped) wait(ctx context.Context, copies []func() error) error {
	exited, copied := make(chan error, 1), make(chan error, 1)
	go func() { exited <- w.cmd.Wait() }()
	go func() {
		errs := make([]error, len(copies))
		var wg sync.WaitGroup
		for i, c := range copies {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = c()
			}()
		}
		wg.Wait()
		copied <- errors.Join(errs...)
	}()

	var err, copyErr error
	var ended time.Time // when it was ended for its silence
	var tick <-chan time.Time
	running, open := true, true
	told, sent := false, false // that ctx has ended, and that bh has told the command
	var send time.Time         // when to
	var rest time.Time         // when to tell what the command left behind
	done := ctx.Done()
	for running || open || (told && ended.IsZero() && w.group && groupAlive(w.cmd.Process)) {
		select {
		case err = <-exited:
			running = false
			if sent && w.group && !interrupted(ctx) {
				rest = time.Now().Add(restWait)
			}
		case copyErr = <-copied:
			open = false
		case <-done:
			done, told = nil, true
			t := time.NewTicker(50 * time.Millisecond)
			defer t.Stop()
			tick = t.C
			w.stop.Told()
			w.wrote.Store(time.Now().UnixNano())
			if w.stop.Wait == 0 || interrupted(ctx) {
				w.tell(ctx, running)
				sent = true
			} else {
				send = time.Now().Add(w.stop.Wait)
			}
		case <-tick:
			if !sent && time.Now().After(send) {
				w.tell(ctx, running)
				sent = true
				w.wrote.Store(time.Now().UnixNano()) // its time starts now
			}
			if !rest.IsZero() && time.Now().After(rest) {
				signalTo(w.cmd.Process, true, os.Interrupt)
				rest = time.Time{}
			}
			if !ended.IsZero() {
				if time.Since(ended) > endWait {
					w.close() // something out of reach still holds it
				}
			} else if sent && time.Since(time.Unix(0, w.wrote.Load())) > w.stop.Grace {
				w.stop.Ended()
				ended = time.Now()
				_ = w.cmd.Process.Kill()
				if w.group {
					killGroup(w.cmd.Process)
				}
			}
		}
	}
	if err == nil {
		return copyErr
	}
	return err
}

// tell tells the command to stop, or if it isn't running any more, what it
// left behind. See [StartWrapped] for who gets which signal.
func (w *wrapped) tell(ctx context.Context, running bool) {
	switch {
	case interrupted(ctx) && !w.group: // the terminal told it
	case interrupted(ctx), !running && w.group:
		signalTo(w.cmd.Process, w.group, os.Interrupt)
	case running:
		signalTo(w.cmd.Process, false, syscall.SIGTERM)
	}
}

// interrupted reports whether it was SIGINT that ended ctx.
func interrupted(ctx context.Context) bool {
	var s Signalled
	return errors.As(context.Cause(ctx), &s) && s.Signal == os.Interrupt
}

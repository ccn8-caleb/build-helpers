//go:build unix

package execx

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// readyWriter keeps the output and calls ready once it has "ready" in it.
type readyWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	ready func()
}

func (w *readyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if w.ready != nil && strings.Contains(w.buf.String(), "ready") {
		w.ready()
		w.ready = nil
	}
	return len(p), nil
}

// counts is a script that counts the signals it gets, keeps working for two
// seconds while saying so, and ends by itself with exit code 5.
const counts = `n=0; trap 'n=$((n+1))' INT TERM; echo ready; i=0
while [ $i -lt 20 ]; do sleep 0.1; echo "saving $i"; i=$((i+1)); done; echo "saved, $n signals"; exit 5`

// TestStartWrapped stops scripts in every way, as soon as they're ready.
func TestStartWrapped(t *testing.T) {
	sigint, sigterm := Signalled{os.Interrupt}, Signalled{syscall.SIGTERM}
	tests := []struct {
		name, script string
		cause        error
		grace        time.Duration
		want, not    string // in the output
		exit         int    // -1: ended by a signal
		ended        bool
		under        time.Duration
	}{
		// Longer than the grace period, but never silent for that long.
		{"SIGTERM, saves and ends", counts, sigterm, time.Second, "saved, 1 signals", "", 5, false, 9 * time.Second},
		{"SIGINT, saves and ends", counts, sigint, time.Second, "saved, 1 signals", "", 5, false, 9 * time.Second},
		{"no signal, saves and ends", counts, nil, time.Second, "saved, 1 signals", "", 5, false, 9 * time.Second},
		// As terraform and its providers: the helper must not be told to end.
		{"SIGTERM, a helper outlives it", `sleep 20 & h=$!; trap 'sleep 0.3; kill -0 $h && echo helper alive; kill $h; exit 4' TERM; echo ready; wait`,
			sigterm, 5 * time.Second, "helper alive", "", 4, false, 9 * time.Second},
		// The script dies of SIGTERM; the tool it ran still gets to save.
		{"SIGTERM, a script around a tool", `sh -c '` + strings.ReplaceAll(counts, "'", `"`) + `'; echo next`,
			sigterm, time.Second, "saved, 1 signals", "next", -1, false, 9 * time.Second},
		{"SIGTERM, doesn't respond", `trap '' INT TERM; echo ready; sleep 20; echo next`,
			sigterm, 500 * time.Millisecond, "ready", "next", -1, true, 5 * time.Second},
		{"SIGINT, doesn't respond", `trap '' INT TERM; echo ready; sleep 20; echo next`,
			sigint, 500 * time.Millisecond, "ready", "next", -1, true, 5 * time.Second},
		// It has ended, but left something that holds its output.
		{"SIGTERM, only a leftover", `(trap '' INT; echo ready; exec sleep 20) & exit 0`,
			sigterm, 500 * time.Millisecond, "ready", "", 0, true, 5 * time.Second},
	}
	defer func(f func() bool) { hasTerminal = f }(hasTerminal)
	hasTerminal = func() bool { return false }
	t.Run("all", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				out := &readyWriter{ready: func() { cancel(tt.cause) }}
				c := exec.Command("sh", "-c", tt.script)
				c.Stdout, c.Stderr = out, out
				told, ended := 0, 0
				start := time.Now()
				wait, err := StartWrapped(ctx, c, Stopping{Grace: tt.grace, Told: func() { told++ }, Ended: func() { ended++ }})
				if err != nil {
					t.Fatal(err)
				}
				err = wait()
				got := 0
				var exit *exec.ExitError
				if errors.As(err, &exit) {
					got = exit.ExitCode()
				} else if err != nil {
					t.Error(err)
				}
				if got != tt.exit || told != 1 || (ended == 1) != tt.ended {
					t.Errorf("exit %d, told %d, ended %d\n%s", got, told, ended, out.buf.String())
				}
				if !strings.Contains(out.buf.String(), tt.want) || (tt.not != "" && strings.Contains(out.buf.String(), tt.not)) {
					t.Errorf("output:\n%s", out.buf.String())
				}
				if took := time.Since(start); took > tt.under {
					t.Errorf("took %v", took)
				}
				for range 50 {
					if !groupAlive(c.Process) {
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Error("something it started is still running")
			})
		}
	})
}

// TestStartWrappedInATerminal: Ctrl-C has reached the command already, so bh
// sends nothing. A SIGTERM was for bh alone, so that's passed on.
func TestStartWrappedInATerminal(t *testing.T) {
	defer func(f func() bool) { hasTerminal = f }(hasTerminal)
	hasTerminal = func() bool { return true }
	for cause, want := range map[os.Signal]string{os.Interrupt: "saved, 0 signals", syscall.SIGTERM: "saved, 1 signals"} {
		ctx, cancel := context.WithCancelCause(context.Background())
		out := &readyWriter{ready: func() { cancel(Signalled{cause}) }}
		c := exec.Command("sh", "-c", counts)
		c.Stdout, c.Stderr = out, out
		wait, err := StartWrapped(ctx, c, Stopping{Grace: time.Second, Told: func() {}, Ended: func() { t.Error("ended") }})
		if err != nil {
			t.Fatal(err)
		}
		_ = wait()
		if !strings.Contains(out.buf.String(), want) {
			t.Errorf("%v: want %q in:\n%s", cause, want, out.buf.String())
		}
	}
}

// TestStartWrappedErrors: one that can't start, and a log that fails.
func TestStartWrappedErrors(t *testing.T) {
	if _, err := StartWrapped(context.Background(), exec.Command("/nosuchtool"), Stopping{}); err == nil {
		t.Error("no error for a tool that isn't there")
	}
	c := exec.Command("sh", "-c", "echo x")
	c.Stdout = failingWriter{}
	wait, err := StartWrapped(context.Background(), c, Stopping{})
	if err != nil {
		t.Fatal(err)
	}
	if err := wait(); !errors.Is(err, errLog) {
		t.Errorf("err = %v, want the log's", err)
	}
}

var errLog = errors.New("the log is full")

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errLog }

// TestWithSignals sends this process a signal.
func TestWithSignals(t *testing.T) {
	for sig, want := range map[syscall.Signal]string{syscall.SIGINT: "got SIGINT", syscall.SIGTERM: "got SIGTERM"} {
		ctx, stop := WithSignals(context.Background())
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the context didn't end")
		}
		if got := context.Cause(ctx).Error(); got != want {
			t.Errorf("cause %q, want %q", got, want)
		}
		stop()
	}
	if got := (Signalled{syscall.SIGHUP}).Error(); got != "got signal hangup" {
		t.Error(got)
	}
}

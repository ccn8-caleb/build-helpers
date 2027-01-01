//go:build unix

package execx

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// wrapper puts a tool named slow on PATH that's built like az: a script
// that starts another program and waits for it. It returns a function that
// gives that program's process ID.
func wrapper(t *testing.T) (child func() int) {
	t.Helper()
	dir := t.TempDir()
	pid := filepath.Join(dir, "pid")
	script := "#!/bin/sh\n/bin/sh -c 'echo $$ > " + pid + "; exec sleep 30'\necho finished\n"
	if err := os.WriteFile(filepath.Join(dir, "slow"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	old := Stderr
	Stderr = io.Discard
	t.Cleanup(func() { Stderr = old })
	return func() int {
		t.Helper()
		b, err := os.ReadFile(pid)
		if err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
}

// At the time limit, a tool is stopped along with the programs it started.
func TestStopsEverythingTheToolStarted(t *testing.T) {
	child := wrapper(t)
	defer func(f func() bool) { hasTerminal = f }(hasTerminal)
	hasTerminal = func() bool { return false }

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Output(ctx, "", "slow")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("returned after %v, with a limit of 0.5s", took)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "stopped: the time ran out") {
		t.Errorf("err = %v", err)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Errorf("%v doesn't wrap the tool's own error", err)
	}
	// The child is gone, or is about to be: nobody but init waits for it.
	for range 50 {
		if syscall.Kill(child(), 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the program the tool started is still running")
}

// In a terminal the tool keeps the terminal's process group, so bh can only
// stop the tool itself, but still doesn't wait for what it started.
func TestReturnsInATerminal(t *testing.T) {
	child := wrapper(t)
	defer func(f func() bool, d time.Duration) { hasTerminal, grace = f, d }(hasTerminal, grace)
	hasTerminal, grace = func() bool { return true }, 200*time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	start := time.Now()
	_, err := Combined(ctx, "", "slow")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("returned %v after the start, with an interrupt after 0.5s", took)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "stopped: interrupted") {
		t.Errorf("err = %v", err)
	}
	_ = syscall.Kill(child(), syscall.SIGKILL)
}

// A tool that ends by itself isn't reported as stopped, even if something it
// left behind still holds its output.
func TestEndsByItself(t *testing.T) {
	wrapper(t)
	defer func(d time.Duration) { grace = d }(grace)
	grace = 200 * time.Millisecond
	out, err := Output(context.Background(), "", "sh", "-c", "sleep 3 & echo ok")
	if err != nil || string(out) != "ok\n" {
		t.Errorf("Output = %q, %v", out, err)
	}
	if _, err := Output(context.Background(), "", "sh", "-c", "exit 3"); err == nil || err.Error() != "exit status 3" {
		t.Errorf("err = %v, want the tool's own", err)
	}
}

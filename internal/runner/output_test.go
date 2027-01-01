//go:build unix

package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
	"github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
)

// noisyEnv makes this test binary a command that writes a lot, for
// [TestNoisyCommand]: "SEED EXIT".
const noisyEnv = "BH_TEST_NOISY"

// noisyLines are the lines a noisy command writes to one stream, the same
// every time for a seed: most are short, some far longer than a pipe's buffer.
func noisyLines(seed uint64, stream string) []string {
	rnd := rand.New(rand.NewPCG(seed, uint64(len(stream)+int(stream[0]))))
	lines := make([]string, 400+rnd.IntN(1200))
	for i := range lines {
		size := rnd.IntN(120)
		switch rnd.IntN(100) {
		case 0:
			size = rnd.IntN(200_000)
		case 1, 2, 3, 4, 5:
			size = rnd.IntN(4000)
		}
		lines[i] = fmt.Sprintf("%s %d %s$", stream, i, strings.Repeat(string(rune('a'+i%26)), size))
	}
	return lines
}

// TestNoisyCommand isn't a test: it's the command that
// TestNoOutputIsLost runs. It writes to both streams at the same time.
func TestNoisyCommand(t *testing.T) {
	seed, exit, ok := strings.Cut(os.Getenv(noisyEnv), " ")
	if !ok {
		t.Skip("only for TestNoOutputIsLost")
	}
	n, _ := strconv.ParseUint(seed, 10, 64)
	var wg sync.WaitGroup
	for name, f := range map[string]*os.File{"out": os.Stdout, "err": os.Stderr} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, line := range noisyLines(n, name) {
				if _, err := f.WriteString(line + "\n"); err != nil {
					os.Exit(99)
				}
			}
		}()
	}
	wg.Wait()
	code, _ := strconv.Atoi(exit)
	os.Exit(code)
}

// TestNoOutputIsLost runs commands that write random lines to stdout and
// stderr at the same time, in every mode, passing and failing, with the two
// streams going to one place and to two. Each stream's lines must all arrive:
// once, in order. A line that fits in a pipe's atomic write must arrive whole;
// in a longer one the kernel itself can put the other stream's.
func TestNoOutputIsLost(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type how struct {
		mode  steps.Mode
		exit  int
		split bool // stdout and stderr go to two places
	}
	cases := map[string]how{
		"quiet, fails":               {steps.Quiet, 3, false},
		"github, fails":              {steps.GitHub, 3, false},
		"github, passes":             {steps.GitHub, 0, false},
		"verbose, one place, fails":  {steps.Verbose, 3, false},
		"verbose, one place, passes": {steps.Verbose, 0, false},
		"verbose, two places":        {steps.Verbose, 0, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			for range 2 {
				seed := rand.Uint64()
				t.Setenv(noisyEnv, fmt.Sprintf("%d %d", seed, c.exit))
				stdout, stderr, kept := runNoisy(t, c.mode, c.split, []string{self, "-test.run=^TestNoisyCommand$"}, c.exit)
				if !c.split {
					stderr = stdout
				}
				checkStream(t, seed, "out", stdout, !c.split)
				checkStream(t, seed, "err", stderr, !c.split)
				if c.mode == steps.Verbose && !c.split && !strings.Contains(stdout, kept) {
					t.Errorf("seed %d: the tail kept for the summary isn't the end of the output", seed)
				}
			}
		})
	}
}

// runNoisy runs argv as a step with its output going to real pipes, as in a
// CI job, and returns what arrived in each (all in stdout if it's one pipe),
// and what was kept for the summary.
func runNoisy(t *testing.T, mode steps.Mode, split bool, argv []string, exit int) (stdout, stderr, kept string) {
	t.Helper()
	var bufs [2]bytes.Buffer
	var files [2]*os.File
	var wg sync.WaitGroup
	open := func(i int) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		files[i] = w
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer r.Close()
			io.Copy(&bufs[i], r)
		}()
	}
	open(0)
	if split {
		open(1)
	} else {
		// Another *os.File for the same pipe, as with 2>&1.
		files[1] = dup(t, files[0])
	}
	oldOut, oldErr := execx.Stdout, execx.Stderr
	execx.Stdout, execx.Stderr = files[0], files[1]
	r := &Runner{Reporter: steps.Reporter{W: files[1], Mode: mode}}
	res := r.Reporter.RunTimed("noisy", nil, nil, func() error {
		_, err := r.command(context.Background(), ".", Command{Argv: argv})
		return err
	})
	execx.Stdout, execx.Stderr = oldOut, oldErr
	files[0].Close()
	files[1].Close()
	wg.Wait()
	if res.ExitCode() != exit {
		t.Errorf("exit code %d, want %d", res.ExitCode(), exit)
	}
	return bufs[0].String(), bufs[1].String(), res.Output
}

// checkStream checks that the lines of one stream all arrived, once and in
// order. With mixed, the other stream is in got as well, so only the lines
// short enough for the kernel to keep whole are compared, and for the others
// that each of their characters is there.
func checkStream(t *testing.T, seed uint64, stream, got string, mixed bool) {
	t.Helper()
	const atomic = 4096 // PIPE_BUF on Linux
	want := noisyLines(seed, stream)
	if !mixed {
		var lines []string
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, stream+" ") {
				lines = append(lines, l)
			}
		}
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Errorf("seed %d: %s: %d lines arrived, not the %d written", seed, stream, len(lines), len(want))
		}
		return
	}
	at, lost := 0, 0
	for _, l := range want {
		if len(l) >= atomic {
			continue
		}
		i := strings.Index(got[at:], l+"\n")
		if i < 0 {
			lost++
			continue
		}
		at += i + len(l)
	}
	if lost > 0 {
		t.Errorf("seed %d: %s: %d of %d lines are lost, broken or out of order", seed, stream, lost, len(want))
	}
	total := 0
	for _, s := range []string{"out", "err"} {
		for _, l := range noisyLines(seed, s) {
			total += strings.Count(l, "$") + strings.Count(l, "q")
		}
	}
	if n := strings.Count(got, "$") + strings.Count(got, "q"); n < total {
		t.Errorf("seed %d: %d characters are lost", seed, total-n)
	}
}

// TestOutputKeepsItsOrder: what a command writes to stdout and stderr in
// turn arrives in that order, when both go to one place.
func TestOutputKeepsItsOrder(t *testing.T) {
	script := `i=0; while [ $i -lt 300 ]; do echo "out $i"; echo "err $i" >&2; i=$((i+1)); done; exit 1`
	for _, mode := range []steps.Mode{steps.Quiet, steps.GitHub, steps.Verbose} {
		indent := "    "
		if mode == steps.Verbose {
			indent = ""
		}
		var want strings.Builder
		for i := range 300 {
			fmt.Fprintf(&want, "%sout %d\n%serr %d\n", indent, i, indent, i)
		}
		if got, _, _ := runNoisy(t, mode, false, []string{"sh", "-c", script}, 1); !strings.Contains(got, want.String()) {
			t.Errorf("mode %v: not in the order it was written", mode)
		}
	}
}

// TestOddOutput: bytes that aren't ordinary lines arrive as they are. Only a
// failure's indented output may differ, by the blank lines at its end.
func TestOddOutput(t *testing.T) {
	odd := "\n\nfirst\r\n  indented  \n\ttab\n1%\r2%\r\n\x1b[31mred\x1b[0m\nnul\x00byte\nbad\xff\xfeutf8\n日本語\n::notice::x\n" +
		strings.Repeat("L", 300_000) + "\n\nlast, without a line end"
	file := t.TempDir() + "/odd"
	if err := os.WriteFile(file, []byte(odd), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []steps.Mode{steps.GitHub, steps.Verbose} {
		if got, _, _ := runNoisy(t, mode, false, []string{"cat", file}, 0); !strings.Contains(got, odd) {
			t.Errorf("mode %v, passes: changed", mode)
		}
	}
	got, _, _ := runNoisy(t, steps.Quiet, false, []string{"sh", "-c", `cat "$0"; echo; echo; exit 1`, file}, 1)
	if want := "    " + strings.ReplaceAll(odd, "\n", "\n    ") + "\n"; !strings.HasSuffix(got, want) {
		t.Error("fails: changed by more than the indent")
	}
}

// TestStoppedStepShowsItsOutput: once a captured step is told to stop, what it
// wrote is shown at once, as bh may be killed before the step ends. None of it
// is shown twice.
func TestStoppedStepShowsItsOutput(t *testing.T) {
	env := clitest.New(t)
	ready := filepath.Join(env.Dir(), "ready")
	shown := filepath.Join(env.Dir(), "shown")
	env.On("apply", clitest.Reply{Script: `trap 'while [ ! -e ` + shown + ` ]; do sleep 0.05; done; echo saved; exit 1' TERM
echo step 1; : > ` + ready + `; while :; do sleep 0.05; done`})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(ready); err == nil {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	var mu sync.Mutex
	var log strings.Builder
	w := writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		log.Write(p)
		if strings.Contains(log.String(), "step 1") { // while apply still runs
			os.WriteFile(shown, nil, 0o600)
		}
		return len(p), nil
	})
	r := &Runner{Reporter: steps.Reporter{W: w, Mode: steps.GitHub}, Grace: 5 * time.Second}
	res := r.Step(ctx, "apply", ".", argv("apply"))
	if res.Outcome != report.Failed || res.ExitCode != 1 {
		t.Errorf("result: %+v", res)
	}
	want := "==> apply: told to stop (context canceled), and given time to do it safely\nstep 1\nsaved\n==> apply: FAILED (exit 1) in "
	if !strings.HasPrefix(log.String(), want) || strings.Count(log.String(), "step 1") != 1 {
		t.Errorf("log:\n%s\nwant it to start with:\n%s", log.String(), want)
	}

	// The next one doesn't start.
	if res := r.Step(ctx, "apply", ".", argv("apply")); res.Outcome != report.Error {
		t.Errorf("after the stop: %+v", res)
	}
}

// writerFunc is a writer that is a function.
type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// dup returns another file for the same pipe as f.
func dup(t *testing.T, f *os.File) *os.File {
	t.Helper()
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(fd), f.Name())
}

// TestNonBlockingLog: a log that another program made non-blocking, as
// Node.js does, and that's read slowly still gets all the output.
func TestNonBlockingLog(t *testing.T) {
	for _, mode := range []steps.Mode{steps.GitHub, steps.Verbose} {
		var fds [2]int
		if err := syscall.Pipe(fds[:]); err != nil {
			t.Fatal(err)
		}
		r, w := os.NewFile(uintptr(fds[0]), "r"), os.NewFile(uintptr(fds[1]), "w")
		if err := syscall.SetNonblock(fds[1], true); err != nil {
			t.Fatal(err)
		}
		done := make(chan string)
		go func() {
			time.Sleep(200 * time.Millisecond) // until the pipe is full
			got, _ := io.ReadAll(r)
			r.Close()
			done <- string(got)
		}()
		oldOut, oldErr := execx.Stdout, execx.Stderr
		execx.Stdout, execx.Stderr = w, w
		run := &Runner{Reporter: steps.Reporter{W: w, Mode: mode}}
		res := run.Step(context.Background(), "x", ".", argv("seq 100000"))
		execx.Stdout, execx.Stderr = oldOut, oldErr
		w.Close()
		if n := strings.Count(<-done, "\n"); n < 100000 || !res.Passed() {
			t.Errorf("mode %v: %d lines of 100000 arrived; %+v", mode, n, res)
		}
	}
}

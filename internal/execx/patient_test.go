//go:build unix

package execx_test

import (
	"bytes"
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// TestPatient: a pipe that another program made non-blocking, with a slow
// reader, still gets everything.
func TestPatient(t *testing.T) {
	// Opened while it's blocking, as bh's own stdout is: Go then doesn't know
	// that it has to wait.
	var fds [2]int
	if err := syscall.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	r, w := os.NewFile(uintptr(fds[0]), "r"), os.NewFile(uintptr(fds[1]), "w")
	defer r.Close()
	if err := syscall.SetNonblock(fds[1], true); err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte("0123456789abcde\n"), 1<<16) // 1 MiB; a pipe holds 64 KiB
	if n, err := w.Write(want); err == nil {
		t.Fatalf("a plain write took all %d bytes, so this doesn't test anything", n)
	}
	io.CopyN(io.Discard, r, 1<<16)

	done := make(chan []byte)
	go func() {
		time.Sleep(50 * time.Millisecond)
		got, _ := io.ReadAll(r)
		done <- got
	}()
	n, err := execx.Patient(w).Write(want)
	w.Close()
	if got := <-done; n != len(want) || err != nil || !bytes.Equal(got, want) {
		t.Errorf("wrote %d of %d, %v; %d arrived", n, len(want), err, len(got))
	}

	// A write that really fails still does.
	if _, err := execx.Patient(w).Write(want); err == nil {
		t.Error("no error for a closed pipe")
	}
}

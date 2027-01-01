//go:build !unix

package execx

import (
	"os"
	"os/exec"
)

// Without Unix's process groups and signals, only the tool itself is
// stopped, and at once.

// ownGroup does nothing here.
func ownGroup(*exec.Cmd) bool { return false }

// terminate ends the process.
func terminate(p *os.Process, _ bool) error { return p.Kill() }

// killGroup does nothing here.
func killGroup(*os.Process) {}

// signalTo ends the process, unless the signal is Ctrl-C's: the console has
// sent that to every program in it.
func signalTo(p *os.Process, _ bool, sig os.Signal) {
	if sig != os.Interrupt {
		_ = p.Kill()
	}
}

// groupAlive is for groups, which there aren't here.
func groupAlive(*os.Process) bool { return false }

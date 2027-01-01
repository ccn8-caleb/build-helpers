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

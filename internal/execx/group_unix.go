//go:build unix

package execx

import (
	"os"
	"os/exec"
	"syscall"
)

// hasTerminal reports whether bh runs in a terminal, rather than in a CI
// job. Tests replace it.
var hasTerminal = func() bool {
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	tty.Close()
	return true
}

// ownGroup makes cmd start in a process group of its own, so stopping it
// can reach the programs it starts, and reports whether it did. In a
// terminal it doesn't: a tool outside the terminal's own group is suspended
// when it asks for a password or an MFA code.
func ownGroup(cmd *exec.Cmd) bool {
	if hasTerminal() {
		return false
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return true
}

// terminate asks the process to end, or its whole group.
func terminate(p *os.Process, group bool) error {
	if group {
		return syscall.Kill(-p.Pid, syscall.SIGTERM)
	}
	return p.Signal(syscall.SIGTERM)
}

// killGroup ends what's left of the process's group.
func killGroup(p *os.Process) { _ = syscall.Kill(-p.Pid, syscall.SIGKILL) }

// signalTo sends a signal to the process, or to its whole group.
func signalTo(p *os.Process, group bool, sig os.Signal) {
	if s, ok := sig.(syscall.Signal); ok && group {
		_ = syscall.Kill(-p.Pid, s)
		return
	}
	_ = p.Signal(sig)
}

// groupAlive reports whether anything of the process's group is left.
func groupAlive(p *os.Process) bool { return syscall.Kill(-p.Pid, 0) == nil }

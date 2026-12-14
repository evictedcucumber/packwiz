//go:build !windows

package modrinth

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup puts what a command runs in a process group of its own, so that Ctrl+C in the terminal isn't sent to it
func ownProcessGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func shellCommand(line string) *exec.Cmd {
	return exec.Command("sh", "-c", line)
}

// killProcessGroup kills what a command started that is still running, the command being the leader of its group (see
// ownProcessGroup). running is whether the command itself is. While it is, its process ID is its own, so the group is
// certainly its. Once it has been waited for, what is left of the group (what it started and left running) is still
// killed, as that is what a caller with running false wants: a group ID is never given to another process while any
// member of the group is alive, so the only way to signal someone else's group is for the whole group to be gone and
// its ID reused in between, in which case there was nothing left to kill.
func killProcessGroup(c *exec.Cmd, running bool) {
	if c.Process != nil {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
}

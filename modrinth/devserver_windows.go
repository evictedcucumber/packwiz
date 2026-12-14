//go:build windows

package modrinth

import (
	"os/exec"
	"strconv"
	"syscall"
)

// ownProcessGroup puts what a command runs in a process group of its own, so that Ctrl+C in the console isn't sent to it
func ownProcessGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

func shellCommand(line string) *exec.Cmd {
	return exec.Command("cmd", "/C", line)
}

// killProcessGroup kills a command that is running and what it started. Once it has exited its process ID can be another
// process's, so there is nothing to do.
func killProcessGroup(c *exec.Cmd, running bool) {
	if !running || c.Process == nil {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
	_ = c.Process.Kill()
}

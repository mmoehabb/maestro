//go:build !windows

package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// backgroundProcess detaches the web service from the controlling terminal so
// it survives the CLI exiting.
func backgroundProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// processAlive reports whether a process with the given pid still runs.
// Zombies count as dead: an exited service must not block shutdown checks.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if at := bytes.LastIndexByte(data, ')'); at >= 0 && at+2 < len(data) && data[at+2] == 'Z' {
			return false
		}
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// stopProcess asks the service to terminate gracefully.
func stopProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}

// stopForce terminates the service immediately.
func stopForce(pid int) error {
	return syscall.Kill(pid, syscall.SIGKILL)
}

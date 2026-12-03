//go:build windows

package cli

import (
	"fmt"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// backgroundProcess detaches the web service from the controlling console so
// it survives the CLI exiting.
func backgroundProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | 0x00000008, // DETACHED_PROCESS
		HideWindow:    true,
	}
}

// processAlive reports whether a process with the given pid exists.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(handle)
	return true
}

// stopProcess terminates the service; Windows has no graceful cross-process signal.
func stopProcess(pid int) error {
	cmd := exec.Command("taskkill", "/PID", fmt.Sprint(pid), "/F")
	return cmd.Run()
}

// stopForce terminates the service immediately.
func stopForce(pid int) error {
	return stopProcess(pid)
}

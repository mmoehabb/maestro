package term

import "golang.org/x/sys/unix"

// Exiting reports whether the kernel has started tearing down the process.
// On macOS, teardown can wait for the controlling PTY's output to drain
// before the process becomes waitable.
func (p *Process) Exiting() bool {
	const exitingFlag = 0x00002000 // Darwin's P_WEXIT from sys/proc.h.
	info, err := unix.SysctlKinfoProc("kern.proc.pid", p.pid)
	return err == nil && info.Proc.P_flag&exitingFlag != 0
}

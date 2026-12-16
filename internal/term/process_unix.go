//go:build !windows

package term

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/unix"
)

// xpty's master is a blocking os.File. Duplicate it in nonblocking mode so Go's
// poller can interrupt both reads and writes when this transport is closed.
func paneTransport(pt xpty.Pty) (io.ReadWriteCloser, error) {
	p := pt.(*xpty.UnixPty)
	fd := -1
	var dupErr error
	if err := p.Control(func(master uintptr) {
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		fd, dupErr = syscall.Dup(int(master))
		if dupErr == nil {
			syscall.CloseOnExec(fd)
		}
	}); err != nil {
		return nil, err
	}
	if dupErr != nil {
		return nil, dupErr
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "maestro-pty"), nil
}

func prepareProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
}

func closeSlave(pt xpty.Pty) {
	if p, ok := pt.(*xpty.UnixPty); ok {
		_ = p.Slave().Close()
	}
}

func interruptProcess(cmd *exec.Cmd, _ *inputQueue) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
}

func ownProcess(cmd *exec.Cmd) (func(), error) {
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}

// Job-control shells create a process group per job. The PTY session ID
// remains common to those groups even after the leader exits.
func shellCleanup(leader int, killGroup func()) func() {
	return func() {
		signalJobs(leader, syscall.SIGHUP)
		_ = syscall.Kill(-leader, syscall.SIGHUP)
		time.Sleep(50 * time.Millisecond)
		killGroup()
		signalJobs(leader, syscall.SIGKILL)
	}
}

func signalJobs(leader int, signal syscall.Signal) {
	entries, err := os.ReadDir("/proc")
	var names []string
	if runtime.GOOS == "linux" && err == nil {
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
	} else {
		output, _ := exec.Command("/bin/ps", "-axo", "pid=").Output()
		names = strings.Fields(string(output))
	}
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 || pid == leader {
			continue
		}
		if sid, err := unix.Getsid(pid); err == nil && sid == leader {
			_ = syscall.Kill(pid, signal)
		}
	}
}

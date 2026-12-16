//go:build !windows

package term

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestShellCloseStopsBackgroundJob(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-i")
	cmd.Dir = t.TempDir()
	shell, err := StartProcess(cmd, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()
	if _, err := shell.Write([]byte("set -m; (trap '' HUP; exec sleep 60) </dev/null >/dev/null 2>&1 & echo $! > job.pid\r")); err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		data, _ := os.ReadFile(filepath.Join(cmd.Dir, "job.pid"))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		if pid > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("background job did not start")
	}
	if group, err := syscall.Getpgid(pid); err != nil || group == cmd.Process.Pid {
		t.Fatalf("expected separate job group, got %d: %v", group, err)
	}
	shell.Close()
	shell.Wait()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		state, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("background job survived shell close")
}

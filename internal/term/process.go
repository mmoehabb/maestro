package term

import (
	"context"
	"io"
	"os/exec"
	"sync"

	"github.com/charmbracelet/x/xpty"
)

func startProcess(cmd *exec.Cmd, cols, rows int) (xpty.Pty, io.ReadWriteCloser, func(), error) {
	pt, err := xpty.NewPty(cols, rows)
	if err != nil {
		return nil, nil, nil, err
	}
	prepareProcess(cmd)
	if err := pt.Start(cmd); err != nil {
		_ = pt.Close()
		return nil, nil, nil, err
	}
	kill, err := ownProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = xpty.WaitProcess(context.Background(), cmd)
		_ = pt.Close()
		return nil, nil, nil, err
	}
	closeSlave(pt)
	transport, err := paneTransport(pt)
	if err != nil {
		kill()
		_ = xpty.WaitProcess(context.Background(), cmd)
		_ = pt.Close()
		return nil, nil, nil, err
	}
	return pt, transport, kill, nil
}

// Process exposes a child PTY for clients that perform terminal emulation.
type Process struct {
	pid       int
	pty       xpty.Pty
	transport io.ReadWriteCloser
	kill      func()
	done      chan struct{}
	exitCode  int
	mu        sync.Mutex
	closed    bool
}

func StartProcess(cmd *exec.Cmd, cols, rows int) (*Process, error) {
	pt, transport, kill, err := startProcess(cmd, cols, rows)
	if err != nil {
		return nil, err
	}
	p := &Process{pid: cmd.Process.Pid, pty: pt, transport: transport, kill: shellCleanup(cmd.Process.Pid, kill), done: make(chan struct{}), exitCode: -1}
	go func() {
		_ = xpty.WaitProcess(context.Background(), cmd)
		if cmd.ProcessState != nil {
			p.exitCode = cmd.ProcessState.ExitCode()
		}
		close(p.done)
	}()
	return p, nil
}

func (p *Process) Read(data []byte) (int, error)  { return p.transport.Read(data) }
func (p *Process) Write(data []byte) (int, error) { return p.transport.Write(data) }
func (p *Process) Done() <-chan struct{}          { return p.done }

func (p *Process) Wait() int {
	<-p.done
	return p.exitCode
}

func (p *Process) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return io.ErrClosedPipe
	}
	return p.pty.Resize(cols, rows)
}

func (p *Process) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	p.kill()
	_ = p.transport.Close()
	_ = p.pty.Close()
}

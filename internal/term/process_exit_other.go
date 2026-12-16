//go:build !darwin

package term

func (*Process) Exiting() bool { return false }

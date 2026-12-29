//go:build !windows

package commands

import (
	"context"
	"os/exec"
	"syscall"
)

func hookCommand(ctx context.Context, line string) *exec.Cmd {
	return exec.CommandContext(ctx, "/bin/sh", "-ec", line)
}

func isolateTool(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

func joinToolJob() error { return nil }

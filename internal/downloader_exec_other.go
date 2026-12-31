//go:build !darwin && !linux

package internal

import (
	"context"
	"os/exec"
	"time"
)

func newDownloadCommand(ctx context.Context, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func downloadFreeBytes(_ string) (uint64, bool) { return 0, false }

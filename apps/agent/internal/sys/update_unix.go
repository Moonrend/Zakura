//go:build !windows

package sys

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func restartSelf(bin, _ string) error {
	if menuBundle(bin) != "" && os.Getppid() == 1 {
		// Verify that macOS can launch the new image before leaving the old
		// process. Failure here still lets the updater swap the backup back.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, bin, "-h").Run(); err != nil {
			return err
		}
		return RestartMacApp()
	}
	// Foreground and headless agents keep their PID and service supervision.
	return syscall.Exec(bin, os.Args, os.Environ())
}

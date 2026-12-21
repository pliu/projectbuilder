// Package subprocess manages the lifetime of agent turns and verification checks.
package subprocess

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"syscall"

	"github.com/google/uuid"
)

// Run runs a command created with CommandContext. The caller chooses the
// cancellation signal and how long to drain inherited pipes via WaitDelay.
func Run(ctx context.Context, cmd *exec.Cmd, signal syscall.Signal) error {
	found := search{marker: marker(cmd.Dir) + uuid.NewString()}
	cmd.Env = append(cmd.Environ(), found.marker)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	cmd.Cancel = func() error {
		// Afterwards, it is unknown whose children the commands of the agent were.
		found.look(processes())
		return syscall.Kill(-cmd.Process.Pid, signal)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	found.add(cmd.Process.Pid)
	watching, stopWatching := context.WithCancel(context.Background())
	var watch sync.WaitGroup
	watch.Go(func() { found.watch(watching) })
	err := cmd.Wait()
	stopWatching()
	watch.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // also if processes can't be listed
	found.stop()

	// Only descendants held the pipes open. The shell itself succeeded.
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		return nil
	}
	return err
}

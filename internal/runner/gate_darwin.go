//go:build darwin

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

func (g *launchGate) authorize(ctx context.Context, child *os.Process) error {
	budget, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := g.prepare(budget); err != nil {
		return fmt.Errorf("cannot prepare exec gate: %w", err)
	}
	return g.releaseAndConfirm(budget, child)
}

func (g *launchGate) releaseAndConfirm(ctx context.Context, child *os.Process) error {
	// taskpolicy has already exec'd the gate. Arm the watch while it is
	// waiting for release, so the next exec belongs to the target alone.
	queue, err := syscall.Kqueue()
	if err != nil {
		return fmt.Errorf("cannot create exec watch: %w", err)
	}
	defer syscall.Close(queue)
	syscall.CloseOnExec(queue)
	change := syscall.Kevent_t{
		Ident: uint64(child.Pid), Filter: syscall.EVFILT_PROC, Flags: syscall.EV_ADD,
		Fflags: syscall.NOTE_EXEC | syscall.NOTE_EXIT,
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err = syscall.Kevent(queue, []syscall.Kevent_t{change}, nil, nil)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("cannot watch exec gate: %w", err)
	}

	// Closing the pipes can no longer revoke a queued release byte. Until
	// handoff we own the unreaped child exclusively, including a stopped gate.
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		child.Kill()
		g.close()
	})
	if err = g.sendRelease(ctx); err == nil {
		err = g.waitExec(ctx, queue)
	}
	if !stop() {
		<-stopped
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A background engine can resume after the deadline before its Go
	// timer has run. The child enforces the same cutoff independently.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return err
}

func (g *launchGate) waitExec(ctx context.Context, queue int) error {
	deadline, _ := ctx.Deadline()
	var events [1]syscall.Kevent_t
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return context.DeadlineExceeded
		}
		timeout := syscall.NsecToTimespec(remaining.Nanoseconds())
		n, err := syscall.Kevent(queue, nil, events[:], &timeout)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return fmt.Errorf("cannot confirm gated exec: %w", err)
		}
		if n == 0 {
			return context.DeadlineExceeded
		}
		event := events[0]
		if event.Flags&syscall.EV_ERROR != 0 {
			return fmt.Errorf("exec watch failed: %w", syscall.Errno(event.Data))
		}
		// A short command may exec and exit before we consume the event.
		if event.Fflags&syscall.NOTE_EXEC != 0 {
			return nil
		}
		if event.Fflags&syscall.NOTE_EXIT != 0 {
			// FD 4 carries errno on exec failure. EOF also happens on
			// abnormal gate death and is never evidence of a successful exec.
			var result [1]byte
			if _, err := io.ReadFull(g.status, result[:]); errors.Is(err, io.EOF) {
				return errors.New("exec gate exited before executing target")
			} else if err != nil {
				return fmt.Errorf("cannot read exec gate failure: %w", err)
			}
			return fmt.Errorf("cannot execute gated service: %w", syscall.Errno(result[0]))
		}
	}
}

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

const (
	execGateMode      = "__engine_exec_gate"
	gateRelease  byte = 1
)

type launchGate struct {
	release *os.File // parent writes to FD 3
	status  *os.File // parent reads from FD 4 on macOS
	target  *exec.Cmd
}

func gateCommand(self string, target *exec.Cmd) (*exec.Cmd, *launchGate, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	g := &launchGate{release: write, target: target}
	if runtime.GOOS != "darwin" {
		cmd := exec.Command(self, append([]string{execGateMode, target.Path}, target.Args...)...)
		cmd.Dir, cmd.Env, cmd.ExtraFiles = target.Dir, target.Env, []*os.File{read}
		return cmd, g, nil
	}

	status, report, err := os.Pipe()
	if err != nil {
		read.Close()
		write.Close()
		return nil, nil, err
	}
	g.status = status
	// taskpolicy uses SETEXEC, preserving the launch PID and group. Pass no
	// project data through this protected executable (DYLD_* can be stripped).
	// A pre-v2 gate rejects this two-argument invocation before reading FD 3.
	cmd := exec.Command("/usr/sbin/taskpolicy", "-a", self, execGateMode, gateV2)
	cmd.Dir, cmd.Env, cmd.ExtraFiles = target.Dir, []string{}, []*os.File{read, report}
	return cmd, g, nil
}

func (g *launchGate) close() {
	g.release.Close()
	if g.status != nil {
		g.status.Close()
	}
}

// Only called after the launch identity is durable. This is the last byte
// sent to the child, including for the original single-pipe protocol.
func (g *launchGate) sendRelease(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := g.release.Write([]byte{gateRelease}); err != nil {
		return fmt.Errorf("cannot release exec gate: %w", err)
	}
	g.release.Close()
	return nil
}

// The same budget covers both the handshake and the subsequent exec.
func (g *launchGate) prepare(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, g.close)
	defer stop()
	deadline, _ := ctx.Deadline()
	err := g.transfer(deadline)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (g *launchGate) transfer(deadline time.Time) error {
	var hello [len(gateV2)]byte
	if _, err := io.ReadFull(g.status, hello[:]); err != nil {
		return fmt.Errorf("exec gate unavailable or incompatible: %w", err)
	}
	if string(hello[:]) != gateV2 {
		return errors.New("incompatible exec gate version")
	}
	if err := writeGateCommand(g.release, g.target, deadline); err != nil {
		return err
	}
	return readGateByte(g.status, gateReady)
}

func readGateByte(r io.Reader, want byte) error {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return err
	}
	if b[0] != want {
		return errors.New("invalid exec gate response")
	}
	return nil
}

// RunExecGate handles the internal child mode before normal CLI setup. Existing
// engines may re-exec an updated app, so keep their raw argv/env protocol intact.
func RunExecGate(args []string) (handled bool, code int) {
	if len(args) == 0 || args[0] != execGateMode {
		return false, 0
	}
	if len(args) < 3 {
		if runtime.GOOS == "darwin" && len(args) == 2 && args[1] == gateV2 {
			return true, runGateV2()
		}
		return true, 125
	}
	gate := os.NewFile(3, "engine-exec-release")
	if gate == nil {
		return true, 125
	}
	err := readGateByte(gate, gateRelease)
	gate.Close()
	if err != nil {
		return true, 125
	}
	if err := syscall.Exec(args[1], args[2:], os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "cannot execute gated service:", err)
		return true, 126
	}
	return true, 0
}

//go:build darwin

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
)

func TestLegacyEngineCanReleaseUpdatedGateWithRawEnvironment(t *testing.T) {
	// Reproduce the exact argv, FD 3 and raw environment sent by 0.10.4.
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "__engine_exec_gate", "/bin/sh", "sh", "-c",
		`printf '%s|%s|%s' "$PATH" "$APP_MODE" "$SH_GATE_APP_MODE"`)
	cmd.Env = []string{"PATH=/project/bin", "APP_MODE=expected", "SH_GATE_APP_MODE=user-value"}
	cmd.ExtraFiles = []*os.File{read}
	if _, err := write.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	write.Close()
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "/project/bin|expected|user-value" {
		t.Fatalf("legacy exec: %v %q", err, out)
	}
}

func TestDarwinGateNeedsExplicitReleaseAfterTransfer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		release []byte
	}{
		{"EOF", nil},
		{"invalid", []byte{0}},
		{"expired", []byte{gateRelease}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "must-not-exist")
			cmd, g, err := gateCommand(os.Args[0], exec.Command("/usr/bin/touch", marker))
			if err != nil {
				t.Fatal(err)
			}
			defer g.close()
			err = cmd.Start()
			for _, file := range cmd.ExtraFiles {
				file.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// Simulate an engine that cannot run its own cancellation callback
			// while the gate receives a release after the task deadline.
			if tc.name == "expired" {
				err = g.transfer(time.Now().Add(-time.Second))
			} else {
				err = g.prepare(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.release.Write(tc.release); err != nil {
				t.Fatal(err)
			}
			wantExit := 125
			if tc.name == "expired" {
				if err := readGateByte(g.status, byte(syscall.ETIMEDOUT)); err != nil {
					t.Fatalf("expired gate did not report timeout: %v", err)
				}
				wantExit = 126
			}
			g.close()
			var exit *exec.ExitError
			if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != wantExit {
				t.Fatalf("gate exit: %v", err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("target ran without release: %v", err)
			}
		})
	}
}

// Invoked only by a temporary copy in TestDarwinManagedStartRequiresLiveGate.
// It implements the wire protocol through release, but never execs a target.
func TestDarwinGatePeer(t *testing.T) {
	mode := os.Getenv("SH_TEST_GATE_PEER")
	if mode == "" {
		return
	}
	input := os.NewFile(3, "gate-input")
	report := os.NewFile(4, "gate-report")
	if _, err := report.WriteString(gateV2); err != nil {
		t.Fatal(err)
	}
	req, err := readGateCommand(input)
	if err != nil || req.deadline.IsZero() {
		t.Fatalf("gate request missing or unbounded: %v", err)
	}
	if _, err := report.Write([]byte{gateReady}); err != nil {
		t.Fatal(err)
	}
	if err := readGateByte(input, gateRelease); err != nil {
		t.Fatal(err)
	}
	fmt.Println("release received")
	switch mode {
	case "exit":
		return
	case "killed":
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
	case "cancel", "timeout":
		// Only a signal can stop this waiter. Closing the pipe is too late.
		time.Sleep(15 * time.Second)
	}
	t.Fatalf("unexpected gate continuation: %s", mode)
}

func TestDarwinManagedStartRequiresLiveGate(t *testing.T) {
	// Only move a temporary copy of the test executable, never the original.
	if os.Getenv("SH_TEST_MOVED_GATE") == "" {
		dir := t.TempDir()
		copyPath := filepath.Join(dir, "engine")
		data, err := os.ReadFile(os.Args[0])
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(copyPath, data, 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, copyPath, "-test.run=^TestDarwinManagedStartRequiresLiveGate$")
		cmd.Env = append(os.Environ(), "SH_TEST_MOVED_GATE="+copyPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("moved engine: %v\n%s", err, out)
		}
		return
	}

	self, err := os.Executable()
	if err != nil || self != os.Getenv("SH_TEST_MOVED_GATE") {
		t.Fatalf("unexpected fixture executable: %q %v", self, err)
	}
	if err := os.Rename(self, self+".moved"); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "must-not-exist")
	for _, mode := range []string{"missing", "exits without handshake", "exit", "killed", "cancel", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			afterRelease := mode != "missing" && mode != "exits without handshake"
			if mode != "missing" {
				script := "#!/bin/sh\nexit 0\n"
				if afterRelease {
					script = "#!/bin/sh\nexport SH_TEST_GATE_PEER=" + mode + "\nexec \"$0.moved\" -test.run='^TestDarwinGatePeer$'\n"
				}
				if err := os.WriteFile(self, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			budget := 5 * time.Second
			if mode == "timeout" {
				budget = time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()
			released := make(chan struct{}, 1)
			j := &memoryJournal{}
			start := time.Now()
			h, err := NewManaged(process.NewReader(), j).Start(ctx, model.Service{Command: []string{"/usr/bin/touch", marker}}, func(stream, line string) {
				if stream == "stdout" && line == "release received" {
					released <- struct{}{}
					if mode == "cancel" {
						cancel()
					}
				}
			})
			if h != nil || err == nil {
				t.Fatalf("unavailable gate reported success: %v %v", h, err)
			}
			if afterRelease && len(released) != 1 {
				t.Fatalf("gate failed before release: %v", err)
			}
			switch mode {
			case "exit", "killed":
				if !strings.Contains(err.Error(), "exited before executing target") {
					t.Fatalf("unexpected gate error: %v", err)
				}
			case "cancel", "timeout":
				want := context.Canceled
				if mode == "timeout" {
					want = context.DeadlineExceeded
				}
				if !errors.Is(err, want) || time.Since(start) > 3*time.Second {
					t.Fatalf("gate ignored %v: %v after %s", want, err, time.Since(start))
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("target unexpectedly executed: %v", err)
			}
			if !slices.Equal(j.finishes, []bool{true}) || len(j.identities) != 0 {
				t.Fatalf("unfinished launch: %+v", j.events)
			}
		})
	}
}

func TestDarwinGateRecognizesImmediateTargetExit(t *testing.T) {
	for _, code := range []int{0, 125, 126} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			j := &memoryJournal{}
			h, err := NewManaged(process.NewReader(), j).Start(ctx, model.Service{
				Command: []string{"/bin/sh", "-c", fmt.Sprintf("exit %d", code)},
			}, nil)
			if err != nil {
				t.Fatalf("successful exec mistaken for gate failure: %v", err)
			}
			select {
			case result := <-h.Done():
				if result.Code != code || !slices.Equal(j.finishes, []bool{true}) {
					t.Fatalf("target exit: %+v, journal: %v", result, j.events)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}

func TestDarwinManagedStartReportsTargetExecError(t *testing.T) {
	script := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(script, []byte("#!/nonexistent-stackharbor-interpreter\n"), 0700); err != nil {
		t.Fatal(err)
	}
	j := &memoryJournal{}
	h, err := NewManaged(process.NewReader(), j).Start(t.Context(), model.Service{Command: []string{script}}, nil)
	if h != nil || !errors.Is(err, syscall.ENOENT) || !slices.Equal(j.finishes, []bool{true}) {
		t.Fatalf("exec error: handle=%v err=%v journal=%v", h, err, j.events)
	}
}

func TestDarwinManagedLargeFrozenEnvironment(t *testing.T) {
	limit, err := syscall.SysctlUint32("kern.argmax")
	if err != nil {
		t.Fatal(err)
	}
	// 4,000 entries of 250 bytes on systems with a 1 MiB exec limit.
	// The target fits including pointers, but adding 8 bytes per key does not.
	count := min(4000, int(limit)*4000/(1<<20))
	env := make(map[string]string, count)
	for i := range count {
		env[fmt.Sprintf("V%05d", i)] = strings.Repeat("v", 242)
	}
	check := fmt.Sprintf(`[ "$V00000" = "$V%05d" ] && [ -n "$V00000" ]`, count-1)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	h, err := NewManaged(process.NewReader(), &memoryJournal{}).Start(ctx, model.Service{
		Command: []string{"/bin/sh", "-c", check}, EnvFrozen: true, Env: env,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-h.Done():
		if result.Code != 0 || result.Err != nil {
			t.Fatalf("large environment: %+v", result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

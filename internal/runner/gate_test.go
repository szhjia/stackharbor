package runner

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGateCommandUsesVersionedPrivateTransportOnlyOnDarwin(t *testing.T) {
	const self = "/app bundle/stackharbor"
	target := &exec.Cmd{
		Dir: "/workspace", Path: "/workspace/bin/tool",
		Args: []string{"tool", "-a", "", "two words", "$(false)"},
		Env:  []string{"PATH=bin", "DYLD_LIBRARY_PATH=lib", "SH_GATE_PATH=other", "EMPTY="},
	}
	cmd, gate, err := gateCommand(self, target)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.close()
	for _, file := range cmd.ExtraFiles {
		defer file.Close()
	}
	want := append([]string{self, execGateMode, target.Path}, target.Args...)
	wantEnv, files := target.Env, 1
	if runtime.GOOS == "darwin" {
		// v1 rejects fewer than three arguments including its mode.
		want = []string{"/usr/sbin/taskpolicy", "-a", self, execGateMode, "v2"}
		wantEnv, files = []string{}, 2
	}
	if cmd.Path != want[0] || !slices.Equal(cmd.Args, want) || cmd.Dir != target.Dir {
		t.Fatalf("gate executable %q argv %q cwd %q", cmd.Path, cmd.Args, cmd.Dir)
	}
	if cmd.Env == nil || !slices.Equal(cmd.Env, wantEnv) || len(cmd.ExtraFiles) != files {
		t.Fatalf("unexpected gate environment %q or descriptor count %d", cmd.Env, len(cmd.ExtraFiles))
	}
}

func TestGateFramePreservesRawExecData(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"empty", []string{}},
		{"frozen", []string{"PATH=.", "SH_GATE_PATH=other", "DYLD_LIBRARY_PATH=lib", "EMPTY=", "VALUE=a=b\nc", "BYTES=\xff"}},
		{"large", []string{"DATA=" + strings.Repeat("v", 1_000_000)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &exec.Cmd{Path: "/dir/tool", Args: []string{"alias", "-a", "", "\xff", "a b", ""}, Env: tc.env}
			var buf bytes.Buffer
			deadline := time.Now().Add(3 * time.Second)
			if err := writeGateCommand(&buf, cmd, deadline); err != nil {
				t.Fatal(err)
			}
			buf.WriteByte(gateRelease)
			got, err := readGateCommand(&buf)
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != cmd.Path || !slices.Equal(got.Args, cmd.Args) || got.Env == nil || !slices.Equal(got.Env, cmd.Env) {
				t.Fatal("command changed during transfer")
			}
			if !got.deadline.Equal(deadline) {
				t.Fatalf("deadline changed during transfer: %s != %s", got.deadline, deadline)
			}
			if err := readGateByte(&buf, gateRelease); err != nil {
				t.Fatalf("frame consumed the authorization byte: %v", err)
			}
		})
	}
}

func TestGateAcceptsOriginalV2FrameWithoutDeadline(t *testing.T) {
	const data = "/tool\x00alias\x00\x00ENV=unchanged"
	var frame bytes.Buffer
	if err := binary.Write(&frame, binary.BigEndian, [2]uint32{uint32(len(data)), 2}); err != nil {
		t.Fatal(err)
	}
	frame.WriteString(data)
	frame.WriteByte(gateRelease)
	req, err := readGateCommand(&frame)
	if err != nil {
		t.Fatal(err)
	}
	if !req.deadline.IsZero() || req.Path != "/tool" || !slices.Equal(req.Args, []string{"alias", ""}) || !slices.Equal(req.Env, []string{"ENV=unchanged"}) {
		t.Fatalf("old frame changed: %+v", req)
	}
	if err := readGateByte(&frame, gateRelease); err != nil {
		t.Fatalf("old release byte lost: %v", err)
	}
}

func TestExpiredGateRequestDoesNotAttemptExec(t *testing.T) {
	r := gateRequest{Path: "/missing-stackharbor-test-target", Args: []string{"missing"}, deadline: time.Now().Add(-time.Second)}
	if err := r.exec(); !errors.Is(err, syscall.ETIMEDOUT) {
		t.Fatalf("expected expiry before system exec, got %v", err)
	}
}

func TestGateRejectsInvalidFrames(t *testing.T) {
	for _, tc := range []struct {
		name       string
		size, argc uint32
		data       string
	}{
		{"oversize", maxGatePayload + 1, 1, ""},
		{"truncated", 8, 1, "a\x00b"},
		{"missing argv", 3, 0, "a\x00b"},
		{"wrong count", 3, 2, "a\x00b"},
		{"empty target", 3, 1, "\x00ab"},
		{"short deadline", 7, gateHasDeadline | 1, "abcdefg"},
		{"deadline without argv", 11, gateHasDeadline, "12345678a\x00b"},
		{"deadline with wrong count", 11, gateHasDeadline | 2, "12345678a\x00b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := binary.Write(&buf, binary.BigEndian, [2]uint32{tc.size, tc.argc}); err != nil {
				t.Fatal(err)
			}
			buf.WriteString(tc.data)
			if _, err := readGateCommand(&buf); err == nil {
				t.Fatal("accepted invalid launch frame")
			}
		})
	}
	if err := writeGateCommand(io.Discard, &exec.Cmd{Path: "/tool", Args: []string{"tool", "a\x00b"}}, time.Time{}); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("embedded NUL changed argument boundaries: %v", err)
	}
}

func TestGateRequiresCompatibleHandshakeBeforeSendingProjectData(t *testing.T) {
	for _, tc := range []struct {
		name, hello string
	}{
		{"launcher exited", ""},
		{"truncated", "v"},
		{"incompatible", "v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			status, report, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer status.Close()
			if _, err := io.WriteString(report, tc.hello); err != nil {
				t.Fatal(err)
			}
			report.Close()
			g := launchGate{release: w, status: status, target: &exec.Cmd{Path: "/tool", Args: []string{"tool"}, Env: []string{"VALUE=private"}}}
			if err := g.prepare(t.Context()); err == nil {
				t.Fatal("incompatible gate authorized")
			}
			w.Close()
			if data, err := io.ReadAll(r); err != nil || len(data) != 0 {
				t.Fatalf("sent %d bytes before handshake: %v", len(data), err)
			}
		})
	}
}

func TestGateCancellationInterruptsBlockedTransfer(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	status, report, err := os.Pipe()
	if err != nil {
		w.Close()
		t.Fatal(err)
	}
	defer report.Close()
	g := launchGate{release: w, status: status, target: &exec.Cmd{Path: "/tool", Args: []string{"tool"}, Env: []string{"DATA=" + strings.Repeat("v", 1_000_000)}}}
	defer g.close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- g.prepare(ctx) }()
	if _, err := io.WriteString(report, gateV2); err != nil {
		t.Fatal(err)
	}
	if err := r.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(r, make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gate transfer ignored cancellation")
	}
}

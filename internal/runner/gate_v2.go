package runner

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	gateV2         = "v2"
	gateReady byte = 2
	// Bound allocations before decoding untrusted lengths. This exceeds
	// Darwin's exec limit, which still applies to the final command.
	maxGatePayload = 4 << 20
	// argc cannot reach this bit within maxGatePayload. Older v2 readers
	// reject such a count before acknowledging the frame.
	gateHasDeadline uint32 = 1 << 31
)

type gateRequest struct {
	Path     string
	Args     []string
	Env      []string
	deadline time.Time
}

// The frame contains the resolved target, argv and environment, separated
// by NUL. argc keeps empty arguments distinct from an empty environment.
// Unlike JSON strings this preserves non-UTF-8 bytes verbatim.
func writeGateCommand(w io.Writer, cmd *exec.Cmd, deadline time.Time) error {
	fields := append([]string{cmd.Path}, cmd.Args...)
	fields = append(fields, cmd.Env...)
	size := len(fields) - 1
	for _, field := range fields {
		if strings.IndexByte(field, 0) >= 0 {
			return syscall.EINVAL
		}
		size += len(field)
	}
	argc := uint32(len(cmd.Args))
	if !deadline.IsZero() {
		argc |= gateHasDeadline
		size += 8
	}
	if size > maxGatePayload {
		return syscall.E2BIG
	}
	header := [2]uint32{uint32(size), argc}
	if err := binary.Write(w, binary.BigEndian, header); err != nil {
		return err
	}
	if !deadline.IsZero() {
		if err := binary.Write(w, binary.BigEndian, deadline.UnixNano()); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, strings.Join(fields, "\x00"))
	return err
}

func readGateCommand(r io.Reader) (*gateRequest, error) {
	var header [2]uint32
	if err := binary.Read(r, binary.BigEndian, &header); err != nil {
		return nil, err
	}
	size, argc := header[0], header[1]&^gateHasDeadline
	hasDeadline := header[1]&gateHasDeadline != 0
	if size > maxGatePayload || argc == 0 || argc >= size || (hasDeadline && size <= 8) {
		return nil, errors.New("invalid exec gate header")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	var deadline time.Time
	if hasDeadline {
		deadline = time.Unix(0, int64(binary.BigEndian.Uint64(data[:8])))
		data = data[8:]
	}
	fields := strings.Split(string(data), "\x00")
	if len(fields) <= int(argc) || fields[0] == "" || fields[1] == "" {
		return nil, errors.New("invalid exec gate command")
	}
	return &gateRequest{Path: fields[0], Args: fields[1 : 1+argc], Env: fields[1+argc:], deadline: deadline}, nil
}

// The engine may itself be descheduled after writing the release byte. A
// resumed gate must not run an expired command even before its parent wakes.
func (r *gateRequest) exec() error {
	if !r.deadline.IsZero() && !time.Now().Before(r.deadline) {
		return syscall.ETIMEDOUT
	}
	return syscall.Exec(r.Path, r.Args, r.Env)
}

func runGateV2() int {
	input := os.NewFile(3, "engine-exec-release")
	report := os.NewFile(4, "engine-exec-status")
	if input == nil || report == nil {
		return 125
	}
	defer input.Close()
	defer report.Close()
	syscall.CloseOnExec(4)
	if _, err := io.WriteString(report, gateV2); err != nil {
		return 125
	}
	cmd, err := readGateCommand(input)
	if err != nil {
		return 125
	}
	if _, err := report.Write([]byte{gateReady}); err != nil || readGateByte(input, gateRelease) != nil {
		return 125
	}
	input.Close()
	if err := cmd.exec(); err != nil {
		errno, ok := err.(syscall.Errno)
		if !ok {
			errno = syscall.EIO
		}
		report.Write([]byte{byte(errno)})
		fmt.Fprintln(os.Stderr, "cannot execute gated service:", err)
		return 126
	}
	return 0
}

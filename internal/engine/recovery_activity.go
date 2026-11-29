package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/szhjia/stackharbor/internal/config"
)

type recoveryActivity struct {
	paths       map[int32][]string
	commands    map[int32]string
	ports       map[int]bool
	processRead bool
	portRead    bool
}

func readRecoveryActivity(ctx context.Context, checkPorts bool) recoveryActivity {
	activity := recoveryActivity{paths: map[int32][]string{}, commands: map[int32]string{}, ports: map[int]bool{}}
	self := int32(os.Getpid())
	cmd := exec.CommandContext(ctx, "/bin/ps", "-ww", "-axo", "pid=,command=")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if out, err := cmd.Output(); err == nil {
		for _, row := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			id, command, ok := strings.Cut(strings.TrimLeft(row, " \t"), " ")
			pid, err := strconv.ParseInt(id, 10, 32)
			if !ok || err != nil || pid <= 0 {
				continue
			}
			activity.commands[int32(pid)] = strings.TrimSpace(command)
		}
	}
	if out, err := recoveryLsof(ctx, "-a", "-u", strconv.Itoa(os.Geteuid()), "-d", "cwd,txt"); err == nil {
		activity.processRead = parseActivityFields(out, func(pid int32, fd, path string) bool {
			if (fd == "cwd" || fd == "txt") && filepath.IsAbs(path) {
				activity.paths[pid] = append(activity.paths[pid], path)
			}
			return true
		}) && len(activity.paths[self]) != 0 && activity.commands[self] != ""
	}
	if checkPorts {
		activity.portRead = activity.readPorts(ctx, false) && activity.readPorts(ctx, true)
	}
	return activity
}

func recoveryLsof(ctx context.Context, args ...string) (string, error) {
	program := "lsof"
	if runtime.GOOS == "darwin" {
		program = "/usr/sbin/lsof"
	}
	cmd := exec.CommandContext(ctx, program, append([]string{"-nP", "-F0pfn"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	// lsof returns 1 with an empty diagnostic when a selection has no matches.
	if ctx.Err() != nil || stderr.Len() != 0 || (err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1)) {
		return "", fmt.Errorf("local process or listener inspection failed")
	}
	return string(out), nil
}

func parseActivityFields(out string, visit func(pid int32, fd, name string) bool) bool {
	var pid int32
	fd := ""
	for _, field := range strings.Split(out, "\x00") {
		field = strings.TrimLeft(field, "\n")
		if field == "" {
			continue
		}
		switch field[0] {
		case 'p':
			value, err := strconv.ParseInt(field[1:], 10, 32)
			if err != nil || value <= 0 {
				return false
			}
			pid, fd = int32(value), ""
		case 'f':
			fd = field[1:]
		case 'n':
			if pid == 0 || fd == "" || !visit(pid, fd, field[1:]) {
				return false
			}
		}
	}
	return true
}

func (a recoveryActivity) readPorts(ctx context.Context, udp bool) bool {
	args := []string{"-iTCP", "-sTCP:LISTEN"}
	if udp {
		args = []string{"-iUDP"}
	}
	out, err := recoveryLsof(ctx, args...)
	if err != nil {
		return false
	}
	return parseActivityFields(out, func(_ int32, _, name string) bool {
		local, _, _ := strings.Cut(name, "->")
		// An unbound UDP socket appears as *:* and occupies no numbered port.
		if udp && local == "*:*" {
			return true
		}
		i := strings.LastIndexByte(local, ':')
		if i == -1 {
			return false
		}
		port, err := strconv.Atoi(strings.TrimSuffix(local[i+1:], " (LISTEN)"))
		if err != nil || port <= 0 || port > 65535 {
			return false
		}
		a.ports[port] = true
		return true
	})
}

func (a recoveryActivity) findings(scope *recoveryScope) []RecoveryFinding {
	var findings []RecoveryFinding
	pid := int32(0)
	mark := func(candidate int32) {
		if candidate != int32(os.Getpid()) && (pid == 0 || candidate < pid) {
			pid = candidate
		}
	}
	for candidate, paths := range a.paths {
		for _, directory := range scope.Directories {
			for _, path := range paths {
				if config.Within(directory, path) {
					mark(candidate)
				}
			}
		}
	}
	for candidate, command := range a.commands {
		for _, path := range scope.Directories {
			if strings.Contains(command, path) {
				mark(candidate)
			}
		}
	}
	if pid != 0 {
		findings = append(findings, RecoveryFinding{Code: "workspace_process_present", PID: pid})
	}
	if !a.processRead {
		findings = append(findings, RecoveryFinding{Code: "process_scan_unavailable"})
	}
	for _, port := range scope.Ports {
		if port <= 0 || port > 65535 || !a.portRead {
			findings = append(findings, RecoveryFinding{Code: "port_scan_unavailable"})
			break
		}
		if a.ports[port] {
			findings = append(findings, RecoveryFinding{Code: "port_in_use", Port: port})
			break
		}
	}
	return findings
}

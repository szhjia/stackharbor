package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/szhjia/stackharbor/internal/config"
)

type recoveryActivity struct {
	executable  string
	cwd         map[int32]string
	paths       map[int32][]string
	commands    map[int32]string
	ports       map[int]bool
	processRead bool
	portRead    bool
}

func readRecoveryActivity(ctx context.Context, checkPorts bool) recoveryActivity {
	activity := recoveryActivity{cwd: map[int32]string{}, paths: map[int32][]string{}, commands: map[int32]string{}, ports: map[int]bool{}}
	if executable, err := os.Executable(); err == nil {
		// Darwin lsof reports the resolved path even when the binary was
		// invoked through a link such as /var -> /private/var.
		activity.executable, _ = filepath.EvalSymlinks(executable)
	}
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
			if fd == "cwd" && filepath.IsAbs(path) {
				activity.cwd[pid] = path
			}
			if fd == "txt" && filepath.IsAbs(path) {
				activity.paths[pid] = append(activity.paths[pid], path)
			}
			return true
		}) && (activity.cwd[self] != "" || len(activity.paths[self]) != 0) && activity.commands[self] != ""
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

// The client opening this workspace can be present in the startup snapshot.
// Only discount an exact root selector on our own executable. A process name
// or a similarly named flag on a different program is not sufficient proof.
func (a recoveryActivity) workspaceCommand(pid int32, command, root string) string {
	if a.executable == "" || !slices.Contains(a.paths[pid], a.executable) {
		return command
	}
	for _, flag := range []string{" --root ", " --root="} {
		before, after, ok := strings.Cut(command, flag+root)
		if ok && (after == "" || strings.HasPrefix(after, " ")) {
			return before + after
		}
	}
	return command
}

func (a recoveryActivity) findings(scope *recoveryScope) []RecoveryFinding {
	var findings []RecoveryFinding
	pid := int32(0)
	mark := func(candidate int32) {
		if candidate != int32(os.Getpid()) && (pid == 0 || candidate < pid) {
			pid = candidate
		}
	}
	for candidate, cwd := range a.cwd {
		// After reboot a terminal or editor can inherit the registration
		// root. Exclude only this exact cwd when no service ran there.
		// Executable paths, command lines and ports remain independent evidence.
		if scope.SubdirectoriesOnly && len(scope.Directories) > 1 && cwd == scope.Directories[0] {
			continue
		}
		for _, directory := range scope.Directories {
			if config.Within(directory, cwd) {
				mark(candidate)
				break
			}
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
		if len(scope.Directories) > 0 && strings.Contains(command, " --root") {
			command = a.workspaceCommand(candidate, command, scope.Directories[0])
		}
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

package observe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
)

type PortProbe interface {
	Observe(context.Context, []model.Port, []model.ProcessIdentity) []model.PortObservation
	CheckStart(context.Context, []model.Port) error
}

type portProbe struct{}

type listenerSnapshot struct {
	listeners map[int][]model.Listener
	known     bool
	reason    string
}

func NewPortProbe() PortProbe { return portProbe{} }
func parsePorts(b []byte) (map[int][]model.Listener, error) {
	out := map[int][]model.Listener{}
	var pid int32
	command := ""
	for _, line := range strings.Split(string(b), "\n") {
		if len(line) == 0 {
			continue
		}
		switch line[0] {
		case 'p':
			n, e := strconv.ParseInt(line[1:], 10, 32)
			if e != nil {
				return nil, e
			}
			pid = int32(n)
		case 'c':
			command = line[1:]
		case 'n':
			i := strings.LastIndex(line, ":")
			if i < 0 || pid == 0 {
				return nil, fmt.Errorf("malformed listener")
			}
			n, e := strconv.Atoi(strings.TrimSuffix(line[i+1:], " (LISTEN)"))
			if e != nil {
				return nil, e
			}
			out[n] = append(out[n], model.Listener{PID: pid, Command: command, Address: line[1:]})
		}
	}
	return out, nil
}
func (portProbe) Observe(ctx context.Context, declared []model.Port, owned []model.ProcessIdentity) []model.PortObservation {
	if len(declared) == 0 && len(owned) == 0 {
		return nil
	}
	return projectListeners(ctx, scanListeners(ctx, nil), process.NewReader(), declared, owned)
}

func (portProbe) observeDeclared(ctx context.Context, declared []model.Port, owned []model.ProcessIdentity) []model.PortObservation {
	if len(declared) == 0 {
		return nil
	}
	return projectListeners(ctx, scanListeners(ctx, declared), process.NewReader(), declared, owned)
}

// Conflict checks use a fresh scan even when the observer shares dashboard data.
func observeDeclaredPorts(ctx context.Context, probe PortProbe, declared []model.Port, owned []model.ProcessIdentity) []model.PortObservation {
	if len(declared) == 0 {
		return nil
	}
	if scoped, ok := probe.(interface {
		observeDeclared(context.Context, []model.Port, []model.ProcessIdentity) []model.PortObservation
	}); ok {
		return scoped.observeDeclared(ctx, declared, owned)
	}
	return probe.Observe(ctx, declared, owned)
}

func scanListeners(ctx context.Context, declared []model.Port) listenerSnapshot {
	// Full-system lsof scans on busy macOS hosts can exceed two seconds.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	selection := "-iTCP"
	if len(declared) > 0 {
		unique := make(map[int]struct{}, len(declared))
		for _, port := range declared {
			unique[port.Number] = struct{}{}
		}
		// lsof limits the number of network address selectors to 100.
		if len(unique) <= 100 {
			numbers := make([]int, 0, len(unique))
			for number := range unique {
				numbers = append(numbers, number)
			}
			sort.Ints(numbers)
			ports := make([]string, 0, len(numbers))
			for _, number := range numbers {
				ports = append(ports, strconv.Itoa(number))
			}
			selection += ":" + strings.Join(ports, ",")
		}
	}
	args := []string{"-nP", selection, "-sTCP:LISTEN", "-Fpcn"}
	if runtime.GOOS == "darwin" {
		// Numeric socket identity does not need filesystem path resolution.
		args = append(args, "-b", "-w")
	}
	data, err := exec.CommandContext(ctx, "lsof", args...).Output()
	if ctx.Err() != nil {
		return listenerSnapshot{reason: ctx.Err().Error()}
	}
	if err != nil {
		var exit *exec.ExitError
		// lsof reports exit 1 when no descriptors match the selector.
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(exit.Stderr) > 0 {
			return listenerSnapshot{reason: err.Error()}
		}
	}
	listeners, err := parsePorts(data)
	if err != nil {
		return listenerSnapshot{reason: err.Error()}
	}
	return listenerSnapshot{known: true, listeners: listeners}
}

func (p portProbe) CheckStart(ctx context.Context, ports []model.Port) error {
	for _, obs := range p.observeDeclared(ctx, ports, nil) {
		if obs.Status == "external" {
			return fmt.Errorf("Port %d is held by an external process; confirm release before starting", obs.Port)
		}
	}
	for _, p := range ports {
		for _, network := range []string{"tcp4", "tcp6"} {
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(p.Number))
			if network == "tcp6" {
				addr = net.JoinHostPort("::1", strconv.Itoa(p.Number))
			}
			cfg := net.ListenConfig{}
			l, e := cfg.Listen(ctx, network, addr)
			if e != nil {
				if network == "tcp6" && (errors.Is(e, syscall.EAFNOSUPPORT) || errors.Is(e, syscall.EADDRNOTAVAIL)) {
					continue
				}
				return fmt.Errorf("Port %d unavailable: %w", p.Number, e)
			}
			l.Close()
		}
	}
	return nil
}

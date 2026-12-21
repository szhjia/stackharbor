package engine

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
)

// RecoveryScope records the actual managed configuration before any operation
// can start. A later configuration or login environment cannot supply that proof.
type recoveryScope struct {
	BootID             string   `json:"boot_id"`
	Directories        []string `json:"directories"`
	SubdirectoriesOnly bool     `json:"subdirectories_only,omitempty"`
	Ports              []int    `json:"ports,omitempty"`
	Docker             bool     `json:"docker,omitempty"`
	Tasks              []string `json:"tasks,omitempty"`
	TaskWritesTracked  bool     `json:"task_writes_tracked,omitempty"`
}

type RecoveryCheck struct {
	State    string            `json:"state"`
	Findings []RecoveryFinding `json:"findings,omitempty"`
	done     chan struct{}
}

type RecoveryFinding struct {
	Code string `json:"code"`
	PID  int32  `json:"pid,omitempty"`
	Port int    `json:"port,omitempty"`
}

func captureRecoveryScope(w model.Workspace, bootID string) *recoveryScope {
	scope := &recoveryScope{BootID: bootID, Directories: []string{w.Root}, TaskWritesTracked: true}
	services := w.Services()
	// Directories always includes the registration root. Preserve whether it
	// was also a launch directory, which cannot be inferred from older records.
	scope.SubdirectoriesOnly = len(services) > 0
	for _, service := range services {
		if service.Cwd == "" || service.Cwd == w.Root {
			scope.SubdirectoriesOnly = false
		}
		if service.Cwd != "" && !slices.Contains(scope.Directories, service.Cwd) {
			scope.Directories = append(scope.Directories, service.Cwd)
		}
		for _, port := range service.Ports {
			scope.Ports = addRecoveryPort(scope.Ports, port.Number)
		}
		if service.Ready != nil {
			if port := localProbePort(service.Ready); port != 0 {
				scope.Ports = addRecoveryPort(scope.Ports, port)
			}
		}
		if service.Kind == "task" {
			scope.Tasks = append(scope.Tasks, string(service.ID))
		}
		scope.Docker = scope.Docker || service.Resource != nil || len(service.DockerDependsOn) != 0
	}
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		if _, err := os.Lstat(filepath.Join(w.Root, name)); !os.IsNotExist(err) {
			scope.Docker = true
			break
		}
	}
	return scope
}

func localProbePort(probe *model.ReadyProbe) int {
	host, port, err := net.SplitHostPort(probe.TCP)
	if probe.HTTP != "" {
		endpoint, parseErr := url.Parse(probe.HTTP)
		if parseErr != nil {
			return 0
		}
		host, port, err = endpoint.Hostname(), endpoint.Port(), nil
		if port == "" && endpoint.Scheme == "http" {
			port = "80"
		} else if port == "" && endpoint.Scheme == "https" {
			port = "443"
		}
	}
	if err != nil || !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
		return 0
	}
	number, _ := strconv.Atoi(port)
	return number
}

func addRecoveryPort(ports []int, port int) []int {
	if !slices.Contains(ports, port) {
		return append(ports, port)
	}
	return ports
}

type recoveryCandidate struct {
	key      string
	entry    *workspaceState
	snapshot workspaceState
}

func (s *Server) queueStartupRecovery() { s.queueRecovery("", "") }

// The HTTP retry shares the same worker and never submits a workspace operation.
func (s *Server) queueRecovery(namespace, root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	for key, entry := range s.state.entries {
		if !entry.RecoveryRequired || (root != "" && (entry.Record.Root != root || entry.Record.Namespace != namespace)) {
			continue
		}
		s.startRecoveryCheckLocked(key)
	}
}

func (s *Server) startRecoveryCheckLocked(key string) {
	if s.recoveryChecks == nil {
		s.recoveryChecks = make(map[string]RecoveryCheck)
	}
	if s.recoveryChecks[key].done == nil {
		s.recoveryChecks[key] = RecoveryCheck{State: "checking", done: make(chan struct{})}
	}
	if !s.recoveryWorker {
		s.recoveryWorker = true
		s.writes.Add(1)
		s.recoveryWG.Add(1)
		go s.runRecoveryChecks()
	}
}

func (s *Server) forgetRecoveryCheckLocked(key string) {
	if done := s.recoveryChecks[key].done; done != nil {
		close(done)
	}
	delete(s.recoveryChecks, key)
}

func (check RecoveryCheck) retryable() bool {
	if check.State != "blocked" || len(check.Findings) == 0 {
		return false
	}
	for _, finding := range check.Findings {
		switch finding.Code {
		case "inspection_unavailable", "process_scan_unavailable", "port_scan_unavailable":
		default:
			return false
		}
	}
	return true
}

func (check RecoveryCheck) conflict() error {
	message := "Workspace requires explicit recovery. No startup was replayed."
	for _, finding := range check.Findings {
		message += " " + finding.Code
		if finding.PID != 0 {
			message += fmt.Sprintf(" (PID %d)", finding.PID)
		}
		if finding.Port != 0 {
			message += fmt.Sprintf(" (port %d)", finding.Port)
		}
	}
	return &control.APIError{Code: "recovery_conflict", Message: message + " Review the check in Workspaces."}
}

// Wait before reserving the workspace. Otherwise the check can mistake the
// opening client for a busy host and the client sees a premature conflict.
func (s *Server) awaitRecovery(ctx context.Context, key string) error {
	s.mu.Lock()
	check := s.recoveryChecks[key]
	if !s.closing && (check.retryable() || check.done != nil && !s.recoveryWorker) {
		// A shared startup scan can time out before reaching this workspace.
		// Only request another inspection, never acknowledge or replay a write.
		s.startRecoveryCheckLocked(key)
		check = s.recoveryChecks[key]
	}
	s.mu.Unlock()
	if check.done == nil {
		return nil
	}
	// Leave time for the response within the engine client's 11s RPC limit.
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case <-check.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-timer.C:
		return &control.APIError{Code: "recovery_conflict", Message: "Workspace recovery check is still running. Retry opening after it finishes."}
	}
}

func (s *Server) nextRecoveryBatch() []recoveryCandidate {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	var batch []recoveryCandidate
	if !s.closing {
		for key, check := range s.recoveryChecks {
			if check.State != "checking" {
				continue
			}
			entry := s.state.entries[key]
			if entry == nil || !entry.RecoveryRequired {
				s.forgetRecoveryCheckLocked(key)
				continue
			}
			snapshot := *entry
			snapshot.Attempts = maps.Clone(entry.Attempts)
			if entry.RecoveryScope != nil {
				scope := *entry.RecoveryScope
				scope.Ports = slices.Clone(scope.Ports)
				snapshot.RecoveryScope = &scope
			}
			batch = append(batch, recoveryCandidate{key, entry, snapshot})
		}
	}
	if len(batch) == 0 {
		s.recoveryWorker = false
	}
	return batch
}

func (s *Server) runRecoveryChecks() {
	defer s.recoveryWG.Done()
	defer s.writes.Add(-1)
	for {
		batch := s.nextRecoveryBatch()
		if len(batch) == 0 {
			return
		}
		s.checkRecoveryBatch(batch)
	}
}

func (s *Server) checkRecoveryBatch(batch []recoveryCandidate) {
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	// All candidates in one pass share one host snapshot. Only a fully verified
	// scope can turn a negative observation into permission to clear the journal.
	activity := sync.OnceValue(func() recoveryActivity {
		for _, candidate := range batch {
			if scope := candidate.snapshot.RecoveryScope; scope != nil && len(scope.Ports) != 0 {
				return readRecoveryActivity(ctx, true)
			}
		}
		return readRecoveryActivity(ctx, false)
	})
	for _, candidate := range batch {
		findings := recoveryPrerequisites(ctx, candidate.snapshot, s.bootID, process.NewReader())
		if scope := candidate.snapshot.RecoveryScope; scope != nil && len(scope.Directories) != 0 && ctx.Err() == nil {
			findings = append(findings, activity().findings(scope)...)
		}
		if ctx.Err() != nil {
			findings = append(findings, RecoveryFinding{Code: "inspection_unavailable"})
		}
		s.finishRecoveryCheck(candidate, findings)
	}
}

func recoveryPrerequisites(ctx context.Context, entry workspaceState, bootID string, reader process.Reader) []RecoveryFinding {
	var findings []RecoveryFinding
	if len(entry.UnverifiedTasks) > 0 {
		findings = append(findings, RecoveryFinding{Code: "task_unverified"})
	}
	for _, item := range observeRecoveryProcesses(ctx, reader, entry.Attempts) {
		switch item.State {
		case "alive":
			findings = append(findings, RecoveryFinding{Code: "recorded_process_alive", PID: item.Identity.PID})
		case "unknown":
			findings = append(findings, RecoveryFinding{Code: "process_identity_unknown", PID: item.Identity.PID})
		}
		if item.State == "alive" || item.State == "unknown" {
			break
		}
	}
	scope := entry.RecoveryScope
	switch {
	case scope == nil || !slices.Contains(scope.Directories, entry.Record.Root):
		return append(findings, RecoveryFinding{Code: "scope_unavailable"})
	case bootID == "" || scope.BootID == "":
		return append(findings, RecoveryFinding{Code: "boot_unverified"})
	case scope.BootID == bootID:
		return append(findings, RecoveryFinding{Code: "same_boot"})
	}
	for _, directory := range scope.Directories {
		if resolved, err := canonicalRoot(directory); err != nil || resolved != directory {
			return append(findings, RecoveryFinding{Code: "workspace_unavailable"})
		}
	}
	if scope.Docker || strings.HasPrefix(entry.MutationAction, "docker-") {
		findings = append(findings, RecoveryFinding{Code: "docker_unverified"})
	}
	if len(entry.UnverifiedTasks) == 0 && !scope.TaskWritesTracked && len(scope.Tasks) > 0 && legacyTaskEffectsUnverified(entry, scope.Tasks) {
		findings = append(findings, RecoveryFinding{Code: "task_unverified"})
	}
	return findings
}

func legacyTaskEffectsUnverified(entry workspaceState, tasks []string) bool {
	// Legacy records keep only the latest request and can omit transitive task
	// effects. An interrupted mutation cannot prove none of those tasks ran.
	if entry.Mutation {
		return true
	}
	for _, attempt := range entry.Attempts {
		if slices.Contains(tasks, attempt.Service) {
			return true
		}
	}
	return false
}

func (s *Server) finishRecoveryCheck(candidate recoveryCandidate, findings []RecoveryFinding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if s.closing || s.state.entries[candidate.key] != candidate.entry || !candidate.entry.RecoveryRequired {
		return
	}
	s.forgetRecoveryCheckLocked(candidate.key)
	if s.hosts[candidate.key] != nil || s.opening[candidate.key] != nil {
		findings = append(findings, RecoveryFinding{Code: "workspace_busy"})
	}
	if len(findings) == 0 {
		if err := s.clearRecoveryLocked(candidate.key); err == nil {
			s.recoveryChecks[candidate.key] = RecoveryCheck{State: "recovered"}
			return
		}
		findings = append(findings, RecoveryFinding{Code: "journal_write_failed"})
	}
	s.recoveryChecks[candidate.key] = RecoveryCheck{State: "blocked", Findings: findings}
}

// The caller holds both engine and journal locks. Replace the record only when
// it can be persisted, so a failed write leaves recovery blocked in memory too.
func (s *Server) clearRecoveryLocked(key string) error {
	entry := s.state.entries[key]
	if entry == nil || !entry.RecoveryRequired {
		return fmt.Errorf("workspace recovery changed")
	}
	next := *entry
	next.Attempts = map[string]attempt{}
	next.UnverifiedTasks = nil
	next.Mutation = false
	next.MutationAction = ""
	next.MutationTargets = nil
	next.RecoveryRequired = false
	next.RecoveryScope = nil
	next.Record.State = "offline"
	next.Record.Issues = nil
	s.state.entries[key] = &next
	if err := s.state.saveLocked(); err != nil {
		s.state.entries[key] = entry
		return err
	}
	return nil
}

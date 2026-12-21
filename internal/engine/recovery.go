package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
	"maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"syscall"
	"time"
)

type RecoveryProcess struct {
	Identity model.ProcessIdentity `json:"identity"`
	State    string                `json:"state"`
}
type RecoveryPlan struct {
	Root                 string            `json:"root"`
	Namespace            string            `json:"namespace"`
	PlanID               string            `json:"plan_id"`
	Processes            []RecoveryProcess `json:"processes"`
	RequiresManualReview bool              `json:"requires_manual_review"`
	Warnings             []string          `json:"warnings"`
	recordFingerprint    [sha256.Size]byte
}
type recoveryRequest struct {
	Root            string `json:"root"`
	Namespace       string `json:"namespace,omitempty"`
	Action          string `json:"action"`
	PlanID          string `json:"plan_id"`
	ReviewedUnknown bool   `json:"reviewed_unknown"`
}

func (s *Server) recoveryPlan(r *http.Request, root, namespace string) (RecoveryPlan, error) {
	request, err := s.normalize(OpenRequest{Root: root, Namespace: namespace})
	if err != nil {
		return RecoveryPlan{}, err
	}
	key := workspaceKey(request.Namespace, request.Root)
	s.state.mu.Lock()
	entry := s.state.entries[key]
	if entry == nil || !entry.RecoveryRequired {
		s.state.mu.Unlock()
		return RecoveryPlan{}, &control.APIError{Code: "not_found", Message: "Workspace has no pending recovery"}
	}
	record, err := recoveryRecordFingerprint(entry)
	if err != nil {
		s.state.mu.Unlock()
		return RecoveryPlan{}, err
	}
	attempts := maps.Clone(entry.Attempts)
	tasks := slices.Sorted(maps.Keys(entry.UnverifiedTasks))
	scope := entry.RecoveryScope
	legacyTasks := scope != nil && !scope.TaskWritesTracked && len(scope.Tasks) > 0 && legacyTaskEffectsUnverified(*entry, scope.Tasks)
	s.state.mu.Unlock()
	plan := RecoveryPlan{Root: request.Root, Namespace: request.Namespace, Processes: observeRecoveryProcesses(r.Context(), process.NewReader(), attempts), RequiresManualReview: true, Warnings: []string{"An unclean engine may have missed descendants. Only recorded, identity-verified processes can be stopped. Review unknown processes before acknowledging recovery.", "Stop sends TERM, then KILL after a 5-second grace period, only to identities shown in this plan."}, recordFingerprint: record}
	if len(tasks) > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("Review the pending effects of write tasks %v before acknowledging recovery.", tasks))
	} else if legacyTasks {
		plan.Warnings = append(plan.Warnings, "The previous journal may have missed dependency task effects. Review task effects before acknowledging recovery.")
	}
	view, _ := json.Marshal(plan.Processes)
	sum := sha256.Sum256(append(record[:], view...))
	plan.PlanID = fmt.Sprintf("%x", sum)
	return plan, nil
}

func recoveryRecordFingerprint(entry *workspaceState) ([sha256.Size]byte, error) {
	data, err := json.Marshal(entry)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(data), nil
}

func observeRecoveryProcesses(ctx context.Context, reader process.Reader, attempts map[string]attempt) []RecoveryProcess {
	ids := map[model.ProcessIdentity]bool{}
	for _, a := range attempts {
		for _, p := range a.Processes {
			ids[p] = true
		}
	}
	found := make([]RecoveryProcess, 0, len(ids))
	for id := range ids {
		if id.PID <= 0 || id.CreatedMillis <= 0 {
			found = append(found, RecoveryProcess{id, "unknown"})
			continue
		}
		p, e := process.ReadIdentity(ctx, reader, id.PID)
		state := "unknown"
		if e == nil {
			if p.Identity != id {
				state = "identity_changed"
			} else if process.Live(p) {
				state = "alive"
			} else {
				state = "gone"
			}
		} else if errors.Is(e, os.ErrNotExist) {
			state = "gone"
		}
		found = append(found, RecoveryProcess{id, state})
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i].Identity, found[j].Identity
		if a.PID == b.PID {
			return a.CreatedMillis < b.CreatedMillis
		}
		return a.PID < b.PID
	})
	return found
}
func (s *Server) recovery(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Method == "GET" {
		return s.recoveryPlan(r, r.URL.Query().Get("root"), r.URL.Query().Get("namespace"))
	}
	if r.Method != "POST" {
		return nil, &control.APIError{Code: "invalid_request", Message: "GET or POST required"}
	}
	var request recoveryRequest
	if err := decodeRequest(w, r, &request); err != nil {
		return nil, err
	}
	plan, err := s.recoveryPlan(r, request.Root, request.Namespace)
	if err != nil {
		return nil, err
	}
	if plan.PlanID != request.PlanID {
		return nil, &control.APIError{Code: "plan_conflict", Message: "Recovery scope changed; review a fresh plan"}
	}
	switch request.Action {
	case "stop":
		for _, p := range plan.Processes {
			if p.State == "unknown" || p.State == "identity_changed" {
				return nil, &control.APIError{Code: "identity_conflict", Message: "Unverifiable or reused PID preserved; manual review required"}
			}
		}
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
			for _, p := range plan.Processes {
				if p.State != "alive" {
					continue
				}
				birth, e := process.CreatedMillis(r.Context(), p.Identity.PID)
				if e != nil {
					continue
				}
				if birth != p.Identity.CreatedMillis {
					return nil, &control.APIError{Code: "identity_conflict", Message: "Process identity changed; no signal sent"}
				}
				if e = syscall.Kill(int(p.Identity.PID), sig); e != nil && e != syscall.ESRCH {
					return nil, e
				}
			}
			if sig == syscall.SIGTERM {
				timer := time.NewTimer(5 * time.Second)
				select {
				case <-r.Context().Done():
					timer.Stop()
					return nil, r.Context().Err()
				case <-timer.C:
				}
			}
		}
		return s.recoveryPlan(r, request.Root, request.Namespace)
	case "acknowledge":
		if !request.ReviewedUnknown {
			return nil, &control.APIError{Code: "invalid_request", Message: "Explicit review of unknown descendants is required"}
		}
		for _, p := range plan.Processes {
			if p.State == "alive" || p.State == "unknown" {
				return nil, &control.APIError{Code: "operation_conflict", Message: "Recorded processes remain alive or unknown; recovery is not complete"}
			}
		}
		key := workspaceKey(plan.Namespace, plan.Root)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.hosts[key] != nil || s.opening[key] != nil {
			return nil, &control.APIError{Code: "operation_conflict", Message: "Close the current workspace session before acknowledging recovery"}
		}
		s.state.mu.Lock()
		defer s.state.mu.Unlock()
		current, err := recoveryRecordFingerprint(s.state.entries[key])
		if err != nil {
			return nil, err
		}
		if current != plan.recordFingerprint {
			return nil, &control.APIError{Code: "plan_conflict", Message: "Recovery scope changed; review a fresh plan"}
		}
		if err = s.clearRecoveryLocked(key); err != nil {
			return nil, err
		}
		s.forgetRecoveryCheckLocked(key)
		return map[string]bool{"recovered": true}, nil
	default:
		return nil, &control.APIError{Code: "invalid_request", Message: "Recovery action must be stop or acknowledge"}
	}
}

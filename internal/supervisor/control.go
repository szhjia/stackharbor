package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/observe"
	"github.com/szhjia/stackharbor/internal/process"
)

// ControlBackend derives scheduling scope and retained evidence from the same graph.
type ControlBackend struct {
	session     *Session
	identity    control.Identity
	revision    atomic.Uint64
	checkImpact func(context.Context, control.Plan) error
}

var _ control.Backend = (*ControlBackend)(nil)

func NewControlBackend(session *Session, identity control.Identity) *ControlBackend {
	return NewControlBackendWithImpact(session, identity, nil)
}

func NewControlBackendWithImpact(session *Session, identity control.Identity, check func(context.Context, control.Plan) error) *ControlBackend {
	identity.Capabilities = append([]string{}, identity.Capabilities...)
	return &ControlBackend{session: session, identity: identity, checkImpact: check}
}
func (b *ControlBackend) Snapshot(ctx context.Context) (control.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return control.Snapshot{}, err
	}
	out := control.ProjectSnapshot(b.identity, b.session.Snapshot())
	out.Revision = b.revision.Add(1)
	return out, nil
}
func (b *ControlBackend) Logs(ctx context.Context, target string, after uint64, limit int) (control.LogPage, error) {
	if err := ctx.Err(); err != nil {
		return control.LogPage{}, err
	}
	if target != "" {
		b.session.mu.Lock()
		_, ok := b.session.entries[model.ServiceID(target)]
		b.session.mu.Unlock()
		if !ok {
			return control.LogPage{}, controlError("not_found", "Unknown log target")
		}
	}
	return control.ReadLogs(b.session.Logs(), model.ServiceID(target), after, limit), nil
}

// Finalize releases the session lock after the host has written its completion
// record and shut down its transports. Execute(close) deliberately retains it.
func (b *ControlBackend) Finalize() error { return b.session.ReleaseLock() }
func controlError(code, message string) *control.APIError {
	return &control.APIError{Code: code, Message: message}
}

type controlExecution struct {
	ResourceKeys []string
	IDs          []model.ServiceID
	Stopping     []model.ServiceID
	LegacyOrder  []string
	Conflicts    []model.PortConflict
	Ports        []model.Port
	Launch       *control.PlanState
	binding      [32]byte
	revisions    []controlRevision
}
type controlRevision struct {
	// Only an implicit prerequisite may join a live session-owned generation.
	joinable, fromStopped, stopped bool
	ID                             model.ServiceID
	Generation                     uint64
	Owned, Observed                []model.ProcessIdentity
}

func (b *ControlBackend) PlanState(ctx context.Context, req control.PlanRequest) (control.PlanState, error) {
	b.session.planMu.RLock()
	defer b.session.planMu.RUnlock()
	return b.planState(ctx, req)
}

func (b *ControlBackend) planState(ctx context.Context, req control.PlanRequest) (control.PlanState, error) {
	if err := ctx.Err(); err != nil {
		return control.PlanState{}, err
	}
	s := b.session
	action := req.Action
	composite := strings.HasPrefix(action, "release-")
	if composite {
		action = strings.TrimPrefix(action, "release-")
		if action != "start" && action != "restart" && action != "all-start" && action != "all-restart" {
			return control.PlanState{}, controlError("invalid_request", "Unsupported composite action")
		}
	}
	global := strings.HasPrefix(action, "all-")
	dockerAction := strings.HasPrefix(action, "docker-")
	if global {
		action = strings.TrimPrefix(action, "all-")
	}
	if dockerAction {
		action = strings.TrimPrefix(action, "docker-")
	}
	if action != "start" && action != "stop" && action != "restart" && action != "release" && action != "close" {
		return control.PlanState{}, controlError("invalid_request", "Unsupported action")
	}
	if req.Port < 0 || req.Port > 65535 || req.Port != 0 && action != "release" {
		return control.PlanState{}, controlError("invalid_request", "Invalid port")
	}
	if (action == "close" || global) && len(req.Targets) > 0 {
		return control.PlanState{}, controlError("invalid_request", "Global actions do not accept targets")
	}
	if action != "close" && action != "stop" {
		if err := s.checkInputs(); err != nil {
			return control.PlanState{}, control.StaleConfiguration(s.workspace.Root)
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return control.PlanState{}, controlError("session_closed", "Session closed")
	}
	if action == "close" {
		out := control.PlanState{Fingerprint: "close", Affected: []string{}, Warnings: []string{"Close applies to the whole session, including owned nodes active when cleanup begins"}}
		for _, id := range s.cleanupTargetsLocked() {
			out.Affected = append(out.Affected, string(id))
		}
		for id, e := range s.entries {
			if e.spec.Control == "observe" || e.spec.Resource != nil && e.spec.Resource.Control == "observe" {
				out.Warnings = append(out.Warnings, fmt.Sprintf("Observe-only node %s is preserved", id))
			} else if e.spec.Resource != nil && e.spec.Resource.Lifetime == "persistent" {
				out.Warnings = append(out.Warnings, fmt.Sprintf("Persistent resource %s is preserved", id))
			}
			if len(e.observed) > 0 {
				out.Warnings = append(out.Warnings, fmt.Sprintf("External observed processes for %s are preserved", id))
			}
		}
		sort.Strings(out.Affected)
		sort.Strings(out.Warnings[1:])
		s.mu.Unlock()
		return out, nil
	}
	ids := []model.ServiceID{}
	var globalActive, globalRelevant []model.ServiceID
	var globalLegacyDocker []string
	if global {
		var scopeErr error
		ids, globalActive, globalRelevant, globalLegacyDocker, scopeErr = s.allActionScopeLocked(action)
		if scopeErr != nil {
			s.mu.Unlock()
			return control.PlanState{}, controlError("invalid_request", "Invalid Docker dependency targets")
		}
	} else {
		for _, target := range req.Targets {
			ids = append(ids, model.ServiceID(target))
		}
	}
	if !global && len(ids) == 0 {
		s.mu.Unlock()
		return control.PlanState{}, controlError("invalid_request", "Declared targets are required")
	}
	// Legacy Docker names belong to the manager rather than graph entries.
	legacyDocker := dockerAction && len(s.resources) == 0
	if !legacyDocker {
		for _, id := range ids {
			e := s.entries[id]
			if e == nil {
				s.mu.Unlock()
				return control.PlanState{}, controlError("invalid_request", "Unknown target")
			}
			if dockerAction && e.spec.Kind != "resource" {
				s.mu.Unlock()
				return control.PlanState{}, controlError("invalid_request", "Docker target is not a registered resource")
			}
			if e.spec.Control == "observe" || e.spec.Resource != nil && e.spec.Resource.Control == "observe" {
				s.mu.Unlock()
				return control.PlanState{}, controlError("forbidden", "Read-only targets cannot be controlled")
			}
			if e.spec.Kind == "task" {
				if action == "restart" || action == "release" || action == "stop" && !activeTask(e.state) {
					s.mu.Unlock()
					return control.PlanState{}, controlError("invalid_request", "Action is not allowed for this task state")
				}
			}
			if (action == "start" || action == "restart") && (e.state == "stopping" || e.state == "failed" && e.handle != nil) {
				s.mu.Unlock()
				return control.PlanState{}, controlError("plan_conflict", "Target has not fully stopped")
			}
		}
	}
	relevant := append([]model.ServiceID{}, ids...)
	affected := append([]model.ServiceID{}, ids...)
	var stopping []model.ServiceID
	if global {
		affected, relevant = globalActive, globalRelevant
		if action != "start" {
			stopping = globalActive
		}
		if action == "start" || action == "restart" {
			affected = s.graph.StartOrder(affected)
		}
	} else if legacyDocker {
		var scopeErr error
		affected, relevant, scopeErr = s.legacyDockerScopeLocked(req.Targets, action)
		if scopeErr != nil {
			s.mu.Unlock()
			return control.PlanState{}, controlError("invalid_request", "Invalid Docker dependency targets")
		}
		if action != "start" {
			stopping, _, scopeErr = s.legacyDockerScopeLocked(req.Targets, "stop")
			if scopeErr != nil {
				s.mu.Unlock()
				return control.PlanState{}, controlError("invalid_request", "Invalid Docker dependency targets")
			}
		}
	} else if action == "start" {
		relevant = s.graph.StartOrder(ids)
		affected = append([]model.ServiceID{}, relevant...)
	} else if action != "release" {
		relevant = append(relevant, s.graph.Dependents(ids)...)
		affected = append(affected, s.affectedLocked(ids)...)
		stopping = affected
		if action == "restart" {
			relevant = append(relevant, s.graph.StartOrder(affected)...)
			affected = s.graph.StartOrder(affected)
		}
	}
	relevant = uniqueServiceIDs(relevant)
	affected = uniqueServiceIDs(affected)
	stopping = uniqueServiceIDs(stopping)
	var scope *control.OperationScope
	// Legacy Compose and explicit listener release have effects outside
	// the graph. Keep these and global restarts exclusive.
	scoped := !global || action == "start" || action == "stop" && len(globalLegacyDocker) == 0
	if scoped && !dockerAction && action != "release" {
		scope = &control.OperationScope{Kind: action}
		for _, id := range ids {
			scope.Targets = append(scope.Targets, string(id))
		}
		for _, id := range relevant {
			scope.Nodes = append(scope.Nodes, string(id))
		}
	}
	revisions := []controlRevision{}
	for _, id := range relevant {
		e := s.entries[id]
		if e == nil {
			continue
		}
		r := controlRevision{stopped: e.state == "stopped", ID: id, Generation: e.gen, Observed: append([]model.ProcessIdentity{}, e.observed...)}
		if e.handle != nil {
			r.Owned = append([]model.ProcessIdentity{}, e.handle.Identities()...)
		}
		if scope != nil && action == "start" && !slices.Contains(ids, id) && e.canJoinLaunch() {
			r.joinable = true
			r.fromStopped = e.fromStopped
		}
		sortIdentities(r.Owned)
		sortIdentities(r.Observed)
		revisions = append(revisions, r)
	}
	config, _ := json.Marshal(s.workspace)
	inputs := map[string]string{}
	for path, digest := range s.inputDigests {
		inputs[path] = digest
	}
	releasePorts := []model.Port{}
	owned := []model.ProcessIdentity{}
	if action == "release" || composite {
		portIDs := ids
		if composite {
			portIDs = s.graph.StartOrder(affected)
		}
		for _, id := range portIDs {
			e := s.entries[id]
			if composite && (e.spec.Kind == "resource" || e.spec.Control == "observe" || len(e.spec.Ports) == 0) {
				continue
			}
			if e.spec.Kind == "resource" || len(e.spec.Ports) == 0 {
				s.mu.Unlock()
				return control.PlanState{}, controlError("invalid_request", "Release requires declared service ports")
			}
			matched := req.Port == 0
			for _, p := range e.spec.Ports {
				if req.Port == 0 || p.Number == req.Port {
					releasePorts = append(releasePorts, p)
					matched = true
				}
			}
			if !matched {
				s.mu.Unlock()
				return control.PlanState{}, controlError("invalid_request", "Port is not declared by the target")
			}
		}
		for _, e := range s.entries {
			if e.handle != nil {
				owned = append(owned, e.handle.Identities()...)
			}
		}
	}
	s.mu.Unlock()
	if legacyDocker {
		if _, err := s.docker.DependencyOrder(req.Targets); err != nil {
			return control.PlanState{}, controlError("invalid_request", "Invalid Docker dependency targets")
		}
	}
	resourceKeys, resourceBindings, stopContainers, resourceErr := s.resourceEvidence(ctx, req, relevant, stopping, globalLegacyDocker)
	if err := ctx.Err(); err != nil {
		return control.PlanState{}, err
	}
	if resourceErr != nil {
		return control.PlanState{}, resourceErr
	}
	conflicts := []model.PortConflict{}
	warnings := []string{}
	if global && action != "start" && len(globalLegacyDocker) > 0 {
		warnings = append(warnings, fmt.Sprintf("Stop legacy Compose services: %s", strings.Join(globalLegacyDocker, ", ")))
	}
	if action == "release" || composite {
		var err error
		conflicts, err = observe.FindConflicts(ctx, s.ports, process.NewReader(), releasePorts, owned)
		if err != nil {
			return control.PlanState{}, controlError("plan_conflict", err.Error())
		}
		sort.Slice(conflicts, func(i, j int) bool {
			if conflicts[i].Port != conflicts[j].Port {
				return conflicts[i].Port < conflicts[j].Port
			}
			if conflicts[i].Identity.PID != conflicts[j].Identity.PID {
				return conflicts[i].Identity.PID < conflicts[j].Identity.PID
			}
			return conflicts[i].Identity.CreatedMillis < conflicts[j].Identity.CreatedMillis
		})
		for _, c := range conflicts {
			warnings = append(warnings, fmt.Sprintf("Release external listener on port %d (PID %d, command %q)", c.Port, c.Identity.PID, c.Command))
		}
	}
	for _, conflict := range conflicts {
		resourceKeys = append(resourceKeys, control.ProcessLockKey(conflict.Identity))
	}
	sort.Strings(resourceKeys)
	var stopScope *control.StopScope
	if action == "stop" || action == "restart" {
		stopScope = &control.StopScope{Nodes: make([]string, 0, len(stopping)), Containers: stopContainers}
		for _, id := range stopping {
			stopScope.Nodes = append(stopScope.Nodes, string(id))
		}
	}
	binding, _ := json.Marshal(struct {
		Config       string
		Inputs       map[string]string
		Request      control.PlanRequest
		Affected     []model.ServiceID
		Resources    []string
		ResourceKeys []string
		Conflicts    []model.PortConflict
		Stop         *control.StopScope
	}{fmt.Sprintf("%x", sha256.Sum256(config)), inputs, req, affected, resourceBindings, resourceKeys, conflicts, stopScope})
	digest := sha256.Sum256(binding)
	fingerprint, _ := json.Marshal(struct {
		Binding   [32]byte
		Revisions []controlRevision
	}{digest, revisions})
	out := control.PlanState{
		Scope: scope, Fingerprint: fmt.Sprintf("%x", sha256.Sum256(fingerprint)),
		Affected: []string{}, Stop: stopScope, Warnings: warnings,
		Data: controlExecution{
			binding: digest, revisions: revisions, ResourceKeys: resourceKeys,
			IDs: ids, Stopping: stopping, LegacyOrder: globalLegacyDocker,
			Conflicts: conflicts, Ports: releasePorts,
		},
	}
	for _, id := range affected {
		out.Affected = append(out.Affected, string(id))
	}
	if legacyDocker {
		out.Affected = append(out.Affected, req.Targets...)
	}
	if composite {
		launchReq := req
		launchReq.Action = strings.TrimPrefix(req.Action, "release-")
		launch, err := b.planState(ctx, launchReq)
		if err != nil {
			return control.PlanState{}, err
		}
		execution := out.Data.(controlExecution)
		execution.Launch = &launch
		out.Data = execution
	}
	return out, nil
}
func (e *entry) canJoinLaunch() bool {
	if e.spec.Control == "observe" || e.startErr != nil || e.attemptID == "" {
		return false
	}
	switch e.state {
	case "waiting", "starting", "running", "started":
		return true
	case "succeeded", "available":
		return e.startUsers > 0 && e.startSucceeded
	}
	return false
}

// CanJoin compares all non-process evidence exactly, including the authorized
// listener set and physical Docker identities. An implicit dependency that was
// stopped may have been claimed by a concurrent start. Never accept a stopped
// and restarted generation, a different known owner, or a changed observation.
func (e controlExecution) CanJoin(previous any) bool {
	old, ok := previous.(controlExecution)
	if !ok || old.binding != e.binding || len(old.revisions) != len(e.revisions) {
		return false
	}
	changed := false
	for i, now := range e.revisions {
		before := old.revisions[i]
		if now.ID != before.ID || !slices.Equal(before.Observed, now.Observed) {
			return false
		}
		if now.Generation == before.Generation && slices.Equal(before.Owned, now.Owned) {
			continue
		}
		changed = true
		if !now.joinable || len(before.Owned) != 0 {
			return false
		}
		if now.Generation != before.Generation && (!before.stopped || !now.fromStopped || now.Generation != before.Generation+1) {
			return false
		}
	}
	return changed
}

func activeTask(state string) bool {
	switch state {
	case "waiting", "starting", "checking", "running-task", "verifying", "stopping":
		return true
	}
	return false
}
func uniqueServiceIDs(ids []model.ServiceID) []model.ServiceID {
	seen := map[model.ServiceID]bool{}
	out := []model.ServiceID{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
func sortIdentities(ids []model.ProcessIdentity) {
	sort.Slice(ids, func(i, j int) bool {
		if ids[i].PID != ids[j].PID {
			return ids[i].PID < ids[j].PID
		}
		return ids[i].CreatedMillis < ids[j].CreatedMillis
	})
}
func (b *ControlBackend) Execute(ctx context.Context, req control.PlanRequest, state control.PlanState) ([]control.TargetResult, error) {
	if req.Action == "close" {
		if len(req.Targets) > 0 || req.Port != 0 {
			return nil, controlError("invalid_request", "Invalid close scope")
		}
		err := b.session.Cleanup(ctx)
		result := control.TargetResult{Target: "session", State: "succeeded"}
		if err != nil {
			result.State = "failed"
			result.Error = controlError("cleanup_failed", "Session cleanup incomplete")
		}
		return []control.TargetResult{result}, err
	}
	current, err := b.PlanState(ctx, req)
	if err != nil {
		return nil, err
	}
	executionKeys, valid := current.Data.(controlExecution)
	if !valid {
		return nil, controlError("invalid_request", "Missing resource evidence")
	}
	locked, release, lockErr := control.WithResourceLocks(ctx, control.ResourceLockNamespace, executionKeys.ResourceKeys)
	if lockErr != nil {
		return nil, lockErr
	}
	defer release()
	ctx = locked
	current, err = b.PlanState(ctx, req)
	if err != nil {
		return nil, err
	}
	if state.Fingerprint != "" && !current.Matches(state) {
		return nil, controlError("plan_conflict", "Relevant state changed; request a new plan")
	}
	execution, ok := current.Data.(controlExecution)
	if !ok {
		return nil, controlError("invalid_request", "Missing execution plan")
	}
	if !slices.Equal(execution.ResourceKeys, executionKeys.ResourceKeys) {
		return nil, controlError("plan_conflict", "Resource lock scope changed; request a new plan")
	}
	if b.checkImpact != nil && current.Stop != nil && (len(current.Stop.Nodes) > 0 || len(current.Stop.Containers) > 0) {
		plan := control.Plan{SessionID: b.identity.SessionID, Action: req.Action, Affected: current.Affected, Stop: current.Stop}
		if err := b.checkImpact(ctx, plan); err != nil {
			return nil, err
		}
		if len(current.Stop.Containers) > 0 {
			// An external Docker replacement during inventory collection can
			// change what the retained service name identifies.
			if fresh, err := b.PlanState(ctx, req); err != nil {
				return nil, err
			} else if fresh.Fingerprint != current.Fingerprint {
				return nil, controlError("plan_conflict", "Resource evidence changed during the shared consumer check; request a new plan")
			}
		}
	}
	executeAction := req.Action
	if strings.HasPrefix(executeAction, "release-") {
		approved, valid := state.Data.(controlExecution)
		if !valid {
			return nil, controlError("invalid_request", "Missing retained release plan")
		}
		if err = observe.ReleaseConflicts(ctx, b.session.ports, process.NewReader(), approved.Conflicts); err != nil {
			return nil, err
		}
		// A new external listener cannot be silently included in the authorization.
		if _, err = b.planConflictsAfterRelease(ctx, req, approved); err != nil {
			return nil, err
		}
		executeAction = strings.TrimPrefix(executeAction, "release-")
	}
	switch executeAction {
	case "start", "all-start":
		if len(execution.ResourceKeys) > 0 {
			err = b.session.start(ctx, execution.IDs, release)
		} else {
			err = b.session.Start(ctx, execution.IDs)
		}
	case "stop":
		err = b.session.stopTargets(ctx, execution.Stopping)
	case "restart":
		err = b.session.restartTargets(ctx, execution.Stopping)
	case "all-stop", "all-restart":
		err = b.session.applyAllStop(ctx, strings.TrimPrefix(executeAction, "all-"), execution.Stopping, execution.LegacyOrder)
	case "docker-start", "docker-stop", "docker-restart":
		switch {
		case len(b.session.resources) == 0:
			err = b.session.applyLegacyDockerAction(ctx, strings.TrimPrefix(executeAction, "docker-"), req.Targets, execution.Stopping)
		case executeAction == "docker-stop":
			err = b.session.stopTargets(ctx, execution.Stopping)
		case executeAction == "docker-restart":
			err = b.session.restartTargets(ctx, execution.Stopping)
		default:
			err = b.session.Start(ctx, execution.IDs)
		}
	case "release":
		approved, valid := state.Data.(controlExecution)
		if !valid {
			return nil, controlError("invalid_request", "Release requires a retained server plan")
		}
		err = observe.ReleaseConflicts(ctx, b.session.ports, process.NewReader(), approved.Conflicts)
		if err == nil {
			err = b.session.ports.CheckStart(ctx, approved.Ports)
		}
	default:
		return nil, controlError("invalid_request", "Unsupported action")
	}
	targets := current.Affected
	if req.Action == "release" {
		targets = req.Targets
	}
	results := []control.TargetResult{}
	snapshot, _ := b.Snapshot(context.Background())
	nodes := map[string]control.Node{}
	for _, n := range snapshot.Nodes {
		nodes[n.ID] = n
	}
	for _, target := range targets {
		r := control.TargetResult{Target: target, State: "succeeded"}
		if err != nil {
			r.State = "failed"
			if n, ok := nodes[target]; ok && targetSucceeded(req.Action, n.State) {
				r.State = "succeeded"
			} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				r.State = "canceled"
			}
			if r.State != "succeeded" {
				r.Error = controlError("execution_failed", "Target action failed; inspect its state and logs")
			}
		}
		results = append(results, r)
	}
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		var detail *control.APIError
		if errors.As(err, &detail) && detail.Code == "operation_conflict" {
			err = detail
		} else {
			err = controlError("execution_failed", "Action failed; inspect target results and logs")
		}
	}
	return results, err
}
func targetSucceeded(action, state string) bool {
	if strings.HasSuffix(action, "stop") {
		return state == "stopped" || state == "succeeded"
	}
	if strings.HasSuffix(action, "start") || strings.HasSuffix(action, "restart") {
		return state == "running" || state == "started" || state == "succeeded" || state == "available"
	}
	return false
}

// Caller holds session.mu. Match legacy DockerAction's active native set and
// its transitive service effects before approving a container action.
func (s *Session) legacyDockerScopeLocked(names []string, action string) (active, potential []model.ServiceID, err error) {
	if _, err = s.docker.DependencyOrder(names); err != nil {
		return nil, nil, err
	}
	if action == "start" {
		return nil, nil, nil
	}
	for _, spec := range s.workspace.Services() {
		order, e := s.docker.DependencyOrder(spec.DockerDependsOn)
		if e != nil {
			return nil, nil, e
		}
		affected := false
		for _, dep := range order {
			for _, name := range names {
				if dep == name {
					affected = true
				}
			}
		}
		if !affected {
			continue
		}
		potential = append(potential, spec.ID)
		entry := s.entries[spec.ID]
		owned := false
		if entry.handle != nil {
			owned = len(entry.handle.Identities()) > 0
		}
		if spec.Control == "observe" || spec.Resource != nil && spec.Resource.Control == "observe" {
			continue
		}
		if owned || entry.state != "stopped" && entry.state != "failed" {
			active = append(active, spec.ID)
		}
	}
	potential = append(potential, s.graph.Dependents(potential)...)
	active = append(active, s.affectedLocked(active)...)
	if action == "restart" {
		active = s.graph.StartOrder(active)
		potential = append(potential, s.graph.StartOrder(potential)...)
	}
	return uniqueServiceIDs(active), uniqueServiceIDs(potential), nil
}

// PlannedConflicts is a local presentation bridge. It returns conflicts only
// while the public plan fingerprint still matches their exact evidence.
func (b *ControlBackend) PlannedConflicts(ctx context.Context, req control.PlanRequest, fingerprint string) ([]model.PortConflict, error) {
	state, err := b.PlanState(ctx, req)
	if err != nil {
		return nil, err
	}
	if state.Fingerprint != fingerprint {
		return nil, controlError("plan_conflict", "Plan changed before confirmation")
	}
	execution, ok := state.Data.(controlExecution)
	if !ok {
		return nil, controlError("invalid_request", "Missing execution evidence")
	}
	return append([]model.PortConflict{}, execution.Conflicts...), nil
}
func (b *ControlBackend) planConflictsAfterRelease(ctx context.Context, req control.PlanRequest, approved controlExecution) ([]model.PortConflict, error) {
	launchReq := req
	launchReq.Action = strings.TrimPrefix(req.Action, "release-")
	current, err := b.PlanState(ctx, launchReq)
	if err != nil {
		return nil, err
	}
	if approved.Launch == nil || !current.Matches(*approved.Launch) {
		return nil, controlError("plan_conflict", "Launch evidence changed during port release; request a new plan")
	}
	b.session.mu.Lock()
	owned := []model.ProcessIdentity{}
	for _, e := range b.session.entries {
		if e.handle != nil {
			owned = append(owned, e.handle.Identities()...)
		}
	}
	b.session.mu.Unlock()
	conflicts, err := observe.FindConflicts(ctx, b.session.ports, process.NewReader(), approved.Ports, owned)
	if err != nil {
		return nil, err
	}
	if len(conflicts) > 0 {
		return nil, controlError("plan_conflict", "New external listener appeared; request a new plan")
	}
	return conflicts, nil
}

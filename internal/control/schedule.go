package control

import (
	"context"
	"slices"
)

// OperationScope is computed by the backend, never supplied by a client.
// Nodes includes indirect dependencies or potential dependents. Only starts
// may share a prerequisite. A nil scope is an exclusive operation.
type OperationScope struct {
	Kind    string
	Nodes   []string
	Targets []string
}

const maxConcurrentOperations = 16

func intersects(a, b []string) bool {
	for _, id := range a {
		if slices.Contains(b, id) {
			return true
		}
	}
	return false
}

func (s *OperationScope) conflict(other *OperationScope) error {
	if s == nil || other == nil {
		return nil
	}
	if s.Kind == "start" && other.Kind == "start" && intersects(s.Targets, other.Targets) {
		return apiError("operation_conflict", "A selected service is already starting")
	}
	return nil
}

func (c *Coordinator) checkScopeLocked(scope *OperationScope) error {
	for _, r := range c.running {
		if err := scope.conflict(r.plan.state.Scope); err != nil {
			return err
		}
	}
	for _, id := range c.queue {
		if err := scope.conflict(c.records[id].plan.state.Scope); err != nil {
			return err
		}
	}
	return nil
}

// A stop must not overtake the launch it is meant to cancel. Wake the
// scheduler only after the session has published all generations and cancel
// functions. The callback lives on the operation context, not the service.
type registeredKey struct{}

func StartRegistered(ctx context.Context) {
	if notify, ok := ctx.Value(registeredKey{}).(func()); ok {
		notify()
	}
}

func (s *OperationScope) compatible(other *OperationScope, registered bool) bool {
	if s == nil || other == nil {
		return false
	}
	if other.Kind == "start" && (s.Kind == "start" || s.Kind == "stop" && registered) {
		return true
	}
	return !intersects(s.Nodes, other.Nodes)
}

// Scan past blocked operations only for unrelated work. Reserve one extra
// slot for stop, even when every ordinary slot is waiting for readiness.
func (c *Coordinator) nextLocked() *operationRecord {
	if c.closing {
		if len(c.running) == 0 {
			return c.records[c.closeID]
		}
		return nil
	}
next:
	for i, id := range c.queue {
		r := c.records[id]
		scope := r.plan.state.Scope
		stop := scope != nil && scope.Kind == "stop"
		if len(c.running) >= maxConcurrentOperations && (!stop || len(c.running) > maxConcurrentOperations) {
			continue
		}
		interrupt := false
		for _, active := range c.running {
			other := active.plan.state.Scope
			if stop && other != nil && other.Kind == "start" && intersects(other.Nodes, scope.Targets) {
				interrupt = true
			}
			if !scope.compatible(other, active.registered) {
				continue next
			}
		}
		// A restart queued behind this very launch cannot block its stop.
		// The restart will revalidate its original evidence at dequeue.
		for _, earlier := range c.queue[:i] {
			if interrupt {
				break
			}
			if !scope.compatible(c.records[earlier].plan.state.Scope, false) {
				continue next
			}
		}
		c.queue = slices.Delete(c.queue, i, i+1)
		return r
	}
	return nil
}

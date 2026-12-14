package supervisor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
)

func (s *Session) Start(ctx context.Context, ids []model.ServiceID) error {
	return s.start(ctx, ids, nil)
}

// Reload takes the write side of startMu. Concurrent starts reserve their
// generations atomically under mu, then wait without excluding each other.
func (s *Session) start(ctx context.Context, ids []model.ServiceID, releaseResources func()) error {
	s.startMu.RLock()
	defer s.startMu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.checkInputs(); err != nil {
		return err
	}
	op := newOperationID()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("Session closed")
	}
	for _, id := range ids {
		if s.entries[id] == nil {
			s.mu.Unlock()
			return fmt.Errorf("Unknown service %s", id)
		}
	}
	order := s.graph.StartOrder(ids)
	var dockerNames []string
	for _, id := range order {
		e := s.entries[id]
		dockerNames = append(dockerNames, e.spec.DockerDependsOn...)
		if e.state == "stopping" || (e.handle != nil && e.state == "failed") {
			s.mu.Unlock()
			return fmt.Errorf("%s has not fully stopped", id)
		}
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err
	}
	legacy, err := s.docker.DependencyOrder(dockerNames)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.claimLegacyLocked(legacy)
	s.record(model.Event{Time: time.Now(), Kind: "operation/start", OperationID: op, Message: fmt.Sprint(ids)})
	generations := map[model.ServiceID]uint64{}
	wait := map[model.ServiceID]chan struct{}{}
	var resourceLaunches []chan struct{}
	for _, id := range order {
		e := s.entries[id]
		if e.startUsers == 0 && needsLaunch(e) {
			e.fromStopped = e.state == "stopped"
			e.gen++
			e.operationID = op
			e.attemptID = fmt.Sprintf("%s/%s/%d", op, id, e.gen)
			e.writeStarted = false
			e.state = "waiting"
			e.reason = "Waiting for dependencies"
			e.ready = make(chan struct{})
			e.launched = make(chan struct{})
			e.readyClosed = false
			e.startSucceeded = false
			e.startErr = nil
			e.exit = nil
			runctx, cancel := context.WithCancel(control.InheritResourceLocks(s.ctx, ctx))
			e.cancel = cancel
			s.workers.Add(1)
			go s.launch(runctx, id, e.gen, slices.Contains(ids, id))
			if releaseResources != nil && (e.spec.Kind == "resource" || len(e.spec.DockerDependsOn) > 0) {
				resourceLaunches = append(resourceLaunches, e.launched)
			}
		}
		e.startUsers++
		generations[id] = e.gen
		wait[id] = e.ready
	}
	// A native app may wait minutes for readiness or another prerequisite.
	// Only Docker workers need the physical lease. Never block cancellation
	// on those workers here. Execute also releases the lease on every exit.
	if releaseResources != nil {
		s.workers.Add(1)
		go func() {
			defer s.workers.Done()
			for _, done := range resourceLaunches {
				select {
				case <-ctx.Done():
					return
				case <-done:
				}
			}
			releaseResources()
		}()
	}
	s.mu.Unlock()
	control.StartRegistered(ctx)

	// Check direct targets first. Stopping a waiting application wakes its
	// caller immediately, even when a shared prerequisite is still starting.
	waitFor := func(nodes []model.ServiceID) {
		for _, id := range nodes {
			if done := wait[id]; done != nil {
				select {
				case <-ctx.Done():
					return
				case <-done:
				}
				delete(wait, id)
			}
		}
	}
	waitFor(ids)
	s.mu.Lock()
	interrupted := len(ids) > 0 && !slices.ContainsFunc(ids, func(id model.ServiceID) bool { return s.entries[id].gen == generations[id] })
	if !interrupted && len(wait) > 0 {
		s.mu.Unlock()
		waitFor(order)
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	s.releaseLegacyLocked(legacy)
	var errs []error
	for _, id := range order {
		e := s.entries[id]
		if e.gen != generations[id] {
			errs = append(errs, fmt.Errorf("%s start interrupted: %w", id, context.Canceled))
			continue
		}
		e.startUsers--
		if (ctx.Err() != nil || interrupted) && e.startUsers == 0 && !e.startSucceeded && e.cancel != nil {
			e.cancel()
		}
		if e.startErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, e.startErr))
		}
	}
	result := "success"
	if ctx.Err() != nil || interrupted {
		result = "canceled"
	} else if len(errs) > 0 {
		result = "failed"
		if len(errs) < len(order) {
			result = "partial"
		}
	}
	s.record(model.Event{Time: time.Now(), Kind: "operation/result", OperationID: op, Message: result})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(errs...)
}

func needsLaunch(e *entry) bool {
	switch e.state {
	case "stopped", "failed", "blocked", "unknown", "unavailable", "unhealthy":
		return true
	case "unready":
		return e.spec.Control == "observe"
	case "succeeded":
		return e.spec.Kind == "task"
	case "available":
		return e.spec.Kind == "resource"
	}
	return false
}

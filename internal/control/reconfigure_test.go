package control

import (
	"context"
	"testing"
	"time"
)

type gatedPlanBackend struct {
	testBackend
	collected chan struct{}
	release   chan struct{}
}

func (b *gatedPlanBackend) PlanState(ctx context.Context, req PlanRequest) (PlanState, error) {
	state, err := b.testBackend.PlanState(ctx, req)
	if state.Fingerprint == "before-reload" {
		close(b.collected)
		select {
		case <-b.release:
		case <-ctx.Done():
			return PlanState{}, ctx.Err()
		}
	}
	return state, err
}

func TestReconfigureRejectsPlanPreparedBeforeEnvironmentChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	backend := &gatedPlanBackend{
		testBackend: testBackend{fingerprint: "before-reload"},
		collected:   make(chan struct{}),
		release:     make(chan struct{}),
	}
	c := New(Identity{SessionID: "test"}, backend, Options{})
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	req := PlanRequest{Action: "start", Targets: []string{"a"}}
	done := make(chan error, 1)
	go func() {
		_, err := c.Plan(ctx, req)
		done <- err
	}()
	select {
	case <-backend.collected:
	case <-ctx.Done():
		t.Fatal("plan did not collect its initial evidence", ctx.Err())
	}
	if err := c.Reconfigure(func() error {
		backend.mu.Lock()
		backend.fingerprint = "after-reload"
		backend.mu.Unlock()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(backend.release)
	if err := <-done; code(err) != "plan_conflict" {
		t.Fatalf("expected a stale plan conflict, got %v", err)
	}
	fresh, err := c.Plan(ctx, req)
	if err != nil || fresh.Fingerprint != "after-reload" {
		t.Fatalf("fresh plan = %+v, err = %v", fresh, err)
	}
}

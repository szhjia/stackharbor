package control

import (
	"context"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/model"
)

type scopedBackend struct {
	testBackend
	register chan struct{}
}

func (b *scopedBackend) PlanState(ctx context.Context, r PlanRequest) (PlanState, error) {
	p, err := b.testBackend.PlanState(ctx, r)
	if r.Action != "close" {
		p.Scope = &OperationScope{Kind: r.Action, Targets: r.Targets, Nodes: r.Targets}
	}
	return p, err
}

func (b *scopedBackend) Execute(ctx context.Context, r PlanRequest, p PlanState) ([]TargetResult, error) {
	if r.Action == "close" {
		return b.testBackend.Execute(ctx, r, p)
	}
	b.started <- r.Action + ":" + r.Targets[0]
	if r.Action == "start" {
		select {
		case <-b.register:
			StartRegistered(ctx)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r.Action == "stop" {
		return nil, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestScopedDispatchBypassesBlockedRestartAndDrainsBeforeClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	b := &scopedBackend{testBackend: testBackend{fingerprint: "x", started: make(chan string, 10)}, register: make(chan struct{})}
	c := New(Identity{SessionID: "s"}, b, Options{})
	defer c.Close(ctx)
	next := func(want string) {
		t.Helper()
		select {
		case got := <-b.started:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", want, ctx.Err())
		}
	}
	a := submit(t, c, plan(t, c, "start"), "a")
	next("start:a")
	dup := plan(t, c, "start")
	if _, err := c.Submit(ctx, SubmitRequest{PlanID: dup.ID, IdempotencyKey: NewIdempotencyKey(dup.ID)}); code(err) != "operation_conflict" {
		t.Fatalf("duplicate: %v", err)
	}
	restart := submit(t, c, plan(t, c, "restart"), "restart")
	p, err := c.Plan(ctx, PlanRequest{Action: "start", Targets: []string{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	other := submit(t, c, p, "b")
	next("start:b")
	stop := submit(t, c, plan(t, c, "stop"), "stop")
	c.mu.Lock()
	state := c.records[stop.ID].public.State
	c.mu.Unlock()
	if state != "queued" {
		t.Fatal("stop overtook unregistered launch")
	}
	close(b.register)
	next("stop:a")
	if got := terminal(t, c, stop.ID); got.State != "succeeded" {
		t.Fatal(got)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	next("close")
	for _, op := range []Operation{a, other, restart} {
		if got := terminal(t, c, op.ID); got.State != "canceled" {
			t.Fatal(got)
		}
	}
}

func TestPortReservationConflictReleasesPartialClaims(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	ctx := t.Context()
	ports := []model.Port{{Number: 20101}, {Number: 20102}}
	release, err := ReservePorts(ctx, ports[1:])
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := ReservePorts(ctx, ports); code(err) != "operation_conflict" {
		t.Fatalf("collision: %v", err)
	}
	free, err := ReservePorts(ctx, ports[:1])
	if err != nil {
		t.Fatal(err)
	}
	free()
	release()
	free, err = ReservePorts(ctx, ports)
	if err != nil {
		t.Fatal(err)
	}
	free()
}

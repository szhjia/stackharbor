package supervisor

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/observe"
	"github.com/szhjia/stackharbor/internal/runner"
)

func waitForLaunch(t *testing.T, ctx context.Context, condition func() bool) {
	t.Helper()
	for !condition() {
		select {
		case <-ctx.Done():
			t.Fatal("launch condition not reached", ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestConcurrentConsumersShareLaunchAndCancellation(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	defer stop()
	var ready atomic.Bool
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer probe.Close()
	db := service("app/db")
	db.Ready = &model.ReadyProbe{HTTP: probe.URL}
	a, b := service("app/a", db.ID), service("app/b", db.ID)
	s, f := setup(t, db, a, b)
	backend := NewControlBackend(s, control.Identity{})
	req := control.PlanRequest{Action: "release-start", Targets: []string{string(b.ID)}}
	before, err := backend.PlanState(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- s.Start(child, []model.ServiceID{a.ID}) }()
	waitForLaunch(t, ctx, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.entries[db.ID].handle != nil })
	go func() { _, err := backend.Execute(ctx, req, before); second <- err }()
	waitForLaunch(t, ctx, func() bool {
		select {
		case err := <-second:
			t.Fatalf("second did not join: %v", err)
		default:
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.entries[db.ID].startUsers == 2 && s.entries[b.ID].state == "waiting"
	})
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.mu.Lock()
	count, early := f.starts[db.ID], f.starts[b.ID]
	f.mu.Unlock()
	if count != 1 || early != 0 {
		t.Fatalf("db=%d premature downstream=%d", count, early)
	}
	ready.Store(true)
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.starts[db.ID] != 1 || f.starts[b.ID] != 1 || f.starts[a.ID] != 0 {
		t.Fatal(f.starts)
	}
}

func TestPlanRefusesReplacedSharedDependency(t *testing.T) {
	s, _ := setup(t, service("app/db"), service("app/b", "app/db"))
	b := NewControlBackend(s, control.Identity{})
	req := control.PlanRequest{Action: "release-start", Targets: []string{"app/b"}}
	ctx := t.Context()
	db := []model.ServiceID{"app/db"}
	if err := s.Start(ctx, db); err != nil {
		t.Fatal(err)
	}
	p, err := b.PlanState(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Restart(ctx, db); err != nil {
		t.Fatal(err)
	}
	var api *control.APIError
	if _, err = b.Execute(ctx, req, p); !errors.As(err, &api) || api.Code != "plan_conflict" {
		t.Fatalf("replaced generation accepted: %v", err)
	}
}

func TestLegacyDockerDependencySharedDuringReadiness(t *testing.T) {
	s, _, calls := resourceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer probe.Close()
	a, b := service("app/a"), service("app/b")
	a.Ready = &model.ReadyProbe{HTTP: probe.URL}
	a.DockerDependsOn = []string{"db"}
	b.DockerDependsOn = []string{"db"}
	root := filepath.Dir(s.docker.File)
	fake := &fakeRunner{starts: map[model.ServiceID]int{}, handles: map[model.ServiceID]*fakeHandle{}}
	shared, err := newManuallySampledSession(model.Workspace{Root: root, Projects: []model.Project{{ID: "app", Services: []model.Service{a, b}}}}, fake, observe.NewPortProbe(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Shutdown(context.Background())
	backend := NewControlBackend(shared, control.Identity{})
	start := func(ctx context.Context, id string) error {
		req := control.PlanRequest{Action: "start", Targets: []string{id}}
		p, err := backend.PlanState(ctx, req)
		if err != nil {
			return err
		}
		_, err = backend.Execute(ctx, req, p)
		return err
	}
	first, cancelFirst := context.WithCancel(ctx)
	defer cancelFirst()
	finished := make(chan error, 1)
	go func() { finished <- start(first, string(a.ID)) }()
	waitForLaunch(t, ctx, func() bool { shared.mu.Lock(); defer shared.mu.Unlock(); return shared.entries[a.ID].handle != nil })
	if err := start(ctx, string(b.ID)); err != nil {
		t.Fatal(err)
	}
	cancelFirst()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(raw), " up ") != 1 {
		t.Fatalf("expected one up: %v %s", err, raw)
	}
}

type failingBranch struct{ *fakeRunner }

func (f failingBranch) Start(ctx context.Context, spec model.Service, out func(string, string)) (runner.Handle, error) {
	if spec.ID == "app/bad" {
		return nil, errors.New("fixture failure")
	}
	return f.fakeRunner.Start(ctx, spec, out)
}

func TestFailedBranchDoesNotCancelSibling(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, f := setup(t, service("app/bad"), service("app/good"))
	s.runner = failingBranch{f}
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx, []model.ServiceID{"app/bad"}) }()
	if err := s.Start(ctx, []model.ServiceID{"app/good"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("failure not reported")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries["app/good"].state != "running" {
		t.Fatal("sibling not running")
	}
}

func TestPortReservedAcrossSessionsBeforeChildBinds(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	spec := service("app/api")
	spec.Ports = []model.Port{{Number: port}}
	a, _ := setup(t, spec)
	b, f := setup(t, spec)
	ctx := t.Context()
	ids := []model.ServiceID{spec.ID}
	// The fake process deliberately hasn't opened its listener yet.
	if err := a.Start(ctx, ids); err != nil {
		t.Fatal(err)
	}
	var conflict *control.APIError
	if err := b.Start(ctx, ids); !errors.As(err, &conflict) || conflict.Code != "operation_conflict" {
		t.Fatalf("expected reservation conflict, got %v", err)
	}
	if f.starts[spec.ID] != 0 {
		t.Fatal("second child launched despite reservation")
	}
	if err := a.Stop(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(ctx, ids); err != nil {
		t.Fatal(err)
	}
}

package sessionhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/model"
)

func TestRemoteStartAndStopWhileAnotherProjectAwaitsReadiness(t *testing.T) {
	t.Setenv("STACKHARBOR_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	probing := make(chan struct{}, 1)
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case probing <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer probe.Close()
	root := t.TempDir()
	project := func(name string, ready *model.ReadyProbe) model.Project {
		return model.Project{ID: name, Services: []model.Service{{
			Version: 2, Kind: "service", ID: model.ServiceID(name + "/service/api"), ProjectID: name, Key: "api", Cwd: root,
			Command: []string{"/bin/sleep", "60"}, Ready: ready, Stop: model.StopPolicy{Signal: "TERM", Timeout: time.Second},
		}}}
	}
	slow := project("slow", &model.ReadyProbe{HTTP: probe.URL, Timeout: 40 * time.Second})
	fast := project("fast", nil)
	w := model.Workspace{Root: root, Version: 2, Projects: []model.Project{slow, fast}}
	h, err := New(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(context.Background())
	r, err := NewRemote(ctx, w, h.SessionInfo())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown(context.Background())
	a, b := []model.ServiceID{slow.Services[0].ID}, []model.ServiceID{fast.Services[0].ID}
	first := make(chan error, 1)
	go func() { first <- r.Start(ctx, a) }()
	select {
	case <-probing:
	case err := <-first:
		t.Fatalf("slow start ended before readiness check: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := r.Start(ctx, b); err != nil {
		t.Fatal("independent start", err)
	}
	assertStates := func(wantSlow string) {
		t.Helper()
		states := map[model.ServiceID]string{}
		for _, svc := range h.Controller().Snapshot().Services {
			states[svc.Spec.ID] = svc.State
		}
		if states[a[0]] != wantSlow || states[b[0]] != "started" {
			t.Fatalf("unexpected states: %v", states)
		}
	}
	assertStates("starting")
	if err := r.Start(ctx, a); err == nil || ctx.Err() != nil {
		t.Fatalf("duplicate wasn't rejected promptly: %v", err)
	}
	select {
	case err := <-first:
		t.Fatalf("slow start ended prematurely: %v", err)
	default:
	}
	if err := r.Stop(ctx, a); err != nil {
		t.Fatal("stop during startup", err)
	}
	select {
	case err := <-first:
		if err == nil {
			t.Fatal("interrupted start reported success")
		}
	case <-ctx.Done():
		t.Fatal("interrupted start still pending")
	}
	assertStates("stopped")
}

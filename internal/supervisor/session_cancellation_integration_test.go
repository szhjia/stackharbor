package supervisor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
	"github.com/szhjia/stackharbor/internal/runner"
)

func TestCancelStartupKeepsReadyProcessAndCleansUnreadyProcess(t *testing.T) {
	probeCalled := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case probeCalled <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	ready := service("app/ready")
	unready := service("app/unready", ready.ID)
	ready.Cwd = t.TempDir()
	ready.Command = []string{"/bin/sleep", "60"}
	unready.Cwd, unready.Command = ready.Cwd, ready.Command
	unready.Ready = &model.ReadyProbe{HTTP: server.URL}
	s, _ := setup(t, ready, unready)
	reader := process.NewReader()
	s.runner = runner.NewLocal(reader)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	backend := NewControlBackend(s, control.Identity{})
	request := control.PlanRequest{Action: "start", Targets: []string{string(unready.ID)}}
	plan, err := backend.PlanState(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		results []control.TargetResult
		err     error
	}
	launchCtx, cancelLaunch := context.WithCancel(ctx)
	defer cancelLaunch()
	finished := make(chan outcome, 1)
	go func() {
		results, err := backend.Execute(launchCtx, request, plan)
		finished <- outcome{results, err}
	}()
	select {
	case <-probeCalled:
	case result := <-finished:
		t.Fatalf("startup finished before the unready process was probed: %v", result.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	services := func() map[model.ServiceID]model.ServiceSnapshot {
		out := map[model.ServiceID]model.ServiceSnapshot{}
		for _, snapshot := range s.Snapshot().Services {
			out[snapshot.Spec.ID] = snapshot
		}
		return out
	}
	before := services()
	if len(before[ready.ID].Owned) != 1 || len(before[unready.ID].Owned) != 1 {
		t.Fatalf("both subprocesses must have verified identities: %+v", before)
	}
	s.mu.Lock()
	unreadyWait := s.entries[unready.ID].ready
	s.mu.Unlock()
	cancelLaunch()
	result := <-finished
	if !errors.Is(result.err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", result.err)
	}
	states := map[string]string{}
	for _, row := range result.results {
		states[row.Target] = row.State
	}
	if states[string(ready.ID)] != "succeeded" || states[string(unready.ID)] != "canceled" {
		t.Fatalf("incorrect target outcomes: %v", states)
	}
	select {
	case <-unreadyWait:
	case <-ctx.Done():
		t.Fatal("canceled service never resolved its startup state")
	}
	after := services()
	if got := after[unready.ID]; got.State != "failed" || len(got.Owned) != 0 {
		t.Fatalf("canceled launch retained a process or pending state: %+v", got)
	}
	canceledIdentity := before[unready.ID].Owned[0]
	if info, err := reader.Read(ctx, canceledIdentity.PID); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cannot verify canceled process exited: %v", err)
	} else if err == nil && info.Identity == canceledIdentity && process.Live(info) {
		t.Fatalf("canceled process still alive: %+v", info)
	}
	identity := before[ready.ID].Owned[0]
	info, err := reader.Read(ctx, identity.PID)
	if err != nil || info.Identity != identity || !process.Live(info) || after[ready.ID].State != "running" {
		t.Fatalf("ready process was lost on cancellation: process=%+v state=%s err=%v", info, after[ready.ID].State, err)
	}
}

package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/sessionapi"
	"github.com/szhjia/stackharbor/internal/supervisor"
)

func isolatedHome(t *testing.T) string {
	dir, err := os.MkdirTemp("/private/tmp", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	for _, key := range []string{"STACKHARBOR_CACHE_DIR", "STACKHARBOR_ENGINE_RUNTIME_DIR", "STACKHARBOR_ENGINE_STATE_DIR"} {
		t.Setenv(key, "")
	}
	return dir
}

func TestOldDefaultCatalogueRetainsRecovery(t *testing.T) {
	home := isolatedHome(t)
	old := filepath.Join(home, "Library/Caches/stackharbor")
	next := filepath.Join(home, "Library/Application Support/stackharbor")
	dir := privateTemp(t)
	w := newWorkspaceState(OpenRequest{Root: home, Namespace: old, Workspace: "profile.yaml"})
	w.Mutation = true
	doc := catalogue{Version: 1, Workspaces: map[string]*workspaceState{workspaceKey(old, home): w}}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "workspaces.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := readState(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry := store.entries[workspaceKey(next, home)]
	if entry == nil || !entry.RecoveryRequired || entry.Record.Namespace != next || entry.Record.Workspace != "profile.yaml" {
		t.Fatal(entry)
	}
	if err = store.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if _, err = readState(dir); err != nil {
		t.Fatal(err)
	}
}

func TestPreviousEngineLockPreventsParallelStart(t *testing.T) {
	home := isolatedHome(t)
	dir := filepath.Join(home, "Library/Caches/stackharbor/engine-run")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "engine.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if checkPreviousEngine() == nil {
		t.Fatal("ignored old lock")
	}
}

func TestManagedControlSurvivesCachePurge(t *testing.T) {
	home := isolatedHome(t)
	cache := filepath.Join(home, "Library/Caches/stackharbor")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, Options{}) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	connect := func() *Client {
		for {
			c, err := Connect(ctx)
			if err == nil {
				return c
			}
			select {
			case err := <-done:
				done <- err
				t.Fatal("engine exited", err)
			case <-ctx.Done():
				t.Fatal(err)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	c := connect()
	req := OpenRequest{Root: registered(t), Environment: []string{"PATH=/usr/bin:/bin"}}
	info, err := c.Open(ctx, req)
	c.Close()
	if err != nil {
		t.Fatal(err)
	}
	if info.CacheDir != filepath.Join(home, "Library/Application Support/stackharbor") {
		t.Fatal(info)
	}
	action := func(name string) {
		t.Helper()
		api, err := sessionapi.Connect(ctx, info)
		if err != nil {
			t.Fatal(err)
		}
		defer api.Close()
		plan, err := api.Plan(ctx, control.PlanRequest{Action: name, Targets: []string{"demo/service/api"}})
		if err != nil {
			t.Fatal(err)
		}
		op, err := api.Submit(ctx, control.SubmitRequest{PlanID: plan.ID, IdempotencyKey: control.NewIdempotencyKey(plan.ID)})
		for err == nil && (op.State == "queued" || op.State == "running" || op.State == "accepted") {
			time.Sleep(25 * time.Millisecond)
			op, err = api.Operation(ctx, op.ID)
		}
		if err != nil || op.State != "succeeded" {
			t.Fatalf("%s: %+v %v %v", name, op, op.Error, err)
		}
	}
	action("start")
	if err = os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}
	c = connect()
	defer c.Close()
	again, err := c.Open(ctx, req)
	if err != nil || again.SessionID != info.SessionID {
		t.Fatal(again, err)
	}
	if found, ok, err := supervisor.SessionForRoot(req.Root); err != nil || !ok || found.SessionID != info.SessionID {
		t.Fatal(found, err)
	}
	action("stop")
	action("start")
	action("stop")
}

func TestPurgedCacheWithLinkedLibraryStillBlocksOpen(t *testing.T) {
	home := isolatedHome(t)
	real := privateTemp(t)
	if err := os.Symlink(real, filepath.Join(home, "Library")); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(real, "Caches/stackharbor")
	root := registered(t)
	w := newWorkspaceState(OpenRequest{Root: root, Namespace: old, Workspace: "profile.yaml"})
	w.Mutation = true
	data, err := json.Marshal(catalogue{Version: 1, Workspaces: map[string]*workspaceState{workspaceKey(old, root): w}})
	if err != nil {
		t.Fatal(err)
	}
	s := testServer(t)
	dir := s.state.directory
	if err := os.WriteFile(filepath.Join(dir, "workspaces.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	s.state, err = readState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("retired namespace recreated: %v", err)
	}
	if err := s.state.saveLocked(); err != nil {
		t.Fatal(err)
	}
	s.state, err = readState(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Open(context.Background(), OpenRequest{Root: root})
	if api, ok := err.(*control.APIError); !ok || api.Code != "recovery_conflict" {
		t.Fatalf("expected recovery gate, got %v", err)
	}
}

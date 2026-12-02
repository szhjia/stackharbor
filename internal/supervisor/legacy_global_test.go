package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/runner"
)

type failedRestoreRunner struct{ delegate *fakeRunner }

func (r failedRestoreRunner) Start(ctx context.Context, spec model.Service, out func(string, string)) (runner.Handle, error) {
	r.delegate.mu.Lock()
	fail := spec.ID == "app/side" && r.delegate.starts[spec.ID] > 0
	r.delegate.mu.Unlock()
	if fail {
		return nil, errors.New("fixture restore failed")
	}
	return r.delegate.Start(ctx, spec, out)
}

func TestLegacyGlobalActionsIncludeSharedDockerConsumers(t *testing.T) {
	cases := []struct {
		version int
		action  string
	}{
		{1, "all-stop"},
		{1, "all-restart"},
		{1, "restore-fails"},
		{1, "direct-restart"},
		{2, "all-stop"},
		{2, "all-restart"},
	}
	for _, tc := range cases {
		action := tc.action
		t.Run(fmt.Sprintf("workspace-v%d/%s", tc.version, action), func(t *testing.T) {
			root := t.TempDir()
			script := `#!/bin/sh
case "$1" in info) printf '"fixture-daemon"'; exit;; esac
case "$*" in *' config '*) printf '{"name":"fixture-project"}';exit;; esac
printf '%s\n' "$*" >> "$SH_LEGACY_CALLS"
case "$*" in *' ps '*) printf '[{"ID":"fixture-db","Service":"db","State":"running"},{"ID":"fixture-cache","Service":"cache","State":"running"}]';; esac
`
			for name, body := range map[string]string{"docker": script, "compose.yaml": "services:\n  db: {image: redis}\n  cache: {image: redis}\n"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("SH_LEGACY_CALLS", filepath.Join(root, "calls"))
			t.Setenv("STACKHARBOR_CACHE_DIR", t.TempDir())
			no := false
			api, side, idle, observer := service("app/api"), service("app/side"), service("app/idle"), service("app/observer")
			api.DockerDependsOn = []string{"db"}
			side.DockerDependsOn = []string{"db", "cache"}
			idle.DockerDependsOn, observer.DockerDependsOn = []string{"db"}, []string{"db"}
			leaf := service("app/leaf", side.ID)
			observer.Control = "observe"
			nodes := []model.Service{api, side, leaf, idle, observer}
			for i := range nodes {
				if nodes[i].ID != api.ID {
					nodes[i].AllActions = &no
				}
			}
			if action == "all-restart" {
				idleLegacy := service("app/legacy-idle")
				idleLegacy.DockerDependsOn = []string{"db"}
				nodes = append(nodes, idleLegacy)
			}
			projects := []model.Project{{ID: "app", Services: nodes}}
			if tc.version == 2 {
				ui := service("new/service/ui")
				ui.ProjectID, ui.Kind, ui.Version, ui.AllActions = "new", "service", 2, &no
				if action == "all-restart" {
					ui.AllActions = nil // an idle v2 direct target is excluded from restart
				}
				projects = append(projects, model.Project{ID: "new", Services: []model.Service{ui}})
			}
			f := &fakeRunner{starts: map[model.ServiceID]int{}, handles: map[model.ServiceID]*fakeHandle{}}
			s, err := newManuallySampledSession(model.Workspace{Root: root, Version: tc.version, Projects: projects}, f, &countingPorts{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
			if err := s.Start(context.Background(), []model.ServiceID{api.ID, leaf.ID}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.mu.Lock()
			s.entries[observer.ID].state, s.entries[observer.ID].cancel = "waiting", cancel
			s.mu.Unlock()
			if action == "restore-fails" {
				s.runner = failedRestoreRunner{f}
			}
			req := control.PlanRequest{Action: action}
			if action == "restore-fails" {
				req.Action = "all-restart"
			}
			b := NewControlBackend(s, control.Identity{})
			plan, err := b.PlanState(context.Background(), req)
			if action == "direct-restart" {
				req = control.PlanRequest{Action: "docker-restart", Targets: []string{"db"}}
				plan, err = b.PlanState(context.Background(), req)
			}
			stopping := []string{"app/api", "app/leaf", "app/side"}
			if action == "all-restart" {
				stopping = []string{"app/api", "app/leaf", "app/legacy-idle", "app/side"}
			}
			want := slices.Clone(stopping)
			if action == "direct-restart" {
				want = append(want, "db")
			}
			if err != nil || !slices.Equal(plan.Affected, want) {
				t.Fatalf("missing shared consumers: %v want=%v err=%v", plan.Affected, want, err)
			}
			if plan.Stop == nil || !slices.Equal(plan.Stop.Nodes, stopping) || len(plan.Stop.Containers) != 1 {
				t.Fatalf("wrong physical stop scope: %+v", plan.Stop)
			}
			if action != "direct-restart" && !slices.Contains(plan.Warnings, "Stop legacy Compose services: db") {
				t.Fatalf("legacy Compose stop missing from plan: %v", plan.Warnings)
			}
			planned, err := os.ReadFile(filepath.Join(root, "calls"))
			if err != nil || strings.Contains(string(planned), " stop ") || strings.Contains(string(planned), " up ") {
				t.Fatalf("planning mutated Docker: %s %v", planned, err)
			}
			results, err := b.Execute(context.Background(), req, plan)
			if (err != nil) != (action == "restore-fails") {
				t.Fatalf("wrong overall result: %+v %v", results, err)
			}
			if len(results) != len(want) {
				t.Fatalf("results differ from plan: %+v", results)
			}
			calls, err := os.ReadFile(filepath.Join(root, "calls"))
			if err != nil || !strings.Contains(string(calls), " stop --timeout 15 db\n") {
				t.Fatalf("legacy Compose DB was not stopped: %s %v", calls, err)
			}
			for i, result := range results {
				state := "succeeded"
				if action == "restore-fails" && result.Target != "app/api" {
					state = "failed"
				}
				if result.Target != want[i] || result.State != state {
					t.Errorf("unexpected target result: %+v", result)
				}
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if !slices.Contains(f.stops, "app/side") || !slices.Contains(f.stops, "app/leaf") || f.starts[idle.ID] != 0 {
				t.Errorf("incorrect stop/start scope: %v %v", f.stops, f.starts)
			}
			if action == "all-restart" && (f.starts["app/legacy-idle"] != 1 || f.starts["new/service/ui"] != 0) {
				t.Errorf("idle restart membership was not selected by node protocol: %v", f.starts)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, id := range []model.ServiceID{api.ID, side.ID, leaf.ID} {
				wantState := "running"
				if action == "all-stop" {
					wantState = "stopped"
				} else if action == "restore-fails" && id != api.ID {
					wantState = "failed"
					if id == leaf.ID {
						wantState = "blocked"
					}
				}
				if s.entries[id].state != wantState {
					t.Errorf("%s left %s; want %s", id, s.entries[id].state, wantState)
				}
			}
			if ctx.Err() != nil || s.entries[observer.ID].gen != 0 || s.entries[observer.ID].state != "waiting" {
				t.Error("observe-only consumer changed")
			}
		})
	}
}

func TestMixedGlobalStopRejectsOnlyPhysicalComposeAliases(t *testing.T) {
	for _, project := range []string{"shared", "separate"} {
		t.Run(project, func(t *testing.T) {
			root := t.TempDir()
			compose := filepath.Join(root, "compose.yaml")
			if err := os.WriteFile(compose, []byte("services: {db: {image: db}}"), 0600); err != nil {
				t.Fatal(err)
			}
			script := `#!/bin/sh
set -eu
if [ "$1" = info ]; then printf '"fixture-daemon"'; exit; fi
project=shared
while [ "$#" -gt 0 ]; do
 case "$1" in
  -p) project=$2; shift;;
  config) printf '{"name":"%s","services":{"db":{"image":"db"}}}' "$project"; exit;;
  ps) printf '[{"ID":"%s-db","Service":"db","State":"running"}]' "$project"; exit;;
 esac
 shift
done
exit 1
`
			if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("STACKHARBOR_CACHE_DIR", t.TempDir())
			app := service("app/api")
			app.DockerDependsOn = []string{"db"}
			resource := model.Service{ID: "resource/db", Kind: "resource", Version: 2,
				Resource: &model.ResourceSpec{Adapter: "compose", File: compose, Project: project, Service: "db", Control: "observe", Lifetime: "persistent"}}
			s, err := newManuallySampledSession(model.Workspace{Root: root, Version: 2,
				Projects: []model.Project{{ID: "app", Services: []model.Service{app, resource}}}}, &fakeRunner{}, &countingPorts{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
			plan, err := NewControlBackend(s, control.Identity{}).PlanState(t.Context(), control.PlanRequest{Action: "all-stop"})
			if project == "shared" {
				var api *control.APIError
				if !errors.As(err, &api) || api.Code != "plan_conflict" || !strings.Contains(api.Message, "same service") {
					t.Fatalf("want overlap refusal, got %v", err)
				}
			} else if err != nil || plan.Stop == nil || len(plan.Stop.Containers) != 1 {
				t.Fatalf("distinct Compose project was not eligible: %+v %v", plan, err)
			}
		})
	}
}

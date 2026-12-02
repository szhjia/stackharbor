package sessionhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
)

func TestTerminalControlUsesActualSharedStopScope(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "v2"
		if legacy {
			name = "v1-consumer"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			fixture, ns := t.TempDir(), t.TempDir()
			calls := filepath.Join(fixture, "calls")
			health := filepath.Join(fixture, "health")
			replica := filepath.Join(fixture, "replica")
			if err := os.WriteFile(health, []byte("healthy"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(replica, []byte("1"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("SH_IMPACT_DOCKER_CALLS", calls)
			t.Setenv("SH_IMPACT_DOCKER_ID", filepath.Base(fixture)+name)
			t.Setenv("SH_IMPACT_DOCKER_HEALTH", health)
			t.Setenv("SH_IMPACT_DOCKER_REPLICA", replica)
			t.Setenv("PATH", fixture+string(os.PathListSeparator)+os.Getenv("PATH"))
			script := `#!/bin/sh
set -eu
if [ "$1" = info ]; then printf '"%s"' "$SH_IMPACT_DOCKER_ID"; exit; fi
case " $* " in
 *' config '*) printf '{"name":"shared-fixture","services":{"db":{"image":"db","healthcheck":{"test":["CMD","true"]}}}}';;
 *' ps '*com.docker.compose.oneoff*)
   printf '%064d running\n' "$(cat "$SH_IMPACT_DOCKER_REPLICA")"
   # The health check converges without a container restart.
   printf healthy > "$SH_IMPACT_DOCKER_HEALTH";;
 *' ps '*) printf '[{"ID":"%064d","Service":"db","State":"running","Health":"%s"}]' "$(cat "$SH_IMPACT_DOCKER_REPLICA")" "$(cat "$SH_IMPACT_DOCKER_HEALTH")";;
 *' up '*)
   if [ "$(cat "$SH_IMPACT_DOCKER_HEALTH")" = starting ]; then
     printf 2 > "$SH_IMPACT_DOCKER_REPLICA"
     printf healthy > "$SH_IMPACT_DOCKER_HEALTH"
   fi;;
 *' stop '*) printf '%s\n' "$*" >> "$SH_IMPACT_DOCKER_CALLS";;
 *) exit 1;;
esac
`
			if err := os.WriteFile(filepath.Join(fixture, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			newHost := func(consumer bool) *Host {
				t.Helper()
				root := t.TempDir()
				file := filepath.Join(root, "compose.yaml")
				if err := os.WriteFile(file, []byte("services:\n  db: {image: db}\n"), 0600); err != nil {
					t.Fatal(err)
				}
				proc := model.Service{ID: "app/api", ProjectID: "app", Kind: "service", Version: 2,
					Cwd: root, Command: []string{"/bin/sleep", "60"}, Stop: model.StopPolicy{TimeoutSeconds: 1}}
				resource := model.Service{ID: "resource/db", ProjectID: "app", Kind: "resource", Version: 2,
					Resource: &model.ResourceSpec{Adapter: "compose", File: file, Project: "shared-fixture", Service: "db", Available: "running", Control: "managed", Lifetime: "persistent"}}
				if consumer {
					proc.ID = "app/worker"
					resource.Resource.Control = "observe"
				} else {
					resource.Resource.Available = "healthy"
				}
				version := 2
				var specs []model.Service
				if legacy && consumer {
					proc.Version, version = 1, 1
					proc.DockerDependsOn = []string{"db"}
					specs = []model.Service{proc}
				} else {
					proc.DependsOn = []model.ServiceID{resource.ID}
					proc.Requires = []model.Requirement{{Node: resource.ID, Condition: "available"}}
					specs = []model.Service{proc, resource}
				}
				h, err := NewWithOptions(ctx, model.Workspace{Root: root, Version: version,
					Projects: []model.Project{{ID: "app", Services: specs}}}, Options{Namespace: ns, ExternalObservation: true})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
					defer stop()
					if err := h.Close(cleanup); err != nil {
						t.Error(err)
					}
				})
				if err := h.Controller().Start(ctx, []model.ServiceID{proc.ID}); err != nil {
					t.Fatal(err)
				}
				return h
			}
			owner, consumer := newHost(false), newHost(true)
			local := owner.Controller()
			remote, err := NewRemote(ctx, model.Workspace{}, owner.SessionInfo())
			if err != nil {
				t.Fatal(err)
			}
			defer remote.Shutdown(ctx)
			if err := local.Restart(ctx, []model.ServiceID{"app/api"}); err != nil {
				t.Fatalf("restarting app should reuse healthy dependency: %v", err)
			}
			if err := os.WriteFile(health, []byte("starting"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := remote.Restart(ctx, []model.ServiceID{"app/api"}); err != nil {
				t.Fatalf("restarting app should wait for the existing dependency: %v", err)
			}
			if id, err := os.ReadFile(replica); err != nil || string(id) != "1" {
				t.Fatalf("app restart replaced the shared replica: %q, %v", id, err)
			}
			if state, err := os.ReadFile(health); err != nil || string(state) != "healthy" {
				t.Fatalf("app restart skipped dependency readiness: %q, %v", state, err)
			}
			target := []model.ServiceID{"resource/db"}
			for _, attempt := range []struct {
				name string
				stop func(context.Context, []model.ServiceID) error
			}{{"local TUI", local.Stop}, {"remote TUI", remote.Stop}} {
				err = attempt.stop(ctx, target)
				var api *control.APIError
				if !errors.As(err, &api) || api.Code != "shared_resource_conflict" || !strings.Contains(api.Message, "app/worker") {
					t.Fatalf("%s stop result: %v", attempt.name, err)
				}
			}
			if _, err := os.Stat(calls); !os.IsNotExist(err) {
				t.Fatalf("blocked stop reached Docker: %v", err)
			}
			if err := consumer.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if err := local.Stop(ctx, target); err != nil {
				t.Fatalf("stop with no active consumers: %v", err)
			}
			raw, err := os.ReadFile(calls)
			if err != nil || strings.Count(string(raw), "stop --timeout 15 db") != 1 {
				t.Fatalf("Docker calls = %q, %v", raw, err)
			}
		})
	}
}

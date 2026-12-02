package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/model"
)

func TestDelayedDockerObservationKeepsStartupIdentity(t *testing.T) {
	for _, mode := range []string{"legacy", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			compose := filepath.Join(root, "compose.yaml")
			entered := filepath.Join(root, "entered")
			release := filepath.Join(root, "release")
			t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("SH_OBSERVATION_MODE", mode)
			t.Setenv("SH_OBSERVATION_GATE", filepath.Join(root, "gate"))
			t.Setenv("SH_OBSERVATION_ENTERED", entered)
			t.Setenv("SH_OBSERVATION_RELEASE", release)
			script := `#!/bin/sh
case "$1" in
 info) printf '"observation-daemon"'; exit;;
 stats) exit 0;;
esac
case "$*" in
 *' config '*) printf '{"name":"observation-fixture","services":{"db":{"image":"postgres"}}}'; exit;;
 *' ps '*)
   if [ "$SH_OBSERVATION_MODE" = explicit ]; then
     case "$*" in
       *' -p observation-fixture '*) ;;
       *) printf '[]'; exit;;
     esac
   fi
   if mkdir "$SH_OBSERVATION_GATE" 2>/dev/null; then
     : > "$SH_OBSERVATION_ENTERED"
     while [ ! -f "$SH_OBSERVATION_RELEASE" ]; do sleep 0.01; done
     printf '[{"ID":"old-db","Service":"db","State":"running"}]'
   else
     printf '[{"ID":"started-db","Service":"db","State":"running"}]'
   fi
   exit;;
 *' up '*) exit 0;;
 *) exit 1;;
esac
`
			if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(compose, []byte("services:\n  db: {image: postgres}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			consumer := service("app/api")
			w := model.Workspace{Root: root, Version: 1}
			var nodes []model.Service
			var resourceID model.ServiceID
			if mode == "legacy" {
				consumer.DockerDependsOn = []string{"db"}
			} else {
				resourceID = "resource/db"
				w.Version = 2
				consumer.DependsOn = []model.ServiceID{resourceID}
				nodes = append(nodes, model.Service{ID: resourceID, ProjectID: "app", Kind: "resource", Resource: &model.ResourceSpec{File: compose, Project: "observation-fixture", Service: "db", Available: "running", Control: "managed", Lifetime: "persistent"}})
			}
			w.Projects = []model.Project{{ID: "app", Services: append(nodes, consumer)}}
			runner := &fakeRunner{starts: map[model.ServiceID]int{}, handles: map[model.ServiceID]*fakeHandle{}}
			s, err := NewWithOptions(w, runner, &countingPorts{}, nil, SessionOptions{Namespace: t.TempDir(), ExternalObservation: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			sampled := make(chan struct{})
			go func() {
				defer close(sampled)
				s.Observe(ctx)
			}()
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				if _, err := os.Stat(entered); err == nil {
					break
				}
				select {
				case <-sampled:
					t.Fatal("periodic sample finished before reaching the delayed observation")
				case <-ctx.Done():
					t.Fatal("periodic sample did not reach the delayed observation", ctx.Err())
				case <-tick.C:
				}
			}
			if err := s.Start(ctx, []model.ServiceID{consumer.ID}); err != nil {
				t.Fatal(err)
			}
			assertFresh := func() {
				t.Helper()
				snapshot := s.Snapshot()
				if len(snapshot.Docker) != 1 || snapshot.Docker[0].ID != "started-db" {
					t.Fatalf("lost the startup's container identity: %+v", snapshot.Docker)
				}
				for _, node := range snapshot.Services {
					if node.Spec.ID == resourceID && node.State != "available" {
						t.Fatalf("lost verified readiness: %+v", node)
					}
				}
			}
			assertFresh()
			if err := os.WriteFile(release, nil, 0600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-sampled:
			case <-ctx.Done():
				t.Fatal("sample did not complete", ctx.Err())
			}
			assertFresh()
		})
	}
}

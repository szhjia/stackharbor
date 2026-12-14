package tui

import (
	"testing"

	"github.com/szhjia/stackharbor/internal/model"
)

func TestProjectStatusSeparatesCompletedPrerequisitesFromServices(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		task, api, worker, want string
	}{
		{"all services active", "succeeded", "running", "started", "running"},
		{"services stopped after completed migration", "succeeded", "stopped", "stopped", "stopped"},
		{"default service missing", "succeeded", "started", "stopped", "failed"},
		{"waiting for another service", "succeeded", "started", "waiting", "starting"},
		{"readiness probe failed", "succeeded", "running", "unready", "failed"},
		{"shutting down", "succeeded", "stopping", "stopped", "running"},
		{"migration failed", "failed", "running", "started", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{snapshot: model.Snapshot{Services: []model.ServiceSnapshot{
				{Spec: model.Service{ID: "app/task/migrate", ProjectID: "app", Kind: "task"}, State: tc.task},
				{Spec: model.Service{ID: "app/service/api", ProjectID: "app", Kind: "service"}, State: tc.api},
				{Spec: model.Service{ID: "app/service/worker", ProjectID: "app", Kind: "service"}, State: tc.worker},
			}}}
			if got, _ := m.aggregateState("app"); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProjectStatusUsesDefaultServicesWhenPreviewIsOptional(t *testing.T) {
	onDemand := false
	dev := model.Service{ID: "admin/service/dev", ProjectID: "admin", Kind: "service"}
	preview := model.Service{ID: "admin/service/preview", ProjectID: "admin", Kind: "service", AllActions: &onDemand}
	for _, tc := range []struct {
		name, devState, previewState, want string
		previewOnly                        bool
	}{
		{name: "preview idle", devState: "running", previewState: "stopped", want: "running"},
		{name: "preview failed", devState: "running", previewState: "failed", want: "running"},
		{name: "preview running on its own", devState: "stopped", previewState: "running", want: "stopped"},
		{name: "only on-demand services registered", previewState: "running", want: "running", previewOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			services := []model.ServiceSnapshot{{Spec: preview, State: tc.previewState}}
			if !tc.previewOnly {
				services = append(services, model.ServiceSnapshot{Spec: dev, State: tc.devState})
			}
			m := Model{snapshot: model.Snapshot{Services: services}}
			if got, _ := m.aggregateState("admin"); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

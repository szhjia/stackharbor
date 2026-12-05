package observe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
)

type sharedPortReader struct {
	mu sync.Mutex
	id model.ProcessIdentity
}

func (r *sharedPortReader) List(context.Context) ([]process.Info, error) { return nil, nil }
func (r *sharedPortReader) Read(context.Context, int32) (process.Info, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return process.Info{Identity: r.id}, nil
}
func TestSharedPortsCacheRawListenersAndProjectEachWorkspace(t *testing.T) {
	id := model.ProcessIdentity{PID: 123, CreatedMillis: 10}
	reader := &sharedPortReader{id: id}
	calls := 0
	probe := &sharedPortProbe{ttl: func() time.Duration { return time.Hour }, reader: process.NewSharedReader(reader, func() time.Duration { return time.Hour }), raw: func(context.Context) listenerSnapshot {
		calls++
		return listenerSnapshot{known: true, listeners: map[int][]model.Listener{8080: {{PID: id.PID, Command: "app"}}, 9090: {{PID: 999, Command: "other"}}}}
	}}
	first := probe.Observe(context.Background(), nil, []model.ProcessIdentity{id})
	if len(first) != 1 || first[0].Port != 8080 || first[0].Status != "owned" {
		t.Fatalf("first projection: %+v", first)
	}
	first[0].Listeners[0].Command = "mutated"
	second := probe.Observe(context.Background(), []model.Port{{Number: 8080}, {Number: 9090}}, nil)
	if len(second) != 2 || second[0].Status != "external" || second[0].Listeners[0].Command != "app" || second[1].Status != "external" {
		t.Fatalf("workspace leaked ownership: %+v", second)
	}
	reader.mu.Lock()
	reader.id.CreatedMillis++
	reader.mu.Unlock()
	third := probe.Observe(context.Background(), []model.Port{{Number: 8080}}, []model.ProcessIdentity{id})
	if len(third) != 1 || third[0].Status != "external" {
		t.Fatalf("stale identity became owned: %+v", third)
	}
	if calls != 1 {
		t.Fatalf("raw scanner invoked %d times", calls)
	}
}

type customSharedProbe struct{ observed, checked int }

func (p *customSharedProbe) Observe(context.Context, []model.Port, []model.ProcessIdentity) []model.PortObservation {
	p.observed++
	return nil
}
func (p *customSharedProbe) CheckStart(context.Context, []model.Port) error { p.checked++; return nil }
func TestSharedPortProbeFreshStartAndCustomProbeFallback(t *testing.T) {
	base := &customSharedProbe{}
	probe := NewSharedPortProbe(base, func() time.Duration { return time.Hour })
	for range 2 {
		probe.Observe(context.Background(), nil, nil)
		if err := probe.CheckStart(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if base.observed != 2 || base.checked != 2 {
		t.Fatalf("unsafe custom caching: %+v", base)
	}
}

func TestSharedPortsRetryAfterFailedObservation(t *testing.T) {
	ports := []model.Port{{Number: 24770}}
	calls := 0
	probe := &sharedPortProbe{
		ttl: func() time.Duration { return time.Hour },
		raw: func(context.Context) listenerSnapshot {
			calls++
			if calls == 1 {
				return listenerSnapshot{reason: context.DeadlineExceeded.Error()}
			}
			return listenerSnapshot{known: true}
		},
	}

	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	rows := probe.Observe(expired, ports, nil)
	if calls != 0 || len(rows) != 1 || rows[0].Status != "unknown" {
		t.Fatalf("expired request started a scan: %+v, %d scans", rows, calls)
	}
	rows = probe.Observe(t.Context(), ports, nil)
	if len(rows) != 1 || rows[0].Status != "unknown" {
		t.Fatalf("failed scan was treated as known: %+v", rows)
	}
	rows = probe.Observe(t.Context(), ports, nil)
	if calls != 2 || len(rows) != 1 || rows[0].Status != "free" {
		t.Fatalf("failed snapshot was reused: %+v, %d scans", rows, calls)
	}
}

func TestFindConflictsScansDeclaredPortsWhileDashboardScanIsPending(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$2" in
  -iTCP:24770,24771) printf 'p999999\ncvite\nn127.0.0.1:24771\n' ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	probe := NewSharedPortProbe(NewPortProbe(), func() time.Duration { return time.Hour }).(*sharedPortProbe)
	probe.raw = func(context.Context) listenerSnapshot {
		close(entered)
		<-release
		return listenerSnapshot{known: true}
	}
	ports := []model.Port{{Number: 24771}, {Number: 24770}, {Number: 24771}}
	go func() {
		defer close(done)
		probe.Observe(t.Context(), ports, nil)
	}()
	defer func() {
		close(release)
		<-done
	}()
	<-entered

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	conflicts, err := FindConflicts(ctx, probe, metricReader{}, ports, nil)
	if err != nil || len(conflicts) != 1 || conflicts[0].Port != 24771 || conflicts[0].Identity.PID != 999999 {
		t.Fatalf("startup did not obtain fresh listener identity: %+v, %v", conflicts, err)
	}
}

func TestFindConflictsRejectsSilentScannerFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte("#!/bin/sh\nexit 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	_, err := FindConflicts(t.Context(), NewPortProbe(), metricReader{}, []model.Port{{Number: 24770}}, nil)
	if err == nil || !strings.Contains(err.Error(), "status unknown") {
		t.Fatalf("failed lsof scan was treated as a free port: %v", err)
	}
}

func TestFindConflictsCanScanMoreThanOneHundredDeclaredPorts(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$2" in
  -iTCP) printf 'p999999\ncvite\nn127.0.0.1:24000\nn127.0.0.1:25000\n' ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ports := make([]model.Port, 101)
	for index := range ports {
		ports[index].Number = 24000 + 2*index
	}
	conflicts, err := FindConflicts(t.Context(), NewPortProbe(), metricReader{}, ports, nil)
	if err != nil || len(conflicts) != 1 || conflicts[0].Port != 24000 || conflicts[0].Identity.PID != 999999 {
		t.Fatalf("large workspace lost its declared conflict: %+v, %v", conflicts, err)
	}
}

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
)

type recoveryReader struct {
	info process.Info
	err  error
}

func (r recoveryReader) List(context.Context) ([]process.Info, error) { return nil, nil }
func (r recoveryReader) Read(context.Context, int32) (process.Info, error) {
	return r.info, r.err
}

func TestRecoveryRequiresRebootAndVerifiableRecordedScope(t *testing.T) {
	root := privateTemp(t)
	identity := model.ProcessIdentity{PID: 42, CreatedMillis: 100}
	for _, tc := range []struct {
		name, boot, code string
		scope            *recoveryScope
		reader           recoveryReader
	}{
		{"gone", "new", "", &recoveryScope{BootID: "old", Directories: []string{root}}, recoveryReader{err: os.ErrNotExist}},
		{"reused", "new", "", &recoveryScope{BootID: "old", Directories: []string{root}}, recoveryReader{info: process.Info{Identity: model.ProcessIdentity{PID: 42, CreatedMillis: 200}}}},
		{"same boot", "old", "same_boot", &recoveryScope{BootID: "old", Directories: []string{root}}, recoveryReader{err: os.ErrNotExist}},
		{"boot unknown", "", "boot_unverified", &recoveryScope{BootID: "old", Directories: []string{root}}, recoveryReader{err: os.ErrNotExist}},
		{"legacy journal", "new", "scope_unavailable", nil, recoveryReader{err: os.ErrNotExist}},
		{"live", "new", "recorded_process_alive", &recoveryScope{BootID: "old", Directories: []string{root}}, recoveryReader{info: process.Info{Identity: identity}}},
		{"identity unknown", "new", "process_identity_unknown", &recoveryScope{BootID: "old", Directories: []string{root}}, recoveryReader{err: errors.New("unreadable")}},
		{"docker scope", "new", "docker_unverified", &recoveryScope{BootID: "old", Directories: []string{root}, Docker: true}, recoveryReader{err: os.ErrNotExist}},
		{"task outcome", "new", "task_unverified", &recoveryScope{BootID: "old", Directories: []string{root}, Tasks: []string{"prepare"}}, recoveryReader{err: os.ErrNotExist}},
		{"directory gone", "new", "workspace_unavailable", &recoveryScope{BootID: "old", Directories: []string{root, filepath.Join(root, "missing")}}, recoveryReader{err: os.ErrNotExist}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := workspaceState{Record: WorkspaceRecord{Root: root}, RecoveryScope: tc.scope, Attempts: map[string]attempt{"a": {Service: "prepare", Processes: []model.ProcessIdentity{identity}}}}
			found := recoveryPrerequisites(context.Background(), entry, tc.boot, tc.reader)
			if tc.code == "" && len(found) == 0 || len(found) == 1 && found[0].Code == tc.code {
				return
			}
			t.Fatalf("want %q, got %+v", tc.code, found)
		})
	}
}

func TestRecoveryActivityIdentifiesUnrecordedProcessesAndOccupiedPorts(t *testing.T) {
	root := privateTemp(t)
	activity := recoveryActivity{paths: map[int32][]string{}, ports: map[int]bool{43123: true}, processRead: true, portRead: true}
	fields := "p42\x00\nfcwd\x00n" + root + "/service\x00\np43\x00\nftxt\x00n" + root + "-other/program\x00\n"
	if !parseActivityFields(fields, func(pid int32, fd, name string) bool {
		activity.paths[pid] = append(activity.paths[pid], name)
		return true
	}) {
		t.Fatal("invalid process snapshot")
	}
	scope := &recoveryScope{Directories: []string{root}, Ports: []int{43123}}
	want := []RecoveryFinding{{Code: "workspace_process_present", PID: 42}, {Code: "port_in_use", Port: 43123}}
	if found := activity.findings(scope); !reflect.DeepEqual(found, want) {
		t.Fatalf("wrong evidence: %+v", found)
	}
	delete(activity.paths, 42)
	activity.portRead = false
	activity.processRead = false
	want = []RecoveryFinding{{Code: "process_scan_unavailable"}, {Code: "port_scan_unavailable"}}
	if found := activity.findings(scope); !reflect.DeepEqual(found, want) {
		t.Fatalf("incomplete evidence accepted: %+v", found)
	}
}

func TestLegacyDirtyWorkspaceMayHaveRunAnUnrecordedDependencyTask(t *testing.T) {
	s, root, _, key := interruptedMutation(t, false)
	entry := s.state.entries[key]
	entry.MutationAction = "all-start"
	entry.MutationTargets = nil
	entry.RecoveryScope = &recoveryScope{BootID: "previous", Directories: []string{root}, Tasks: []string{"demo/task/prepare"}}
	if err := s.state.saveLocked(); err != nil {
		t.Fatal(err)
	}
	restored, err := readState(s.state.directory)
	if err != nil {
		t.Fatal(err)
	}
	got := recoveryPrerequisites(context.Background(), *restored.entries[key], "current", recoveryReader{})
	if want := []RecoveryFinding{{Code: "task_unverified"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("legacy interrupted global start recovery = %+v, want %+v", got, want)
	}
}

func TestRecoveryWriteFailureKeepsJournalBlocked(t *testing.T) {
	s, _, _, key := interruptedMutation(t, true)
	entry := s.state.entries[key]
	entry.UnverifiedTasks = map[model.ServiceID]string{"demo/task/prepare": "attempt"}
	s.state.directory = filepath.Join(s.state.directory, "unavailable")
	s.recoveryChecks = map[string]RecoveryCheck{key: {State: "checking"}}
	s.finishRecoveryCheck(recoveryCandidate{key: key, entry: entry}, nil)
	if check := s.recoveryChecks[key]; check.State != "blocked" || len(check.Findings) != 1 || check.Findings[0].Code != "journal_write_failed" {
		t.Fatalf("did not report a blocked write: %+v", check)
	}
	if s.state.entries[key] != entry || !entry.RecoveryRequired || len(entry.Attempts) != 1 || len(entry.UnverifiedTasks) != 1 {
		t.Fatalf("failed persistence cleared recovery: %+v", s.state.entries[key])
	}
}

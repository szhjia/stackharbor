package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/szhjia/stackharbor/internal/control"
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

func TestRecoveryDistinguishesRegistrationRootFromLaunchDirectories(t *testing.T) {
	root := privateTemp(t)
	child := filepath.Join(root, "api")
	scopeFor := func(dirs ...string) *recoveryScope {
		var project model.Project
		for _, dir := range dirs {
			project.Services = append(project.Services, model.Service{Cwd: dir})
		}
		return captureRecoveryScope(model.Workspace{Root: root, Projects: []model.Project{project}}, "old")
	}
	subdirs := scopeFor(child)
	for _, tc := range []struct {
		name                     string
		scope                    *recoveryScope
		cwd, executable, command string
		block                    bool
	}{
		{"root console", subdirs, root, "/usr/bin/tool", "tool", false},
		{"service cwd", subdirs, child, "/usr/bin/tool", "tool", true},
		{"nested cwd", subdirs, filepath.Join(child, "lib"), "", "", true},
		{"workspace executable", subdirs, root, filepath.Join(root, "worker"), "", true},
		{"workspace argument", subdirs, root, "", "python " + filepath.Join(root, "worker.py"), true},
		{"mixed launch directories", scopeFor(child, root), root, "", "", true},
		{"unknown launch directory", scopeFor(child, ""), root, "", "", true},
		{"legacy scope", &recoveryScope{Directories: []string{root, child}}, root, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activity := recoveryActivity{
				cwd: map[int32]string{42: tc.cwd}, paths: map[int32][]string{42: {tc.executable}},
				commands: map[int32]string{42: tc.command}, processRead: true,
			}
			var want []RecoveryFinding
			if tc.block {
				want = []RecoveryFinding{{Code: "workspace_process_present", PID: 42}}
			}
			if got := activity.findings(tc.scope); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestRecoveryExcludesOnlyVerifiedClientRootSelector(t *testing.T) {
	root := filepath.Join(privateTemp(t), "my workspace")
	scope := &recoveryScope{Directories: []string{root}}
	const client = "/opt/tools/stackharbor"
	for _, tc := range []struct {
		name, executable, command string
		block                     bool
	}{
		{"open", client, "stackharbor run --root " + root + " --no-desktop", false},
		{"equals", client, "stackharbor --root=" + root, false},
		{"unverified image", "", "stackharbor run --root " + root, true},
		{"other binary", "/bin/worker", "worker --root " + root, true},
		{"nested path", client, "stackharbor --root " + root + "/sub", true},
		{"other argument", client, "stackharbor --root " + root + " --workspace " + root + "/profile.yaml", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activity := recoveryActivity{
				executable: client, paths: map[int32][]string{42: {tc.executable}},
				commands: map[int32]string{42: tc.command}, processRead: true,
			}
			found := activity.findings(scope)
			if (len(found) > 0) != tc.block {
				t.Fatalf("unexpected client findings: %+v", found)
			}
		})
	}
}

func TestOpenPreservesRecoveryWhenCheckIsCancelledOrBlocked(t *testing.T) {
	s, root, ns, key := interruptedMutation(t, false)
	request := OpenRequest{Root: root, Namespace: ns}
	done := make(chan struct{})
	s.recoveryChecks = map[string]RecoveryCheck{key: {State: "checking", done: done}}
	s.recoveryWorker = true // Complete the pending check explicitly below.
	s.queueRecovery(ns, root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Open(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("open did not respect cancellation during recovery: %v", err)
	}
	if s.recoveryChecks[key].done != done || s.opening[key] != nil {
		t.Fatal("open replaced the check or reserved a workspace under inspection")
	}
	entry := s.state.entries[key]
	s.finishRecoveryCheck(recoveryCandidate{key: key, entry: entry}, []RecoveryFinding{
		{Code: "workspace_process_present", PID: 42}, {Code: "port_in_use", Port: 24101}, {Code: "inspection_unavailable"},
	})
	s.recoveryWorker = false
	select {
	case <-done:
	default:
		t.Fatal("completed check did not wake waiting clients")
	}
	_, err := s.Open(context.Background(), request)
	var conflict *control.APIError
	if !errors.As(err, &conflict) || conflict.Code != "recovery_conflict" ||
		!strings.Contains(err.Error(), "PID 42") || !strings.Contains(err.Error(), "port 24101") {
		t.Fatalf("open lost the recovery findings: %v", err)
	}
	if !entry.RecoveryRequired || !entry.Mutation || s.hosts[key] != nil || s.recoveryWorker {
		t.Fatal("open retried a concrete conflict or cleared the interrupted operation")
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

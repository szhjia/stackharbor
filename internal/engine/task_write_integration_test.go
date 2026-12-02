package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/runner"
)

func TestMain(m *testing.M) {
	if handled, code := runner.RunExecGate(os.Args[1:]); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestManagedDependencyWriteRecoveryFollowsVerification(t *testing.T) {
	const task = "demo/task/prepare"
	const registration = `version: 2
project: {id: demo, name: Demo}
context: {cwd: .}
tasks:
  prepare:
    effect: data-write
    policy: when-needed
    check: {command: [/bin/sh, check.sh], satisfied_exit: 0, needed_exit: 10, drift_exit: 20}
    run: {command: [/bin/sh, apply.sh]}
    verify: {command: [/bin/sh, verify.sh], success_exit: 0}
services:
  api:
    run: {command: [/bin/sleep, '30']}
    requires: [{node: demo/task/prepare, condition: succeeded}]
`
	for _, scenario := range []struct {
		name    string
		target  string
		state   string
		pending bool
	}{
		{"verified", "verified-target", "succeeded", false},
		{"failed verification then new target", "failed-target", "failed", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root, namespace := privateTemp(t), privateTemp(t)
			server := testServer(t)
			server.bootID = "before-reboot"
			for name, text := range map[string]string{
				"stackharbor.yaml": registration,
				"check.sh":         "printf '%s\\n' '{\"schema_version\":1,\"status\":\"needed\",\"checked_scope\":[\"fixture\"]}'\nexit 10\n",
				"apply.sh":         "printf 'applied' > \"$WRITE_TARGET\"\n",
				"verify.sh":        "if [ \"$WRITE_TARGET\" = failed-target ]; then exit 7; fi\nprintf '%s\\n' '{\"schema_version\":1,\"status\":\"satisfied\",\"checked_scope\":[\"fixture\"]}'\n",
			} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			request := OpenRequest{Root: root, Namespace: namespace, Environment: []string{"PATH=/usr/bin:/bin", "WRITE_TARGET=" + scenario.target}}
			if _, err := server.Open(ctx, request); err != nil {
				t.Fatal(err)
			}
			key := workspaceKey(namespace, root)
			host := server.hosts[key].host
			coordinator := host.Coordinator()
			run := func(target, wantState string) {
				t.Helper()
				plan, err := coordinator.Plan(ctx, control.PlanRequest{Action: "all-start"})
				if err != nil {
					t.Fatal(err)
				}
				if len(plan.Targets) != 0 || !slices.Contains(plan.Affected, task) {
					t.Fatalf("expected a global start with an indirect write dependency: %+v", plan)
				}
				op, err := coordinator.Submit(ctx, control.SubmitRequest{PlanID: plan.ID, IdempotencyKey: control.NewIdempotencyKey(plan.ID)})
				if err != nil {
					t.Fatal(err)
				}
				for op.State == "queued" || op.State == "running" {
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(10 * time.Millisecond):
					}
					op, err = coordinator.Operation(op.ID)
					if err != nil {
						t.Fatal(err)
					}
				}
				if op.State != wantState {
					t.Fatalf("operation = %+v, want %s", op, wantState)
				}
				if applied, err := os.ReadFile(filepath.Join(root, target)); err != nil || string(applied) != "applied" {
					t.Fatalf("write command did not finish: %q, %v", applied, err)
				}
			}
			run(scenario.target, scenario.state)

			restored, err := readState(server.state.directory)
			if err != nil {
				t.Fatal(err)
			}
			entry := restored.entries[key]
			for _, attempt := range entry.Attempts {
				if attempt.Service == task {
					t.Fatalf("task retained a stale process attempt: %+v", attempt)
				}
			}
			token, pending := entry.UnverifiedTasks[task]
			if pending != scenario.pending {
				t.Fatalf("unverified write tasks = %v, want pending=%t", entry.UnverifiedTasks, scenario.pending)
			}
			findings := recoveryPrerequisites(ctx, *entry, "after-reboot", recoveryReader{err: os.ErrNotExist})
			if blocked := slices.Contains(findings, RecoveryFinding{Code: "task_unverified"}); blocked != scenario.pending {
				t.Fatalf("recovery after reboot = %+v, want task block=%t", findings, scenario.pending)
			}

			if pending {
				request.Environment[1] = "WRITE_TARGET=new-target"
				if _, err = server.reload(ctx, request); err != nil {
					t.Fatal(err)
				}
				run("new-target", "succeeded")
				restored, err = readState(server.state.directory)
				if err != nil {
					t.Fatal(err)
				}
				if next := restored.entries[key].UnverifiedTasks[task]; next == "" || next == token {
					t.Fatal("verification in the new environment cleared or retained a stale recovery scope")
				}
			}

			if err = host.Close(ctx); err != nil {
				t.Fatal(err)
			}
			restored, err = readState(server.state.directory)
			if err != nil {
				t.Fatal(err)
			}
			if entry = restored.entries[key]; entry.RecoveryRequired != scenario.pending {
				t.Fatalf("clean process close lost task verification state: %+v", entry)
			}
		})
	}
}

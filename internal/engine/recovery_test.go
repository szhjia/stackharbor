package engine

import (
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
)

func interruptedMutation(t *testing.T, launching bool) (*Server, string, string, string) {
	t.Helper()
	s := testServer(t)
	root, ns := registered(t), privateTemp(t)
	key := workspaceKey(ns, root)
	s.state.entries[key] = &workspaceState{Record: WorkspaceRecord{Root: root, Namespace: ns, State: "offline"}, Attempts: map[string]attempt{}}
	journal := workspaceJournal{s.state, key}
	if err := journal.BeforeSubmit(control.PlanRequest{Action: "all-start", Targets: []string{"demo/service/api"}}); err != nil {
		t.Fatal(err)
	}
	if launching {
		if _, err := journal.Intent(model.Service{ID: "demo/service/api"}); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := readState(s.state.directory)
	if err != nil {
		t.Fatal(err)
	}
	s.state = loaded
	if !loaded.entries[key].RecoveryRequired {
		t.Fatal("interrupted operation did not require recovery")
	}
	return s, root, ns, key
}

func TestRecoveryAcknowledgementClearsDurableIntent(t *testing.T) {
	for _, launching := range []bool{false, true} {
		t.Run(fmt.Sprintf("launching=%t", launching), func(t *testing.T) {
			s, root, ns, key := interruptedMutation(t, launching)
			s.state.entries[key].UnverifiedTasks = map[model.ServiceID]string{"demo/task/prepare": "attempt"}
			if err := s.state.saveLocked(); err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "/engine/v1/recovery", nil)
			plan, err := s.recoveryPlan(r, root, ns)
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"root":%q,"namespace":%q,"action":"acknowledge","plan_id":%q,"reviewed_unknown":true}`, root, ns, plan.PlanID)
			if _, err := s.recovery(httptest.NewRecorder(), httptest.NewRequest("POST", "/engine/v1/recovery", strings.NewReader(body))); err != nil {
				t.Fatal(err)
			}
			loaded, err := readState(s.state.directory)
			if err != nil {
				t.Fatal(err)
			}
			entry := loaded.entries[key]
			if entry.Mutation || entry.MutationAction != "" || len(entry.MutationTargets) != 0 || len(entry.Attempts) != 0 || len(entry.UnverifiedTasks) != 0 || entry.RecoveryRequired || entry.Record.State != "offline" || len(entry.Record.Issues) != 0 {
				t.Fatalf("acknowledged recovery retained durable intent: %+v", entry)
			}
		})
	}
}

func TestRecoveryRejectedAcknowledgementPreservesIntent(t *testing.T) {
	for _, reason := range []string{"unreviewed", "stale_plan", "active_session", "journal_write_failed"} {
		t.Run(reason, func(t *testing.T) {
			s, root, ns, key := interruptedMutation(t, true)
			task := model.ServiceID("demo/task/prepare")
			s.state.entries[key].UnverifiedTasks = map[model.ServiceID]string{task: "attempt"}
			if err := s.state.saveLocked(); err != nil {
				t.Fatal(err)
			}
			directory := s.state.directory
			plan, err := s.recoveryPlan(httptest.NewRequest("GET", "/engine/v1/recovery", nil), root, ns)
			if err != nil {
				t.Fatal(err)
			}
			if reason == "stale_plan" {
				plan.PlanID = "stale"
			}
			if reason == "active_session" {
				s.hosts[key] = &hosted{}
				defer delete(s.hosts, key)
			}
			if reason == "journal_write_failed" {
				s.state.directory = filepath.Join(directory, "missing")
			}
			body := fmt.Sprintf(`{"root":%q,"namespace":%q,"action":"acknowledge","plan_id":%q,"reviewed_unknown":%t}`, root, ns, plan.PlanID, reason != "unreviewed")
			if _, err := s.recovery(httptest.NewRecorder(), httptest.NewRequest("POST", "/engine/v1/recovery", strings.NewReader(body))); err == nil {
				t.Fatal("unsafe acknowledgment accepted")
			}
			if current := s.state.entries[key]; !current.RecoveryRequired || current.UnverifiedTasks[task] != "attempt" {
				t.Fatalf("rejected recovery erased in-memory task effects: %+v", current)
			}
			loaded, err := readState(directory)
			if err != nil {
				t.Fatal(err)
			}
			entry := loaded.entries[key]
			if !entry.Mutation || entry.MutationAction != "all-start" || len(entry.MutationTargets) != 1 || len(entry.Attempts) != 1 || entry.UnverifiedTasks[task] != "attempt" || !entry.RecoveryRequired {
				t.Fatalf("rejected recovery erased intent: %+v", entry)
			}
		})
	}
}

func TestRecoveryAcknowledgementBindsEachEpisodeOfTheSameTask(t *testing.T) {
	s := testServer(t)
	root, namespace := registered(t), privateTemp(t)
	key := workspaceKey(namespace, root)
	s.state.entries[key] = &workspaceState{Record: WorkspaceRecord{Root: root, Namespace: namespace}, Attempts: map[string]attempt{}}
	j := workspaceJournal{s.state, key}
	const task model.ServiceID = "demo/task/prepare"
	preview := func() RecoveryPlan {
		t.Helper()
		confirm, err := j.BeginTaskWrite(task)
		if err != nil || confirm == nil {
			t.Fatalf("did not record a new task write: %v", err)
		}
		j.Closed(control.Operation{State: "succeeded"})
		plan, err := s.recoveryPlan(httptest.NewRequest("GET", "/engine/v1/recovery", nil), root, namespace)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Processes) != 0 || !strings.Contains(strings.Join(plan.Warnings, "\n"), string(task)) {
			t.Fatalf("plan does not identify the pending task with no processes: %+v", plan)
		}
		return plan
	}
	acknowledge := func(plan RecoveryPlan) error {
		body := fmt.Sprintf(`{"root":%q,"namespace":%q,"action":"acknowledge","plan_id":%q,"reviewed_unknown":true}`, root, namespace, plan.PlanID)
		_, err := s.recovery(httptest.NewRecorder(), httptest.NewRequest("POST", "/engine/v1/recovery", strings.NewReader(body)))
		return err
	}
	first := preview()
	if err := acknowledge(first); err != nil {
		t.Fatal(err)
	}
	second := preview()
	if first.PlanID == second.PlanID {
		t.Fatal("different write episodes of the same task shared a recovery plan")
	}
	if err := acknowledge(first); err == nil {
		t.Fatal("stale approval cleared the new episode")
	}
	if err := acknowledge(second); err != nil {
		t.Fatal(err)
	}
}

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/szhjia/stackharbor/internal/model"
)

func TestIndependentTerminalActionsRetainConfirmationAcrossCompletion(t *testing.T) {
	f := &plannedFake{fakeController: fixture()}
	m := NewModel(f)
	m.selected = 1
	m, preview := key(m, "s")
	first, launch := m.Update(preview())
	m = first.(Model)
	if launch == nil || m.busy || m.activeAction("app/web") != "start" {
		t.Fatal("first operation did not release preview slot")
	}
	if _, cmd := key(m, "s"); cmd != nil {
		t.Fatal("duplicate start accepted")
	}
	if _, cmd := key(m, "x"); cmd == nil {
		t.Fatal("cannot interrupt a starting project")
	}
	m, _ = key(m, "j")
	m, preview = key(m, "s")
	if preview == nil {
		t.Fatal("independent start blocked")
	}
	p := preview().(previewMsg)
	p.plan.ID = "second-preview"
	p.plan.RequiresConfirmation = true
	p.plan.Warnings = []string{"release port 8123"}
	next, _ := m.Update(p)
	m = next.(Model)
	next, _ = m.Update(launch())
	m = next.(Model)
	if !m.confirm || m.planned == nil || m.planned.ID != "second-preview" || !strings.Contains(m.render(), "8123") || len(m.running) != 0 {
		t.Fatalf("late result clobbered confirmation: %s", m.render())
	}
	m, run := key(m, "y")
	if run == nil {
		t.Fatal("confirmation lost")
	}
	next, _ = m.Update(run())
	if f.token != "second-preview" || len(next.(Model).running) != 0 {
		t.Fatal("wrong retained plan executed")
	}
}

func TestOutOfOrderTerminalCompletions(t *testing.T) {
	f := &plannedFake{fakeController: fixture()}
	m := NewModel(f)
	begin := func(id model.ServiceID) func() {
		t.Helper()
		next, cmd := m.Update(previewMsg{action: "start", plan: PlannedAction{ID: string(id)}, ids: []model.ServiceID{id}})
		m = next.(Model)
		return func() { next, _ := m.Update(cmd()); m = next.(Model) }
	}
	a := begin("app/web")
	b := begin("other/api")
	if len(m.running) != 2 {
		t.Fatal("only one action tracked")
	}
	b()
	if f.token != "other/api" || m.activeAction("app/web") != "start" || m.activeAction("other/api") != "" {
		t.Fatal("completion removed wrong operation")
	}
	a()
	if f.token != "app/web" || len(m.running) != 0 {
		t.Fatal("lost first launch")
	}
}

func TestUserStopSupersedesCanceledStartInEitherOrder(t *testing.T) {
	for _, stopFirst := range []bool{true, false} {
		m := NewModel(&plannedFake{fakeController: fixture()})
		ids := []model.ServiceID{"app/web"}
		m.running = []pendingAction{{1, "start", ids}, {2, "stop", ids}}
		first, second := actionMsg{serial: 1, err: context.Canceled}, actionMsg{serial: 2}
		if stopFirst {
			first, second = second, first
		}
		m = m.completed(first)
		m = m.completed(second)
		if m.statusError || len(m.running) != 0 || m.status != "Operation complete · stop app/web" {
			t.Fatalf("stop first=%t: status=%q pending=%v", stopFirst, m.status, m.running)
		}
	}
}

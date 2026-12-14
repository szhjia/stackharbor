package tui

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"github.com/szhjia/stackharbor/internal/logs"
	"github.com/szhjia/stackharbor/internal/model"
	"io"
	"time"
)

type Controller interface {
	Start(context.Context, []model.ServiceID) error
	Stop(context.Context, []model.ServiceID) error
	Restart(context.Context, []model.ServiceID) error
	Affected([]model.ServiceID) []model.ServiceID
	Snapshot() model.Snapshot
	Logs() *logs.Store
	Shutdown(context.Context) error
}

// PlannedAction is a retained authorization, not a request to recompute scope.
type PlannedAction struct {
	ID, Key              string
	Affected             []model.ServiceID
	Conflicts            []model.PortConflict
	Warnings             []string
	RequiresConfirmation bool
}
type planningController interface {
	PlanAction(context.Context, string, []model.ServiceID, []string) (PlannedAction, error)
	ExecuteAction(context.Context, PlannedAction) error
}
type previewMsg struct {
	plan           PlannedAction
	action, status string
	ids            []model.ServiceID
	docker         []string
	confirm        bool
	err            error
}
type Model struct {
	serial                                     uint64
	running                                    []pendingAction
	planned                                    *PlannedAction
	controller                                 Controller
	snapshot                                   model.Snapshot
	width, height, selected, service, offset   int
	dashboardOffset                            int
	confirmOffset                              int
	dockerView                                 bool
	lightTheme                                 bool
	dockerIndex                                int
	busy                                       bool
	pendingDocker                              []string
	conflicts                                  []model.PortConflict
	help, confirm, quitting, showList, details bool
	action, status                             string
	statusError                                bool
	pending                                    []model.ServiceID
	err                                        error
}
type tickMsg time.Time
type actionMsg struct {
	open      bool
	serial    uint64
	err       error
	quit      bool
	action    string
	ids       []model.ServiceID
	conflicts []model.PortConflict
}

func NewModel(c Controller) Model {
	return Model{controller: c, snapshot: c.Snapshot(), width: 80, height: 24, service: -1}
}
func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}
func (m Model) Init() tea.Cmd { return tea.Batch(tick(), tea.RequestBackgroundColor) }
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.BackgroundColorMsg:
		m.lightTheme = !v.IsDark()
	case tea.WindowSizeMsg:
		m.width = max(1, v.Width)
		m.height = max(1, v.Height)
	case tickMsg:
		m.snapshot = m.controller.Snapshot()
		return m, tick()
	case previewMsg:
		m.busy = false
		if m.quitting {
			return m, nil
		}
		if v.err != nil {
			m.status = v.err.Error()
			m.statusError = true
			return m, nil
		}
		m.statusError = false
		m.planned = &v.plan
		m.action, m.pending, m.pendingDocker = v.action, v.ids, v.docker
		m.conflicts = v.plan.Conflicts
		if v.confirm || v.plan.RequiresConfirmation || len(v.plan.Conflicts) > 0 {
			m.confirm = true
			m.confirmOffset = 0
			m.status = v.status
			if len(v.plan.Conflicts) > 0 {
				m.status = "Confirm port release and launch scope"
			}
			return m, nil
		}
		return m.dispatch(v.action, v.ids)
	case actionMsg:
		m.snapshot = m.controller.Snapshot()
		if v.serial != 0 {
			return m.completed(v), nil
		}
		if v.open {
			if v.err != nil && !m.confirm && !m.quitting && !m.busy {
				m.status = v.err.Error()
				m.statusError = true
			}
			return m, nil
		}
		m.planned = nil
		m.busy = false
		if len(v.conflicts) > 0 && !m.quitting {
			m.confirm = true
			m.confirmOffset = 0
			m.action = v.action
			m.pending = v.ids
			m.conflicts = v.conflicts
			m.status = "Confirm port release, then start selected scope"
			return m, nil
		}
		m.conflicts = nil
		if m.quitting && !v.quit {
			return m, nil
		}
		if v.quit {
			m.err = v.err
		}
		if v.err != nil {
			m.status = v.err.Error()
			m.statusError = true
		} else {
			m.status = "Operation complete"
			m.statusError = false
		}
		if v.quit {
			return m, tea.Quit
		}
	case tea.KeyPressMsg:
		if m.statusError {
			m.status = ""
			m.statusError = false
		}
		return m.key(v.String())
	}
	return m, nil
}
func (m Model) View() tea.View { v := tea.NewView(m.render()); v.AltScreen = true; return v }
func Run(ctx context.Context, c Controller, in io.Reader, out io.Writer) error {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	if lifecycle, ok := c.(interface{ Done() <-chan struct{} }); ok {
		go func() {
			select {
			case <-lifecycle.Done():
				stop()
			case <-runCtx.Done():
			}
		}()
	}
	p := tea.NewProgram(NewModel(c), tea.WithInput(in), tea.WithOutput(out), tea.WithContext(runCtx), tea.WithoutSignalHandler())
	last, err := p.Run()
	shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cleanup := c.Shutdown(shutdown)
	if cleanup != nil {
		return cleanup
	}
	if v, ok := last.(Model); ok && v.quitting && v.err != nil {
		return v.err
	}
	if runCtx.Err() != nil {
		return nil
	}
	return err
}

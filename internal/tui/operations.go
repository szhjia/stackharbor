package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/szhjia/stackharbor/internal/model"
)

type pendingAction struct {
	serial uint64
	action string
	ids    []model.ServiceID
}

// A user-requested stop takes precedence over a canceled start. The two
// commands poll independently, so their results may arrive in either order.
func (stop pendingAction) supersedes(start pendingAction) bool {
	if stop.serial <= start.serial || strings.TrimPrefix(stop.action, "all-") != "stop" ||
		strings.TrimPrefix(start.action, "all-") != "start" {
		return false
	}
	for _, id := range start.ids {
		if !slices.Contains(stop.ids, id) {
			return false
		}
	}
	return len(start.ids) > 0
}

func (m Model) activeAction(id model.ServiceID) string {
	for i := len(m.running) - 1; i >= 0; i-- {
		if slices.Contains(m.running[i].ids, id) {
			return strings.TrimPrefix(m.running[i].action, "all-")
		}
	}
	return ""
}

func (m Model) blockedAction(action string, ids []model.ServiceID) string {
	for _, id := range ids {
		active := m.activeAction(id)
		if active != "" && !(active == "start" && strings.TrimPrefix(action, "all-") == "stop") {
			return fmt.Sprintf("%s · %s in progress", id, active)
		}
	}
	return ""
}

// Capture the retained plan in the command before clearing the preview slot.
// Only the update loop owns running; workers return a serial, never mutate it.
func (m Model) dispatch(action string, ids []model.ServiceID) (tea.Model, tea.Cmd) {
	cmd := m.command(action, ids)
	if _, planned := m.controller.(planningController); !planned {
		// A legacy takeover can still return a confirmation from the command.
		if _, takeover := m.controller.(takeoverController); takeover {
			m.busy = true
			return m, cmd
		}
	}
	m.serial++
	serial := m.serial
	m.running = append(m.running, pendingAction{serial, action, ids})
	m.busy = false
	m.planned, m.conflicts, m.pending, m.pendingDocker = nil, nil, nil, nil
	m.status = fmt.Sprintf("In progress: %d · %s", len(m.running), action)
	m.statusError = false
	return m, func() tea.Msg {
		result := cmd().(actionMsg)
		result.serial = serial
		return result
	}
}

func (m Model) completed(msg actionMsg) Model {
	i := slices.IndexFunc(m.running, func(a pendingAction) bool { return a.serial == msg.serial })
	if i < 0 {
		return m
	}
	op := m.running[i]
	m.running = slices.Delete(m.running, i, i+1)
	if msg.err == nil {
		m.running = slices.DeleteFunc(m.running, op.supersedes)
	}
	if m.quitting || m.confirm || m.busy || slices.ContainsFunc(m.running, func(other pendingAction) bool { return other.supersedes(op) }) {
		return m
	}
	label := op.action
	if len(op.ids) == 1 {
		label = fmt.Sprintf("%s %s", label, op.ids[0])
	}
	if msg.err != nil {
		m.status = label + " · " + msg.err.Error()
		m.statusError = true
	} else if !m.statusError {
		m.status = "Operation complete · " + label
		if len(m.running) > 0 {
			m.status += fmt.Sprintf(" · %d still in progress", len(m.running))
		}
	}
	return m
}

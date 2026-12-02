package inventory

import (
	"fmt"
	"sort"
	"strings"

	"github.com/szhjia/stackharbor/internal/control"
)

type ImpactConsumer struct {
	SessionID   string   `json:"session_id"`
	WorkspaceID string   `json:"workspace_id"`
	Root        string   `json:"root"`
	NodeIDs     []string `json:"node_ids"`
}
type Impact struct {
	Resources []Resource       `json:"resources"`
	Blockers  []ImpactConsumer `json:"blockers"`
	Partial   bool             `json:"partial"`
}

// SharedImpact describes physical resources touched by the approved scope.
// Only reachable, active, session-owned consumers in another session block stop
// or restart. Partial coverage is explicit, never evidence of no consumers.
func SharedImpact(inv Inventory, sessionID, action string, affected []string) Impact {
	return PlanImpact(inv, control.Plan{SessionID: sessionID, Action: action, Affected: affected})
}

// PlanImpact discloses the full plan while enforcing only the stop phase.
// Older hosts omit Stop and retain their previous affected-scope behavior.
func PlanImpact(inv Inventory, plan control.Plan) Impact {
	out := Impact{Resources: []Resource{}, Blockers: []ImpactConsumer{}, Partial: inv.Partial}
	affected := stringSet(plan.Affected)
	stopping, containers := affected, map[string]bool(nil)
	if plan.Stop != nil {
		stopping = stringSet(plan.Stop.Nodes)
		containers = stringSet(plan.Stop.Containers)
	}
	sessions := map[string]Session{}
	for _, s := range inv.Sessions {
		sessions[s.Identity.SessionID] = s
		if !s.Available {
			out.Partial = true
		}
	}
	blockers := map[string]*ImpactConsumer{}
	enforce := strings.HasSuffix(plan.Action, "stop") || strings.HasSuffix(plan.Action, "restart")
	for _, r := range inv.Resources {
		touched, disruptive := containers[r.ID], containers[r.ID]
		for _, ref := range r.References {
			if ref.SessionID == plan.SessionID {
				for _, n := range ref.Nodes {
					if n.Role != "owner" {
						continue
					}
					touched = touched || affected[n.ID]
					if plan.Stop == nil || r.Kind != "container" {
						disruptive = disruptive || stopping[n.ID]
					}
				}
			}
		}
		if !touched {
			continue
		}
		out.Resources = append(out.Resources, r)
		out.Partial = out.Partial || !r.IdentityKnown
		if !enforce || !disruptive {
			continue
		}
		for _, ref := range r.References {
			s, ok := sessions[ref.SessionID]
			if ref.SessionID == plan.SessionID || !ok || !s.Available {
				continue
			}
			for _, n := range ref.Nodes {
				if n.Role != "consumer" || n.Ownership != "session" || !activeConsumer(n.State) {
					continue
				}
				b := blockers[ref.SessionID]
				if b == nil {
					b = &ImpactConsumer{SessionID: ref.SessionID, WorkspaceID: ref.WorkspaceID, Root: s.Root, NodeIDs: []string{}}
					blockers[ref.SessionID] = b
				}
				found := false
				for _, id := range b.NodeIDs {
					found = found || id == n.ID
				}
				if !found {
					b.NodeIDs = append(b.NodeIDs, n.ID)
				}
			}
		}
	}
	for _, b := range blockers {
		sort.Strings(b.NodeIDs)
		out.Blockers = append(out.Blockers, *b)
	}
	sort.Slice(out.Blockers, func(i, j int) bool { return out.Blockers[i].SessionID < out.Blockers[j].SessionID })
	return out
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

func (i Impact) Conflict() error {
	if len(i.Blockers) == 0 {
		return nil
	}
	parts := make([]string, 0, len(i.Blockers))
	for _, blocker := range i.Blockers {
		parts = append(parts, fmt.Sprintf("%s (%s), stop nodes %s", blocker.Root, blocker.WorkspaceID, strings.Join(blocker.NodeIDs, ", ")))
	}
	return &control.APIError{Code: "shared_resource_conflict", Message: "Shared resource has active consumers; stop them then replan: " + strings.Join(parts, "; ")}
}
func activeConsumer(state string) bool {
	switch state {
	case "waiting", "starting", "running", "started", "checking", "running-task", "verifying", "stopping", "unknown":
		return true
	}
	return false
}

package docker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
)

type Identity struct{ Endpoint, Project string }

const identityTimeout = 4 * time.Second

// Identity verifies the engine itself; Docker context names and transport paths
// are aliases, not physical identity. Only the digest enters public observations.
func (m *Manager) Identity(ctx context.Context) (Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, identityTimeout)
	defer cancel()
	raw, err := m.run(ctx, "info", "--format", "{{json .ID}}")
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	if err != nil {
		return Identity{}, fmt.Errorf("Docker daemon identity unavailable")
	}
	var daemon string
	if json.Unmarshal(raw, &daemon) != nil || strings.TrimSpace(daemon) == "" {
		return Identity{}, fmt.Errorf("Docker daemon identity unavailable")
	}
	project := m.Project
	if project == "" {
		raw, err = m.run(ctx, append(m.args(), "config", "--format", "json")...)
		if err := ctx.Err(); err != nil {
			return Identity{}, err
		}
		if err != nil {
			return Identity{}, fmt.Errorf("Compose project identity unavailable")
		}
		var config struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &config) != nil {
			return Identity{}, fmt.Errorf("Compose project identity unavailable")
		}
		project = config.Name
	}
	if project == "" {
		return Identity{}, fmt.Errorf("Compose project identity unavailable")
	}
	return Identity{Endpoint: fmt.Sprintf("%x", sha256.Sum256([]byte(daemon))), Project: project}, nil
}
func (m *Manager) LockKeys(ctx context.Context, names []string) ([]string, error) {
	id, err := m.Identity(ctx)
	if err != nil {
		return nil, err
	}
	return lockKeys(id, names)
}

func lockKeys(id Identity, names []string) ([]string, error) {
	keys := []string{}
	for _, name := range names {
		if name == "" {
			return nil, fmt.Errorf("empty Compose service identity")
		}
		keys = append(keys, fmt.Sprintf("compose:%x", sha256.Sum256([]byte(id.Endpoint+"\x00"+id.Project+"\x00"+name))))
	}
	return keys, nil
}

// Binding captures every selected container instance, including an absent service,
// from a fresh no-trunc status read. It is used only as server-retained plan evidence.
func (m *Manager) Binding(ctx context.Context, names []string) (string, error) {
	if m.adopted {
		return m.bindingAdopted(ctx, names)
	}
	identity, err := m.Identity(ctx)
	if err != nil {
		return "", err
	}
	binding, _, err := m.composeBinding(ctx, identity, names)
	return binding, err
}

func (m *Manager) composeBinding(ctx context.Context, identity Identity, names []string) (string, map[string][]string, error) {
	raw, err := m.run(ctx, append(m.args(), "ps", "--all", "--format", "json", "--orphans=false", "--no-trunc")...)
	if err != nil {
		return "", nil, fmt.Errorf("Docker container identity unavailable")
	}
	rows, err := parsePS(raw)
	if err != nil {
		return "", nil, fmt.Errorf("Docker container identity unavailable")
	}
	selected := map[string]bool{}
	for _, name := range names {
		selected[name] = true
	}
	bindings := []string{identity.Endpoint, identity.Project}
	for name := range selected {
		bindings = append(bindings, "service:"+name)
	}
	instances := map[string][]string{}
	for _, row := range rows {
		if selected[row.Service] {
			if row.ID == "" {
				return "", nil, fmt.Errorf("Docker container identity unavailable")
			}
			bindings = append(bindings, row.Service+":"+row.ID)
			instances[row.Service] = append(instances[row.Service], row.ID)
		}
	}
	sort.Strings(bindings)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(bindings, "\x00")))), instances, nil
}

type ResourceEvidence struct {
	Keys      []string
	Binding   string
	Endpoint  string
	Instances map[string][]string
}

// PlanEvidence uses one fresh identity for the lock keys and the container binding.
// Callers still collect evidence again after acquiring the resource locks.
func (m *Manager) PlanEvidence(ctx context.Context, names []string) (ResourceEvidence, error) {
	if !m.adopted {
		if err := m.CheckResolved(ctx); err != nil {
			return ResourceEvidence{}, &control.APIError{Code: "plan_conflict", Message: err.Error()}
		}
	}
	identity, err := m.Identity(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return ResourceEvidence{}, &control.APIError{Code: "identity_conflict", Message: "Docker identity check timed out; retry when Docker responds"}
	}
	if err != nil {
		return ResourceEvidence{}, &control.APIError{Code: "identity_conflict", Message: "Docker endpoint identity cannot be verified; no resource changes allowed"}
	}
	keys, err := lockKeys(identity, names)
	if err != nil {
		return ResourceEvidence{}, &control.APIError{Code: "identity_conflict", Message: err.Error()}
	}
	out := ResourceEvidence{Keys: keys, Endpoint: identity.Endpoint}
	if m.adopted {
		// Validate the whole pinned scope, even when this plan selects a subset.
		rows, err := m.verifyAdoptedIdentity(ctx, identity, m.adoptedServices())
		if err != nil {
			return ResourceEvidence{}, &control.APIError{Code: "plan_conflict", Message: err.Error()}
		}
		out.Binding, err = m.adoptedBinding(rows, names)
		if err != nil {
			return ResourceEvidence{}, &control.APIError{Code: "identity_conflict", Message: err.Error()}
		}
		out.Instances = make(map[string][]string, len(names))
		for _, name := range names {
			out.Instances[name] = []string{rows[name].ID}
		}
	} else {
		out.Binding, out.Instances, err = m.composeBinding(ctx, identity, names)
		if err != nil {
			return ResourceEvidence{}, &control.APIError{Code: "identity_conflict", Message: "Docker container identities cannot be verified; request a new plan"}
		}
	}
	return out, nil
}

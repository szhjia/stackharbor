package supervisor

import (
	"context"
	"sort"
	"strings"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/docker"
	"github.com/szhjia/stackharbor/internal/model"
	"golang.org/x/sync/errgroup"
)

const maxConcurrentResourceEvidence = 4

// Compute the complete resource closure before taking any resource locks. Runtime
// recursion then borrows subsets; it never upgrades a held subset out of order.
func (s *Session) resourceEvidence(ctx context.Context, req control.PlanRequest, relevant []model.ServiceID) ([]string, []string, error) {
	groups := map[*docker.Manager]map[string]bool{}
	add := func(m *docker.Manager, names []string) {
		if len(names) == 0 {
			return
		}
		if groups[m] == nil {
			groups[m] = map[string]bool{}
		}
		for _, name := range names {
			groups[m][name] = true
		}
	}
	action := strings.TrimPrefix(req.Action, "release-")
	launch := strings.HasSuffix(action, "start") || strings.HasSuffix(action, "restart")
	if action == "release" || action == "close" {
		return nil, nil, nil
	}
	for _, id := range relevant {
		e := s.entries[id]
		if e == nil {
			continue
		}
		if e.spec.Resource != nil {
			add(s.resources[id], []string{e.spec.Resource.Service})
		}
		if launch {
			names, err := s.docker.DependencyOrder(e.spec.DockerDependsOn)
			if err != nil {
				return nil, nil, err
			}
			add(s.docker, names)
		}
	}
	if len(s.resources) == 0 && strings.HasPrefix(action, "docker-") {
		names := req.Targets
		if action == "docker-start" || action == "docker-restart" {
			var err error
			names, err = s.docker.DependencyOrder(names)
			if err != nil {
				return nil, nil, err
			}
		}
		add(s.docker, names)
	}
	if len(s.resources) == 0 && strings.HasPrefix(action, "all-") {
		names := []string{}
		for _, spec := range s.workspace.Services() {
			if spec.InAllActions() {
				names = append(names, spec.DockerDependsOn...)
			}
		}
		order, err := s.docker.DependencyOrder(names)
		if err != nil {
			return nil, nil, err
		}
		add(s.docker, order)
	}
	// Independent Docker scopes can be probed concurrently. Keep the limit
	// per evidence pass so a large workspace cannot spawn unbounded probes.
	type result struct {
		keys     []string
		bindings []string
	}
	results := make([]result, len(groups))
	probes, probeCtx := errgroup.WithContext(ctx)
	probes.SetLimit(maxConcurrentResourceEvidence)
	index := 0
	for manager, selected := range groups {
		slot := index
		index++
		probes.Go(func() error {
			if err := probeCtx.Err(); err != nil {
				return err
			}
			names := make([]string, 0, len(selected))
			for name := range selected {
				names = append(names, name)
			}
			sort.Strings(names)
			keys, binding, err := manager.PlanEvidence(probeCtx, names)
			if err != nil {
				return err
			}
			bindings := []string{binding}
			if digest := manager.ConfigDigest(); digest != "" {
				bindings = append(bindings, manager.ScopeKey()+":"+digest)
			}
			results[slot] = result{keys: keys, bindings: bindings}
			return nil
		})
	}
	err := probes.Wait()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, err
	}
	keys, bindings := []string{}, []string{}
	for _, result := range results {
		keys = append(keys, result.keys...)
		bindings = append(bindings, result.bindings...)
	}
	sort.Strings(keys)
	sort.Strings(bindings)
	return keys, bindings, nil
}

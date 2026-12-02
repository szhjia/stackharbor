package supervisor

import (
	"context"
	"slices"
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
func (s *Session) resourceEvidence(ctx context.Context, req control.PlanRequest, relevant, stopping []model.ServiceID, globalLegacyDocker []string) ([]string, []string, []string, error) {
	groups := map[*docker.Manager]map[string]bool{}
	disruptive := map[*docker.Manager]map[string]bool{}
	legacyAliases := map[*docker.Manager]map[string]bool{}
	add := func(group map[*docker.Manager]map[string]bool, m *docker.Manager, names []string) {
		if len(names) == 0 {
			return
		}
		if group[m] == nil {
			group[m] = map[string]bool{}
		}
		for _, name := range names {
			group[m][name] = true
		}
	}
	action := strings.TrimPrefix(req.Action, "release-")
	launch := strings.HasSuffix(action, "start") || strings.HasSuffix(action, "restart")
	if action == "release" || action == "close" {
		return nil, nil, nil, nil
	}
	for _, id := range stopping {
		if e := s.entries[id]; e != nil && e.spec.Resource != nil {
			add(disruptive, s.resources[id], []string{e.spec.Resource.Service})
		}
	}
	for _, id := range relevant {
		e := s.entries[id]
		if e == nil {
			continue
		}
		if e.spec.Resource != nil {
			add(groups, s.resources[id], []string{e.spec.Resource.Service})
		}
		if launch {
			names, err := s.docker.DependencyOrder(e.spec.DockerDependsOn)
			if err != nil {
				return nil, nil, nil, err
			}
			add(groups, s.docker, names)
		}
	}
	if len(s.resources) == 0 && strings.HasPrefix(action, "docker-") {
		names := req.Targets
		if action != "docker-start" {
			add(disruptive, s.docker, names)
		}
		if action == "docker-start" || action == "docker-restart" {
			var err error
			names, err = s.docker.DependencyOrder(names)
			if err != nil {
				return nil, nil, nil, err
			}
		}
		add(groups, s.docker, names)
	}
	add(groups, s.docker, globalLegacyDocker)
	if action == "all-stop" || action == "all-restart" {
		add(disruptive, s.docker, globalLegacyDocker)
		for id, manager := range s.resources {
			service := s.entries[id].spec.Resource.Service
			if slices.Contains(globalLegacyDocker, service) {
				add(groups, manager, []string{service})
				add(legacyAliases, manager, []string{service})
			}
		}
	}
	// Independent Docker scopes can be probed concurrently. Keep the limit
	// per evidence pass so a large workspace cannot spawn unbounded probes.
	type result struct {
		keys, bindings, containers []string
		legacyKeys, aliasKeys      []string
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
			evidence, err := manager.PlanEvidence(probeCtx, names)
			if err != nil {
				return err
			}
			bindings := []string{evidence.Binding}
			if digest := manager.ConfigDigest(); digest != "" {
				bindings = append(bindings, manager.ScopeKey()+":"+digest)
			}
			row := result{keys: evidence.Keys, bindings: bindings}
			// PlanEvidence returns keys in the order of the requested names.
			for i, name := range names {
				if manager == s.docker && disruptive[manager][name] {
					row.legacyKeys = append(row.legacyKeys, evidence.Keys[i])
				}
				if legacyAliases[manager][name] {
					row.aliasKeys = append(row.aliasKeys, evidence.Keys[i])
				}
			}
			for name := range disruptive[manager] {
				for _, id := range evidence.Instances[name] {
					row.containers = append(row.containers, control.ContainerResourceID(evidence.Endpoint, id))
				}
			}
			results[slot] = row
			return nil
		})
	}
	err := probes.Wait()
	if ctx.Err() != nil {
		return nil, nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, nil, err
	}
	keys, bindings, containers := []string{}, []string{}, []string{}
	legacyKeys, aliasKeys := []string{}, []string{}
	for _, result := range results {
		keys = append(keys, result.keys...)
		bindings = append(bindings, result.bindings...)
		containers = append(containers, result.containers...)
		legacyKeys = append(legacyKeys, result.legacyKeys...)
		aliasKeys = append(aliasKeys, result.aliasKeys...)
	}
	for _, key := range legacyKeys {
		if slices.Contains(aliasKeys, key) {
			return nil, nil, nil, controlError("plan_conflict", "A legacy Compose dependency and a v2 resource resolve to the same service; migrate the legacy dependency before a global stop or restart")
		}
	}
	sort.Strings(keys)
	sort.Strings(bindings)
	sort.Strings(containers)
	return keys, bindings, containers, nil
}

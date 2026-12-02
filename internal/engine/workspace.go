package engine

import (
	"context"
	"path/filepath"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/discovery"
	"github.com/szhjia/stackharbor/internal/model"
)

func loadManagedWorkspace(ctx context.Context, request OpenRequest) (model.Workspace, []string, error) {
	environment := request.Environment
	if request.Shell || environment == nil {
		var err error
		environment, err = ShellEnvironment(ctx, request.Root)
		if err != nil {
			return model.Workspace{}, nil, err
		}
	}
	workspace, _ := discovery.DiscoverGraph(ctx, discovery.Options{
		Root: request.Root, RootExplicit: true, WorkspaceFile: request.Workspace, Environment: environment,
	})
	if err := ctx.Err(); err != nil {
		return model.Workspace{}, nil, err
	}
	if workspace.Invalid() || len(workspace.Services()) == 0 {
		return model.Workspace{}, nil, &control.APIError{
			Code: "invalid_request", Message: "Choose a workspace with valid StackHarbor registration",
		}
	}
	return workspace, environment, nil
}

func liveWorkspaceConfigurationConflict() error {
	return &control.APIError{
		Code: "plan_conflict", Message: "Workspace is open with a different configuration file. Close its session before selecting another file.",
	}
}

func newWorkspaceState(request OpenRequest) *workspaceState {
	return &workspaceState{
		Record:   WorkspaceRecord{Root: request.Root, Namespace: request.Namespace, Workspace: request.Workspace, State: "offline", UpdatedAt: time.Now().UTC()},
		Attempts: map[string]attempt{},
	}
}

func (s *Server) saveOpenedWorkspace(key string, request OpenRequest, scope *recoveryScope) error {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	previous := s.state.entries[key]
	entry := previous
	if entry == nil {
		entry = newWorkspaceState(request)
	}
	next := *entry
	if next.Record.Workspace != request.Workspace {
		next.Record.Workspace = request.Workspace
		next.Record.UpdatedAt = time.Now().UTC()
	}
	next.RecoveryScope = scope
	s.state.entries[key] = &next
	if err := s.state.saveLocked(); err != nil {
		if previous == nil {
			delete(s.state.entries, key)
		} else {
			s.state.entries[key] = previous
		}
		return err
	}
	return nil
}

func (s *Server) addWorkspace(ctx context.Context, request OpenRequest) error {
	key := workspaceKey(request.Namespace, request.Root)
	release, err := s.reserve(ctx, key)
	if err != nil {
		return err
	}
	defer release()

	s.state.mu.Lock()
	entry := s.state.entries[key]
	if entry != nil {
		selected := entry.Record.Workspace
		if selected == "" {
			selected = filepath.Join(request.Root, "stackharbor.workspace.yaml")
		}
		if request.Workspace != "" && request.Workspace != selected {
			s.state.mu.Unlock()
			return &control.APIError{
				Code: "plan_conflict", Message: "Workspace is already registered with a different configuration file.",
			}
		}
		request.Workspace = entry.Record.Workspace
	}
	s.state.mu.Unlock()

	// The GUI toolchain also resolves Compose during validation. No registered
	// project command is started by adding a root.
	if _, _, err = loadManagedWorkspace(ctx, request); err != nil {
		return err
	}
	if entry != nil {
		return nil
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.entries[key] = newWorkspaceState(request)
	if err := s.state.saveLocked(); err != nil {
		delete(s.state.entries, key)
		return err
	}
	return nil
}
